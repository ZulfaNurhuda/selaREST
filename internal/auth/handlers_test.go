package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
	"github.com/zulfanurhuda/selarest-core/internal/httpx"
	"github.com/zulfanurhuda/selarest-core/internal/store"
)

func newTestModule(t *testing.T) (*Module, *store.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	m, err := NewModule(db.Writer, db.Reader,
		[]byte("12345678901234567890123456789012"),
		[]byte("abcdefghijklmnopqrstuvwxyzabcdef"),
		noopDeleter{},
		Options{
			Issuer:        "https://test.example",
			ServiceID:     "health-core",
			AccessTTL:     15 * time.Minute,
			RefreshTTL:    720 * time.Hour,
			ExchangeAllow: "education-core=quiz:attempt,participant:delete",
		})
	if err != nil {
		t.Fatal(err)
	}
	return m, db
}

type noopDeleter struct{}

func (noopDeleter) DeleteUserData(context.Context, *sql.Tx, string) error { return nil }

func doJSON(t *testing.T, h http.HandlerFunc, method, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), method, "/x", bytes.NewBufferString(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestRegisterLoginRefreshFlow(t *testing.T) {
	m, _ := newTestModule(t)

	rec := doJSON(t, m.HandleRegister, "POST", `{"email":"a@b.com","password":"sandisandi1","display_name":"A"}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: status %d, body %s", rec.Code, rec.Body)
	}
	var pair tokenPairResp
	if err := json.Unmarshal(rec.Body.Bytes(), &pair); err != nil {
		t.Fatal(err)
	}
	if pair.AccessToken == "" || pair.RefreshToken == "" {
		t.Fatal("register harus mengembalikan access dan refresh token")
	}

	// Register dengan email sama harus 409.
	rec = doJSON(t, m.HandleRegister, "POST", `{"email":"a@b.com","password":"sandisandi1","display_name":"A"}`, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("register duplikat: status %d, mau 409", rec.Code)
	}

	// Login salah kata sandi harus 401, bukan 500 atau kebocoran info.
	rec = doJSON(t, m.HandleLogin, "POST", `{"email":"a@b.com","password":"salah"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login salah: status %d, mau 401", rec.Code)
	}

	// Login benar.
	rec = doJSON(t, m.HandleLogin, "POST", `{"email":"a@b.com","password":"sandisandi1"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status %d, body %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pair); err != nil {
		t.Fatal(err)
	}
	firstRefresh := pair.RefreshToken

	// Refresh pertama kali: dapat token baru.
	rec = doJSON(t, m.HandleRefresh, "POST", `{"refresh_token":"`+firstRefresh+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh pertama: status %d, body %s", rec.Code, rec.Body)
	}
	var pair2 tokenPairResp
	if err := json.Unmarshal(rec.Body.Bytes(), &pair2); err != nil {
		t.Fatal(err)
	}

	// Memakai ulang refresh token lama (sudah dicabut) harus 401 dan mencabut keluarga,
	// sehingga token BARU yang sah pun ikut tidak bisa dipakai lagi setelah ini.
	rec = doJSON(t, m.HandleRefresh, "POST", `{"refresh_token":"`+firstRefresh+`"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("pemakaian ulang refresh token: status %d, mau 401", rec.Code)
	}
	rec = doJSON(t, m.HandleRefresh, "POST", `{"refresh_token":"`+pair2.RefreshToken+`"}`, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("token baru dalam keluarga yang sama harus ikut tercabut: status %d", rec.Code)
	}
}

func TestExchangeRejectsUnallowedAudience(t *testing.T) {
	m, _ := newTestModule(t)
	rec := doJSON(t, m.HandleRegister, "POST", `{"email":"c@d.com","password":"sandisandi1","display_name":"C"}`, nil)
	var pair tokenPairResp
	_ = json.Unmarshal(rec.Body.Bytes(), &pair)

	claims, err := m.keys.VerifySelf(pair.AccessToken, "https://test.example", "health-core")
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequestWithContext(context.Background(), "POST", "/x", bytes.NewBufferString(`{"aud":"tourism-core","scope":"anything"}`))
	req = req.WithContext(httpx.WithPrincipal(req.Context(), authapi.Principal{Kind: authapi.User, UserSub: claims.Subject}))
	rec = httptest.NewRecorder()
	m.HandleExchange(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("exchange ke aud yang tidak diizinkan: status %d, mau 403", rec.Code)
	}
}

func TestLoginBatasPerAkun(t *testing.T) {
	m, _ := newTestModule(t)
	m.loginByAcct = httpx.NewLimiter(5)   // burst minimum 5
	m.loginByKey = httpx.NewLimiter(1000) // isolasi: uji ini hanya batas per akun
	body := `{"email":"orang@b.com","password":"salah-salah-1"}`
	for i := 0; i < 5; i++ {
		if rec := doJSON(t, m.HandleLogin, "POST", body, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: status %d, mau 401", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleLogin, "POST", body, nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("lewat batas: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// Akun lain tidak ikut terkunci.
	if rec := doJSON(t, m.HandleLogin, "POST", `{"email":"lain@b.com","password":"salah-salah-1"}`, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("akun lain: status %d, mau 401", rec.Code)
	}
}

func TestLoginSlotPenuhJawab503(t *testing.T) {
	m, _ := newTestModule(t)
	if rec := doJSON(t, m.HandleRegister, "POST", `{"email":"ada@b.com","password":"sandisandi1","display_name":"A"}`, nil); rec.Code != http.StatusCreated {
		t.Fatalf("daftar: status %d", rec.Code)
	}
	old := hashWait
	hashWait = 20 * time.Millisecond
	defer func() { hashWait = old }()
	for i := 0; i < cap(hashSlots); i++ {
		hashSlots <- struct{}{}
	}
	defer func() {
		for i := 0; i < cap(hashSlots); i++ {
			<-hashSlots
		}
	}()
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"ada@b.com","password":"sandisandi1"}`, nil)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("slot penuh: status %d, Retry-After %q, body %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body)
	}
}
