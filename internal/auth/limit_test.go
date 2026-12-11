package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/httpx"
)

var rahasiaKlienUji = make([]byte, 32)

// headersKlien menandatangani kunci klien seperti IL: X-Client-Key dan X-Client-Key-Sig.
func headersKlien(key string) map[string]string {
	mac := hmac.New(sha256.New, rahasiaKlienUji)
	_, _ = mac.Write([]byte(key))
	return map[string]string{
		"X-Client-Key":     key,
		"X-Client-Key-Sig": base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
	}
}

func modulBerkunciKlien(t *testing.T) *Module {
	t.Helper()
	m, _ := newTestModule(t)
	m.clientKeySecret = rahasiaKlienUji
	return m
}

func TestLoginDibatasiPerKunciKlien(t *testing.T) {
	m := modulBerkunciKlien(t)
	m.loginByKey = httpx.NewLimiter(5) // burst minimum 5
	for i := 0; i < 5; i++ {
		body := fmt.Sprintf(`{"email":"u%d@b.com","password":"salah-salah-1"}`, i)
		if rec := doJSON(t, m.HandleLogin, "POST", body, headersKlien("203.0.113.9")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: status %d, mau 401", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"u9@b.com","password":"salah-salah-1"}`, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("lewat batas kunci klien: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := doJSON(t, m.HandleLogin, "POST", `{"email":"u9@b.com","password":"salah-salah-1"}`, headersKlien("203.0.113.10")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("kunci klien lain harus tetap bisa mencoba: status %d, mau 401", rec.Code)
	}
}

// Percobaan dari klien A tidak boleh memblok login korban yang sama dari klien B.
func TestLoginDibatasiPerAkunPerKunciKlien(t *testing.T) {
	m := modulBerkunciKlien(t)
	m.loginByAcct = httpx.NewLimiter(5)   // burst minimum 5
	m.loginByKey = httpx.NewLimiter(1000) // isolasi: uji ini hanya batas per akun
	body := `{"email":"korban@b.com","password":"salah-salah-1"}`
	for i := 0; i < 5; i++ {
		if rec := doJSON(t, m.HandleLogin, "POST", body, headersKlien("203.0.113.9")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: status %d, mau 401", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleLogin, "POST", body, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("lewat batas akun: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if rec := doJSON(t, m.HandleLogin, "POST", body, headersKlien("203.0.113.10")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("klien lain tidak boleh terkunci oleh percobaan klien pertama: status %d, mau 401", rec.Code)
	}
}

// siapkanKorban mendaftarkan korban@b.com lalu menghabiskan jatah gagal pasangan
// (korban@b.com, 203.0.113.9) dengan lima kata sandi salah.
func siapkanKorban(t *testing.T) *Module {
	t.Helper()
	m := modulBerkunciKlien(t)
	m.loginByKey = httpx.NewLimiter(1000) // isolasi: uji ini hanya batas per pasangan
	m.loginByAcct = httpx.NewLimiter(5)   // burst minimum 5
	if rec := doJSON(t, m.HandleRegister, "POST", `{"email":"korban@b.com","password":"sandisandi1","display_name":"K"}`, headersKlien("203.0.113.9")); rec.Code != http.StatusCreated {
		t.Fatalf("daftar: status %d", rec.Code)
	}
	salah := `{"email":"korban@b.com","password":"salah-salah-1"}`
	for i := 0; i < 5; i++ {
		if rec := doJSON(t, m.HandleLogin, "POST", salah, headersKlien("203.0.113.9")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan salah %d: status %d, mau 401", i, rec.Code)
		}
	}
	return m
}

// Kata sandi benar pun ditolak untuk pasangan yang habis, dan argon2 tidak dijalankan:
// slot argon2 dipenuhi, sehingga permintaan yang sampai ke argon2 akan dijawab 503, bukan 429.
func TestLoginDitolakSebelumArgon2BilaJatahPasanganHabis(t *testing.T) {
	m := siapkanKorban(t)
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
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"korban@b.com","password":"sandisandi1"}`, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("pasangan habis harus 429 Retry-After 60 tanpa argon2: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

// Percobaan gagal dari klien A tidak memblok korban yang sama dari klien B.
func TestLoginTidakMemblokAkunKorbanOlehOrangLain(t *testing.T) {
	m := siapkanKorban(t)
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"korban@b.com","password":"sandisandi1"}`, headersKlien("203.0.113.10"))
	if rec.Code != http.StatusOK {
		t.Fatalf("klien B harus tetap bisa login ke akun korban: status %d, body %s", rec.Code, rec.Body)
	}
}

func TestLoginLangitLangitGlobal(t *testing.T) {
	m := modulBerkunciKlien(t)
	m.loginGlobal = httpx.NewLimiter(5) // burst minimum 5
	for i := 0; i < 5; i++ {
		body := fmt.Sprintf(`{"email":"g%d@b.com","password":"salah-salah-1"}`, i)
		if rec := doJSON(t, m.HandleLogin, "POST", body, headersKlien(fmt.Sprintf("203.0.113.%d", 10+i))); rec.Code != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: status %d, mau 401", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"g9@b.com","password":"salah-salah-1"}`, headersKlien("203.0.113.99"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("lewat langit-langit global: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
}

func TestRegisterDibatasiPerKunciKlien(t *testing.T) {
	m := modulBerkunciKlien(t)
	m.registerByKey = httpx.NewLimiterPerHour(5) // burst minimum 5
	for i := 0; i < 5; i++ {
		body := fmt.Sprintf(`{"email":"d%d@b.com","password":"sandisandi1","display_name":"D"}`, i)
		if rec := doJSON(t, m.HandleRegister, "POST", body, headersKlien("203.0.113.9")); rec.Code != http.StatusCreated {
			t.Fatalf("daftar %d: status %d, mau 201", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleRegister, "POST", `{"email":"d9@b.com","password":"sandisandi1","display_name":"D"}`, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" {
		t.Fatalf("lewat batas daftar: status %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	// POST /clients memakai batas pendaftaran yang sama.
	rec = doJSON(t, m.HandleRegisterClient, "POST", `{"name":"x","contact":"x@y.com"}`, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("POST /clients lewat batas: status %d, mau 429", rec.Code)
	}
	if rec := doJSON(t, m.HandleRegister, "POST", `{"email":"d10@b.com","password":"sandisandi1","display_name":"D"}`, headersKlien("203.0.113.10")); rec.Code != http.StatusCreated {
		t.Fatalf("kunci klien lain harus tetap bisa daftar: status %d, mau 201", rec.Code)
	}
}

func TestRegisterLangitLangitGlobal(t *testing.T) {
	m := modulBerkunciKlien(t)
	m.registerGlobal = httpx.NewLimiterPerHour(5) // burst minimum 5
	for i := 0; i < 5; i++ {
		body := fmt.Sprintf(`{"email":"e%d@b.com","password":"sandisandi1","display_name":"E"}`, i)
		if rec := doJSON(t, m.HandleRegister, "POST", body, headersKlien(fmt.Sprintf("203.0.113.%d", 10+i))); rec.Code != http.StatusCreated {
			t.Fatalf("daftar %d: status %d, mau 201", i, rec.Code)
		}
	}
	rec := doJSON(t, m.HandleRegister, "POST", `{"email":"e9@b.com","password":"sandisandi1","display_name":"E"}`, headersKlien("203.0.113.99"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("lewat langit-langit global daftar: status %d, mau 429", rec.Code)
	}
}

// Email tidak dikenal tidak menjalankan argon2: dengan semua slot terisi pun jawabannya 401 cepat, bukan 503.
func TestLoginEmailTidakDikenalTidakMenjalankanArgon2(t *testing.T) {
	m := modulBerkunciKlien(t)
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
	rec := doJSON(t, m.HandleLogin, "POST", `{"email":"tidak@ada.com","password":"apa-saja-1234"}`, headersKlien("203.0.113.9"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("email tidak dikenal harus 401 tanpa argon2: status %d, body %s", rec.Code, rec.Body)
	}
}
