package httpx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Vektor tetap dari rencana: rahasia 32 byte nol dan kunci klien 203.0.113.9 harus
// menghasilkan tanda tangan yang sama di IL dan di core.
const (
	vektorKunci = "203.0.113.9"
	vektorSig   = "rrqJOT0nylWRlxOdOuSw_-pNpY-yVJwjnjtMf1rDxFA"
)

var vektorRahasia = make([]byte, 32)

func permintaanIL(remote, key, sig string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	r.RemoteAddr = remote
	if key != "" {
		r.Header.Set("X-Client-Key", key)
	}
	if sig != "" {
		r.Header.Set("X-Client-Key-Sig", sig)
	}
	return r
}

func TestVektorTandaTanganKonsisten(t *testing.T) {
	mac := hmac.New(sha256.New, vektorRahasia)
	_, _ = mac.Write([]byte(vektorKunci))
	if got := base64.RawURLEncoding.EncodeToString(mac.Sum(nil)); got != vektorSig {
		t.Fatalf("vektor tidak cocok: dapat %s", got)
	}
}

func TestClientIPMemakaiKunciBertandatanganSah(t *testing.T) {
	r := permintaanIL("10.0.0.5:4000", vektorKunci, vektorSig)
	if got := ClientIP(r, nil, vektorRahasia); got != vektorKunci {
		t.Fatalf("kunci bertandatangan sah harus dipakai, dapat %q", got)
	}
}

// Pemanggil langsung yang memalsukan kunci klien orang lain harus jatuh ke alamat koneksinya.
func TestClientIPMengabaikanTandaTanganSalahAtauHilang(t *testing.T) {
	kasus := []struct{ nama, key, sig string }{
		{"tanda tangan salah", vektorKunci, "salah"},
		{"tanda tangan hilang", vektorKunci, ""},
		{"kunci hilang", "", vektorSig},
		{"tanda tangan milik kunci lain", "203.0.113.10", vektorSig},
	}
	for _, c := range kasus {
		r := permintaanIL("198.51.100.7:4000", c.key, c.sig)
		if got := ClientIP(r, nil, vektorRahasia); got != "198.51.100.7" {
			t.Fatalf("%s: harus memakai alamat koneksi, dapat %q", c.nama, got)
		}
	}
}

func TestClientIPTanpaKunciRahasiaMatikanFitur(t *testing.T) {
	r := permintaanIL("198.51.100.7:4000", vektorKunci, vektorSig)
	if got := ClientIP(r, nil, nil); got != "198.51.100.7" {
		t.Fatalf("tanpa rahasia fitur mati, dapat %q", got)
	}
}

func TestClientIPTanpaTandaTanganTetapPakaiProksiTepercaya(t *testing.T) {
	r := permintaanIL("127.0.0.1:4000", "", "")
	r.Header.Set("CF-Connecting-IP", "203.0.113.50")
	if got := ClientIP(r, ParseCIDRs("127.0.0.0/8"), vektorRahasia); got != "203.0.113.50" {
		t.Fatalf("perilaku lama harus tetap berlaku, dapat %q", got)
	}
}
