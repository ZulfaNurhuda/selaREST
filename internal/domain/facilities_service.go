package domain

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"sync"
	"time"
)

const maxCellsPerRequest = 4

// FacilitiesService mengorkestrasi data fasilitas kesehatan: memastikan sel yang
// relevan sudah diambil (cache per sel), lalu menyusunnya menjadi daftar terdekat,
// skor akses, atau panduan kunjungan.
type FacilitiesService struct {
	repo     *Repo
	weather  *WeatherClient
	overpass *OverpassClient
	routing  *RoutingClient
	cellTTL  time.Duration
	// budget membatasi lama permintaan menunggu Overpass. Pengambilan yang belum
	// selesai diteruskan di latar belakang dan tersimpan untuk permintaan berikutnya.
	budget   time.Duration
	inflight sync.Map // kunci sel yang sedang diambil
}

// defaultFetchBudget harus di bawah WriteTimeout server (30 detik).
const defaultFetchBudget = 15 * time.Second

// NewFacilitiesService merakit layanan fasilitas dan kunjungan.
func NewFacilitiesService(repo *Repo, weather *WeatherClient, overpass *OverpassClient, routing *RoutingClient, cellTTL time.Duration) *FacilitiesService {
	return &FacilitiesService{repo: repo, weather: weather, overpass: overpass, routing: routing, cellTTL: cellTTL, budget: defaultFetchBudget}
}

// WarmCells mengambil data fasilitas di sekitar satu titik lebih dulu, dipakai oleh
// perintah manual untuk "memanaskan" cache daerah tertentu sebelum demo atau
// sebelum lonjakan trafik yang diperkirakan, supaya pengguna pertama tidak menunggu
// panggilan Overpass yang lambat. Berbeda dari jalur HTTP, ia menunggu sampai selesai.
func (s *FacilitiesService) WarmCells(ctx context.Context, lat, lon, radiusKm float64) (partial bool) {
	stale, skipped := s.staleCells(ctx, lat, lon, radiusKm)
	failed := s.fetchCells(ctx, stale)
	return skipped || failed
}

// ensureCells memastikan sel yang relevan punya data segar, tanpa membuat permintaan
// menunggu lebih lama dari budget. Fungsi ini hanya melaporkan apakah ADA sel yang
// belum diperbarui, dan pemanggil memakai data lama (bila ada) sambil menandai hasil
// sebagai sebagian.
func (s *FacilitiesService) ensureCells(ctx context.Context, lat, lon, radiusKm float64) (partial bool) {
	stale, skipped := s.staleCells(ctx, lat, lon, radiusKm)
	if len(stale) == 0 {
		return skipped
	}
	done := make(chan bool, 1)
	go func() { done <- s.fetchCells(context.WithoutCancel(ctx), stale) }()
	select {
	case failed := <-done:
		return failed || skipped
	case <-time.After(s.budget):
		return true
	case <-ctx.Done():
		return true
	}
}

// staleCells mengembalikan sampai maxCellsPerRequest sel terdekat yang belum segar.
// skipped bernilai true bila masih ada sel basi yang tidak kebagian jatah.
func (s *FacilitiesService) staleCells(ctx context.Context, lat, lon, radiusKm float64) (stale []string, skipped bool) {
	for _, cell := range CellsForRadius(lat, lon, radiusKm, 9) {
		fetchedAt, err := s.repo.CellFetchedAt(ctx, cell)
		if err == nil && !fetchedAt.IsZero() && time.Since(fetchedAt) < s.cellTTL {
			continue
		}
		if len(stale) >= maxCellsPerRequest {
			return stale, true
		}
		stale = append(stale, cell)
	}
	return stale, false
}

// fetchCells mengambil dan menyimpan sel satu per satu. Sel yang gagal tidak
// menggagalkan yang lain. Sel yang sedang diambil permintaan lain dilewati.
func (s *FacilitiesService) fetchCells(ctx context.Context, cells []string) (partial bool) {
	for _, cell := range cells {
		if _, busy := s.inflight.LoadOrStore(cell, true); busy {
			partial = true
			continue
		}
		if err := s.fetchCell(ctx, cell); err != nil {
			slog.Warn("overpass gagal diambil", "cell", cell, "err", err)
			partial = true
		}
		s.inflight.Delete(cell)
	}
	return partial
}

func (s *FacilitiesService) fetchCell(ctx context.Context, cell string) error {
	cs, cw, cn, ce, err := CellBounds(cell)
	if err != nil {
		return err
	}
	raw, err := s.overpass.FetchCell(ctx, cs, cw, cn, ce)
	if err != nil {
		return err
	}
	rows := make([]FacilityRow, 0, len(raw))
	for _, f := range raw {
		typ, ok := FacilityType(f.Tags, f.Name)
		if !ok {
			continue // elemen OSM yang cocok kata kunci pencarian tapi bukan jenis faskes yang kita dukung
		}
		rows = append(rows, facilityRowFromRaw(f, typ))
	}
	return s.repo.SaveCellFacilities(ctx, cell, rows)
}

func facilityRowFromRaw(f RawFacility, typ string) FacilityRow {
	var openingHours *string
	if f.OpeningHours != "" {
		oh := f.OpeningHours
		openingHours = &oh
	}
	return FacilityRow{
		ID: f.OSMID, Name: f.Name, Type: typ, Lat: f.Lat, Lon: f.Lon,
		HasEmergency: HasEmergencyUnit(f.HasEmergency, typ), OpeningHours: openingHours,
	}
}

// NearbyFacility adalah fasilitas di sekitar suatu titik.
type NearbyFacility struct {
	ID           string
	Name         string
	Type         string
	Lat, Lon     float64
	DistanceKm   float64
	HasEmergency bool
	OpeningHours *string
	OpenNow      *bool
}

// Nearby mengembalikan faskes dalam radius, diurutkan dari yang terdekat.
func (s *FacilitiesService) Nearby(ctx context.Context, lat, lon, radiusKm float64, typeFilter string) ([]NearbyFacility, bool) {
	partial := s.ensureCells(ctx, lat, lon, radiusKm)
	deg := radiusKm / 111.0
	rows, err := s.repo.FacilitiesInBox(ctx, lat-deg, lon-deg, lat+deg, lon+deg, typeFilter)
	if err != nil {
		slog.Warn("gagal membaca fasilitas dari basis data", "err", err)
		return nil, true
	}
	out := make([]NearbyFacility, 0, len(rows))
	for _, r := range rows {
		d := HaversineKm(lat, lon, r.Lat, r.Lon)
		if d > radiusKm {
			continue
		}
		out = append(out, NearbyFacility{
			ID: r.ID, Name: r.Name, Type: r.Type, Lat: r.Lat, Lon: r.Lon,
			DistanceKm: round2(d), HasEmergency: r.HasEmergency, OpeningHours: r.OpeningHours,
			OpenNow: openNowFor(r.OpeningHours),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DistanceKm < out[j].DistanceKm })
	if len(out) > 50 {
		out = out[:50]
	}
	return out, partial
}

func openNowFor(openingHours *string) *bool {
	if openingHours == nil {
		return nil
	}
	return OpenNow24h(*openingHours)
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// MedicalAccess bundles the result of an access-score computation for reuse by both
// the standalone access-score endpoint and visit-readiness.
type MedicalAccess struct {
	NearestFacility      *NearbyFacility
	FacilitiesWithin10km int
	EmergencyUnitWithin  bool
	Score                int
	Level                string
}

// AssessAccess menghitung skor akses di satu titik dari faskes yang tersimpan dalam
// radius pencarian 25 km (cukup untuk menjangkau unit gawat darurat terdekat dalam
// rumus skor, yang memakai batas 25 km untuk komponen itu).
func (s *FacilitiesService) AssessAccess(ctx context.Context, lat, lon float64) (MedicalAccess, bool) {
	nearby, partial := s.Nearby(ctx, lat, lon, 25, "")
	in := MedicalAccessInput{}
	var nearest *NearbyFacility
	within10 := 0
	var emergencyKm *float64
	for i := range nearby {
		f := &nearby[i]
		if nearest == nil {
			nearest = f
		}
		if f.DistanceKm <= 10 {
			within10++
		}
		if f.HasEmergency && (emergencyKm == nil || f.DistanceKm < *emergencyKm) {
			d := f.DistanceKm
			emergencyKm = &d
		}
	}
	if nearest != nil {
		d := nearest.DistanceKm
		in.NearestKm = &d
	}
	in.FacilitiesWithin10km = within10
	in.EmergencyUnitKm = emergencyKm
	score, level := AccessScore(in)
	return MedicalAccess{
		NearestFacility: nearest, FacilitiesWithin10km: within10,
		EmergencyUnitWithin: emergencyKm != nil, Score: score, Level: level,
	}, partial
}
