package domain

import (
	"fmt"
	"math"
	"sort"
)

const earthRadiusKm = 6371.0088

// HaversineKm menghitung jarak lingkaran besar antara dua koordinat. Dipakai alih-alih
// jarak Euclidean biasa karena pada skala puluhan kilometer kelengkungan bumi sudah
// cukup berpengaruh terhadap urutan "terdekat".
func HaversineKm(lat1, lon1, lat2, lon2 float64) float64 {
	rad := math.Pi / 180
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusKm * c
}

const cellSizeDeg = 0.5

// CellKey mengelompokkan sebuah titik ke dalam sel bujursangkar 0,5 derajat, supaya
// data fasilitas dari sumber eksternal bisa di-cache per area (bukan per titik persis)
// dan dipakai ulang oleh titik lain di sel yang sama.
func CellKey(lat, lon float64) string {
	ilat := math.Floor(lat / cellSizeDeg)
	ilon := math.Floor(lon / cellSizeDeg)
	return fmt.Sprintf("%.0f:%.0f", ilat, ilon)
}

// CellBounds mengembalikan kotak batas (south, west, north, east) dari sebuah kunci sel.
func CellBounds(key string) (s, w, n, e float64, err error) {
	var ilat, ilon float64
	if _, err := fmt.Sscanf(key, "%f:%f", &ilat, &ilon); err != nil {
		return 0, 0, 0, 0, err
	}
	return ilat * cellSizeDeg, ilon * cellSizeDeg, (ilat + 1) * cellSizeDeg, (ilon + 1) * cellSizeDeg, nil
}

type cellCandidate struct {
	key      string
	distance float64
}

// CellsForRadius mengembalikan kunci-kunci sel yang beririsan dengan lingkaran
// (lat, lon, radiusKm), diurutkan dari yang pusatnya terdekat ke titik, dan dibatasi
// maxCells supaya satu permintaan tidak memicu terlalu banyak pengambilan data
// eksternal sekaligus.
func CellsForRadius(lat, lon, radiusKm float64, maxCells int) []string {
	// Perkiraan kasar derajat per km cukup untuk menentukan sel mana yang perlu
	// diperiksa; penyaringan jarak sebenarnya tetap dilakukan dengan haversine di
	// tempat lain terhadap fasilitas yang sudah diambil.
	degRadius := radiusKm / 111.0
	latSteps := int(math.Ceil(degRadius / cellSizeDeg))
	lonSteps := int(math.Ceil(degRadius / cellSizeDeg / math.Max(math.Cos(lat*math.Pi/180), 0.2)))

	var candidates []cellCandidate
	baseILat := math.Floor(lat / cellSizeDeg)
	baseILon := math.Floor(lon / cellSizeDeg)
	for dLat := -latSteps; dLat <= latSteps; dLat++ {
		for dLon := -lonSteps; dLon <= lonSteps; dLon++ {
			ilat := baseILat + float64(dLat)
			ilon := baseILon + float64(dLon)
			centerLat := (ilat + 0.5) * cellSizeDeg
			centerLon := (ilon + 0.5) * cellSizeDeg
			// Titik di kotak sel yang paling dekat dengan pusat lingkaran: sel hanya
			// dipakai bila titik itu masih di dalam radius (benar-benar beririsan).
			nearLat := math.Min(math.Max(lat, ilat*cellSizeDeg), (ilat+1)*cellSizeDeg)
			nearLon := math.Min(math.Max(lon, ilon*cellSizeDeg), (ilon+1)*cellSizeDeg)
			if HaversineKm(lat, lon, nearLat, nearLon) > radiusKm {
				continue
			}
			d := HaversineKm(lat, lon, centerLat, centerLon)
			candidates = append(candidates, cellCandidate{
				key:      fmt.Sprintf("%.0f:%.0f", ilat, ilon),
				distance: d,
			})
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].distance < candidates[j].distance })
	if len(candidates) > maxCells {
		candidates = candidates[:maxCells]
	}
	out := make([]string, len(candidates))
	for i, c := range candidates {
		out[i] = c.key
	}
	return out
}
