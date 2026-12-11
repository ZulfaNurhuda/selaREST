package httpx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
)

// verifiedClientKey mengembalikan kunci klien nyata yang ditandatangani IL dengan
// rahasia bersama IL_CORE_HMAC_KEY. Rahasia kosong berarti fitur mati.
// shortcut: tanpa timestamp, pemutaran ulang hanya mengulang kunci klien yang sama dan lewat TLS, naikkan bila perlu
func verifiedClientKey(r *http.Request, secret []byte) (string, bool) {
	key := r.Header.Get("X-Client-Key")
	sig := r.Header.Get("X-Client-Key-Sig")
	if len(secret) == 0 || key == "" || sig == "" {
		return "", false
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(key))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return "", false
	}
	return key, true
}
