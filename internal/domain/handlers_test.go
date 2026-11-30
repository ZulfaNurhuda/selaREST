package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
	"github.com/zulfanurhuda/selarest-core/internal/httpx"
	"github.com/zulfanurhuda/selarest-core/internal/store"
	_ "github.com/zulfanurhuda/selarest-core/migrations"
)

func newTestModule(t *testing.T) *Module {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.ExecContext(context.Background(), `INSERT INTO health_topics (id, title, summary, body_md, category, est_read_min, published)
		VALUES ('tidur-sehat', 'Tidur', 'Ringkasan', 'Isi', 'tidur', 1, 0)`); err != nil {
		t.Fatal(err)
	}
	m, err := NewModule(db.Writer, db.Reader, "Asia/Jakarta", testExternalConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// testExternalConfig menunjuk ke server lokal palsu yang selalu gagal, karena
// sebagian besar uji di berkas ini tidak menyoal integrasi dengan sumber eksternal
// (itu diuji terpisah di overpass_test.go). Pemanggilan yang gagal harus tetap
// menghasilkan perilaku "sebagian tidak tersedia", bukan panic atau macet menunggu
// jaringan asli.
func testExternalConfig(t *testing.T) ExternalConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	return ExternalConfig{
		WeatherBaseURL: srv.URL, OverpassURL: srv.URL, OSRMBaseURL: srv.URL,
		UserAgent: "test-agent", WeatherCacheTTL: time.Minute, FacilityCellTTL: time.Hour,
	}
}

func asUser(req *http.Request, sub string) *http.Request {
	return req.WithContext(httpx.WithPrincipal(req.Context(), authapi.Principal{Kind: authapi.User, UserSub: sub}))
}

func doAs(t *testing.T, h http.HandlerFunc, method, body, sub string, pathValues map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, "/x", bytes.NewBufferString(body))
	req = asUser(req, sub)
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestCheckinCreateUpdateAndValidation(t *testing.T) {
	m := newTestModule(t)

	rec := doAs(t, m.HandlePostCheckin, "POST", `{"mood":3,"energy":2,"sleep":2,"stress":4}`, "user-1", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("check-in baru: status %d, body %s", rec.Code, rec.Body)
	}

	// Kirim ulang untuk tanggal yang sama harus memperbarui (200), bukan membuat baru.
	rec = doAs(t, m.HandlePostCheckin, "POST", `{"mood":5,"energy":5,"sleep":5,"stress":1}`, "user-1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("check-in diperbarui: status %d, body %s", rec.Code, rec.Body)
	}

	// Skala di luar 1..5 harus 400.
	rec = doAs(t, m.HandlePostCheckin, "POST", `{"mood":9,"energy":2,"sleep":2,"stress":4}`, "user-1", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("skala tidak valid: status %d, mau 400", rec.Code)
	}

	// Tanggal lebih dari 7 hari ke belakang harus 422.
	rec = doAs(t, m.HandlePostCheckin, "POST", `{"date":"2000-01-01","mood":3,"energy":2,"sleep":2,"stress":4}`, "user-1", nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("tanggal terlalu lama: status %d, mau 422", rec.Code)
	}

	// Catatan lebih dari 280 karakter harus 400.
	longNote := bytes.Repeat([]byte("a"), 281)
	body := `{"mood":3,"energy":2,"sleep":2,"stress":4,"note":"` + string(longNote) + `"}`
	rec = doAs(t, m.HandlePostCheckin, "POST", body, "user-1", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("catatan terlalu panjang: status %d, mau 400", rec.Code)
	}
}

// TestListEndpointsUseSnakeCaseJSONKeys mencegah regresi field tanpa tag `json`
// (struct Go lalu diserialisasi langsung memakai nama field berkapital, bukan
// snake_case yang dikontrak OpenAPI). Bug ini sempat lolos ke produksi karena
// tidak ada uji yang memeriksa bentuk JSON mentah, hanya nilainya lewat struct Go
// yang otomatis cocok dengan nama field apa pun.
func TestListEndpointsUseSnakeCaseJSONKeys(t *testing.T) {
	m := newTestModule(t)
	ctx := context.Background()
	if _, err := m.repo.UpsertCheckin(ctx, "user-1", "2026-11-20", 3, 3, 3, 3, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.repo.AddBookmark(ctx, "user-1", "tourism", "dst_1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.repo.SaveQuizResult(ctx, "user-1", "tidur-sehat", 4, 5, "attempt-1"); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		h      http.HandlerFunc
		method string
	}{
		{"checkins", m.HandleListCheckins, "GET"},
		{"trend", m.HandleTrend, "GET"},
		{"bookmarks", m.HandleListBookmarks, "GET"},
		{"quiz-results", m.HandleListQuizResults, "GET"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := doAs(t, c.h, c.method, "", "user-1", nil)
			body := rec.Body.Bytes()
			for _, bad := range []string{`"Date"`, `"Mood"`, `"ID"`, `"TopicID"`, `"Source"`, `"CreatedAt"`} {
				if bytes.Contains(body, []byte(bad)) {
					t.Fatalf("%s: respons memuat nama field Go berkapital %s, bukan snake_case: %s", c.name, bad, body)
				}
			}
		})
	}
}

func TestTopicNotFoundAndListStartsEmpty(t *testing.T) {
	m := newTestModule(t)

	rec := doAs(t, m.HandleListTopics, "GET", "", "user-1", nil)
	var listResp struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 0 {
		t.Fatal("tanpa pembuat materi daftar topik harus kosong")
	}

	rec = doAs(t, m.HandleGetTopic, "GET", "", "user-1", map[string]string{"id": "topik-tidak-ada"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("topik tidak ada: status %d, mau 404", rec.Code)
	}
}

func TestBookmarkAddIdempotentAndDeleteOtherUserForbidden(t *testing.T) {
	m := newTestModule(t)

	rec := doAs(t, m.HandlePostBookmark, "POST", `{"source":"tourism","ref":"dst_1"}`, "user-1", nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("bookmark baru: status %d, body %s", rec.Code, rec.Body)
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	// Menambahkan bookmark yang sama lagi harus idempoten (200, id sama).
	rec = doAs(t, m.HandlePostBookmark, "POST", `{"source":"tourism","ref":"dst_1"}`, "user-1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("bookmark duplikat: status %d, mau 200", rec.Code)
	}

	// Menghapus bookmark milik orang lain harus 404, bukan menghapusnya.
	rec = doAs(t, m.HandleDeleteBookmark, "DELETE", "", "user-2", map[string]string{"id": created.ID})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("hapus bookmark milik lain: status %d, mau 404", rec.Code)
	}
}

func TestDeleterRemovesAllDomainRowsForUser(t *testing.T) {
	m := newTestModule(t)
	ctx := context.Background()
	if _, err := m.repo.UpsertCheckin(ctx, "user-1", "2026-11-20", 3, 3, 3, 3, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.repo.AddBookmark(ctx, "user-1", "tourism", "dst_1"); err != nil {
		t.Fatal(err)
	}

	tx, err := m.repo.writer.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	deleter := Deleter{}
	if err := deleter.DeleteUserData(ctx, tx, "user-1"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	checkins, err := m.repo.ListCheckins(ctx, "user-1", "2000-01-01", "2100-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(checkins) != 0 {
		t.Fatalf("check-in harus terhapus semua, tersisa %d", len(checkins))
	}
	bookmarks, err := m.repo.ListBookmarks(ctx, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(bookmarks) != 0 {
		t.Fatalf("bookmark harus terhapus semua, tersisa %d", len(bookmarks))
	}
}
