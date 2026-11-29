package domain

import (
	"math"
	"testing"
)

func TestHaversineKmKnownDistance(t *testing.T) {
	// Bandung ke Jakarta, jarak garis lurus sekitar 115 km (bukan jarak tempuh jalan).
	d := HaversineKm(-6.9175, 107.6191, -6.2088, 106.8456)
	if d < 100 || d > 130 {
		t.Fatalf("jarak Bandung-Jakarta = %.1f km, di luar rentang wajar", d)
	}
	if HaversineKm(1, 1, 1, 1) != 0 {
		t.Fatal("jarak titik ke dirinya sendiri harus 0")
	}
}

func TestCellKeyAndBoundsRoundtrip(t *testing.T) {
	key := CellKey(-6.9, 107.6)
	s, w, n, e, err := CellBounds(key)
	if err != nil {
		t.Fatal(err)
	}
	if -6.9 < s || -6.9 >= n || 107.6 < w || 107.6 >= e {
		t.Fatalf("titik asal (-6.9, 107.6) harus berada di dalam kotak batas selnya sendiri: s=%v w=%v n=%v e=%v", s, w, n, e)
	}
	if math.Abs(n-s-cellSizeDeg) > 1e-9 || math.Abs(e-w-cellSizeDeg) > 1e-9 {
		t.Fatalf("ukuran sel harus %.1f derajat: n-s=%v e-w=%v", cellSizeDeg, n-s, e-w)
	}
}

func TestCellsForRadiusContainsCenterAndRespectsLimit(t *testing.T) {
	cells := CellsForRadius(-6.9, 107.6, 20, 9)
	if len(cells) == 0 || len(cells) > 9 {
		t.Fatalf("jumlah sel = %d, mau 1..9", len(cells))
	}
	center := CellKey(-6.9, 107.6)
	found := false
	for _, c := range cells {
		if c == center {
			found = true
		}
	}
	if !found {
		t.Fatalf("sel pusat %q harus ikut dalam hasil: %v", center, cells)
	}
}
