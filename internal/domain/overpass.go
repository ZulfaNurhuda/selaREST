package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// OverpassClient mengambil data fasilitas kesehatan dari OpenStreetMap lewat
// Overpass API, satu kotak batas (sel) per permintaan.
type OverpassClient struct {
	baseURL   string
	userAgent string
	http      *http.Client

	// Satu panggilan dalam satu waktu, dengan jeda, sesuai pemakaian wajar server publik.
	mu          sync.Mutex
	lastCall    time.Time
	minInterval time.Duration
}

// NewOverpassClient membuat klien Overpass.
func NewOverpassClient(baseURL, userAgent string) *OverpassClient {
	// Batas waktu klien longgar karena antrean server publik bisa lama. Permintaan
	// pengguna tidak ikut menunggu, lihat FacilitiesService.budget.
	return &OverpassClient{baseURL: baseURL, userAgent: userAgent, http: &http.Client{Timeout: 90 * time.Second}, minInterval: time.Second}
}

// RawFacility adalah satu elemen OSM sebelum diterjemahkan menjadi tipe faskes kita.
type RawFacility struct {
	OSMID        string
	Name         string
	Lat          float64
	Lon          float64
	HasEmergency bool
	OpeningHours string
	Tags         map[string]string
}

type overpassElement struct {
	Type   string                      `json:"type"`
	ID     int64                       `json:"id"`
	Lat    *float64                    `json:"lat"`
	Lon    *float64                    `json:"lon"`
	Center *struct{ Lat, Lon float64 } `json:"center"`
	Tags   map[string]string           `json:"tags"`
}

type overpassResponse struct {
	Remark   string            `json:"remark"`
	Elements []overpassElement `json:"elements"`
}

// FetchCell mengambil fasilitas kesehatan di dalam satu kotak batas (south, west,
// north, east derajat).
func (c *OverpassClient) FetchCell(ctx context.Context, s, w, n, e float64) ([]RawFacility, error) {
	query := fmt.Sprintf(
		`[out:json][timeout:25];( nwr["amenity"~"^(hospital|clinic|doctors)$"](%f,%f,%f,%f); nwr["healthcare"~"^(hospital|clinic|centre|doctor)$"](%f,%f,%f,%f); ); out center tags;`,
		s, w, n, e, s, w, n, e)

	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := c.minInterval - time.Since(c.lastCall); wait > 0 {
		time.Sleep(wait)
	}
	defer func() { c.lastCall = time.Now() }()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL,
		strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("overpass status %d", resp.StatusCode)
	}
	var body overpassResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}

	// Overpass menjawab 200 walau kueri gagal. Hasil seperti itu tidak lengkap.
	if strings.Contains(body.Remark, "runtime error") {
		return nil, fmt.Errorf("overpass: %s", body.Remark)
	}

	out := make([]RawFacility, 0, len(body.Elements))
	for _, el := range body.Elements {
		name := el.Tags["name"]
		if name == "" {
			continue
		}
		var lat, lon float64
		switch {
		case el.Lat != nil && el.Lon != nil:
			lat, lon = *el.Lat, *el.Lon
		case el.Center != nil:
			lat, lon = el.Center.Lat, el.Center.Lon
		default:
			continue
		}
		out = append(out, RawFacility{
			OSMID:        fmt.Sprintf("%s/%d", el.Type, el.ID),
			Name:         name,
			Lat:          lat,
			Lon:          lon,
			HasEmergency: el.Tags["emergency"] == "yes",
			OpeningHours: el.Tags["opening_hours"],
			Tags:         el.Tags,
		})
	}
	return out, nil
}

var puskesmasPattern = regexp.MustCompile(`(?i)puskesmas`)

// FacilityType menerjemahkan tag OSM mentah menjadi salah satu dari empat jenis yang
// kita dukung. Urutan pengecekan sengaja puskesmas lebih dulu: nama "Puskesmas X"
// sering ditandai amenity=clinic di OSM, dan kita ingin itu tampil sebagai puskesmas,
// bukan klinik generik, karena itu yang dicari pengguna Indonesia.
func FacilityType(tags map[string]string, name string) (typ string, ok bool) {
	amenity, healthcare := tags["amenity"], tags["healthcare"]
	switch {
	case puskesmasPattern.MatchString(name):
		return "puskesmas", true
	case amenity == "hospital" || healthcare == "hospital":
		return "hospital", true
	case amenity == "clinic" || healthcare == "clinic" || healthcare == "centre":
		return "clinic", true
	case amenity == "doctors" || healthcare == "doctor":
		return "doctor", true
	default:
		return "", false
	}
}

// HasEmergencyUnit menganggap setiap rumah sakit punya unit gawat darurat kecuali
// tag OSM menyatakan sebaliknya secara eksplisit tidak tersedia; ini dicatat sebagai
// asumsi yang disederhanakan, bukan fakta medis terverifikasi per fasilitas.
func HasEmergencyUnit(tagEmergencyYes bool, facilityType string) bool {
	return tagEmergencyYes || facilityType == "hospital"
}

// OpenNow24h hanya menjawab true untuk jam buka "24/7" persis; mem-parsing notasi
// jam buka OSM yang lebih umum (hari per hari, jeda istirahat) ditunda karena
// variasi formatnya luas dan belum dibutuhkan fitur inti.
func OpenNow24h(openingHours string) *bool {
	if openingHours == "24/7" {
		v := true
		return &v
	}
	return nil
}
