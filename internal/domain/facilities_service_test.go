package domain

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/store"
)

func newFacilitiesForTest(t *testing.T, overpassURL string) *FacilitiesService {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "fac.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	op := NewOverpassClient(overpassURL, "test-agent")
	op.minInterval = 0
	return NewFacilitiesService(NewRepo(db.Writer, db.Reader), nil, op, nil, time.Hour)
}

func TestCellsForRadiusOnlyIntersectingCells(t *testing.T) {
	// (-6.75, 107.75) adalah pusat sel: radius 3 km tidak menyentuh sel tetangga.
	if got := CellsForRadius(-6.75, 107.75, 3, 9); len(got) != 1 || got[0] != CellKey(-6.75, 107.75) {
		t.Fatalf("radius kecil di tengah sel harus 1 sel, dapat %v", got)
	}
	// Tepat di dekat sudut sel: lingkaran menyentuh empat sel.
	if got := CellsForRadius(-6.999, 107.501, 3, 9); len(got) != 4 {
		t.Fatalf("dekat sudut harus 4 sel, dapat %v", got)
	}
}

func TestNearbySmallRadiusIsCompleteOnFirstRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":-6.751,"lon":107.751,"tags":{"name":"RS A","amenity":"hospital"}}]}`))
	}))
	defer srv.Close()

	items, partial := newFacilitiesForTest(t, srv.URL).Nearby(context.Background(), -6.75, 107.75, 3, "")
	if partial || len(items) != 1 {
		t.Fatalf("items=%d partial=%v, mau 1 dan false", len(items), partial)
	}
}

func TestNearbyRespondsWithinBudgetAndFinishesFetchInBackground(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"elements":[{"type":"node","id":1,"lat":-6.751,"lon":107.751,"tags":{"name":"RS A","amenity":"hospital"}}]}`))
	}))
	defer srv.Close()
	s := newFacilitiesForTest(t, srv.URL)
	s.budget = 30 * time.Millisecond

	start := time.Now()
	items, partial := s.Nearby(context.Background(), -6.75, 107.75, 3, "")
	if took := time.Since(start); took > 250*time.Millisecond {
		t.Fatalf("permintaan menunggu Overpass %v, melewati anggaran", took)
	}
	if !partial || len(items) != 0 {
		t.Fatalf("sebelum data tiba harus partial dan kosong: items=%d partial=%v", len(items), partial)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if items, partial = s.Nearby(context.Background(), -6.75, 107.75, 3, ""); len(items) == 1 && !partial {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pengambilan di latar belakang tidak pernah tersimpan: items=%d partial=%v", len(items), partial)
}

func TestOverpassSendsFormEncodedQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || !strings.HasSuffix(r.PostForm.Get("data"), "out center tags;") {
			raw, _ := io.ReadAll(r.Body)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(raw)
			return
		}
		_, _ = w.Write([]byte(`{"elements":[]}`))
	}))
	defer srv.Close()
	if _, err := NewOverpassClient(srv.URL, "test-agent").FetchCell(context.Background(), -7, 107, -6.5, 107.5); err != nil {
		t.Fatalf("kueri harus dikirim sebagai form yang ter-encode: %v", err)
	}
}

func TestOverpassRuntimeErrorRemarkIsAnError(t *testing.T) {
	// Overpass menjawab 200 walau kueri gagal. Itu tidak boleh dianggap "tidak ada faskes".
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[],"remark":"runtime error: Query timed out in \"query\" at line 1"}`))
	}))
	defer srv.Close()
	if _, err := NewOverpassClient(srv.URL, "test-agent").FetchCell(context.Background(), -7, 107, -6.5, 107.5); err == nil {
		t.Fatal("remark runtime error harus menjadi galat")
	}
}

func TestOverpassSpacesConcurrentCalls(t *testing.T) {
	var mu sync.Mutex
	var seen []time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		seen = append(seen, time.Now())
		mu.Unlock()
		_, _ = w.Write([]byte(`{"elements":[]}`))
	}))
	defer srv.Close()
	c := NewOverpassClient(srv.URL, "test-agent")
	if c.minInterval < time.Second {
		t.Fatalf("jeda bawaan %v, spesifikasi mensyaratkan minimal 1 detik", c.minInterval)
	}
	c.minInterval = 100 * time.Millisecond
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = c.FetchCell(context.Background(), -7, 107, -6.5, 107.5)
		}()
	}
	wg.Wait()
	if len(seen) != 2 || seen[1].Sub(seen[0]) < 90*time.Millisecond {
		t.Fatalf("panggilan harus berurutan dengan jeda: %v", seen)
	}
}
