package auth

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

// Claims adalah bentuk klaim token kita. Sengaja tidak memuat email atau data pribadi
// apa pun, karena token ini melewati batas service (dan bisa dicatat di log pihak lain
// yang tidak kita kendalikan).
type Claims struct {
	jwt.RegisteredClaims
	Scope string `json:"scope"`
}

// Issue menandatangani token akses dengan kunci aktif terbaru. TTL dibatasi pendek
// (lihat pemanggil) supaya dampak satu token yang bocor terbatas pada jendela waktu
// kecil.
func (ks *KeyStore) Issue(issuer, sub, aud, scope string, ttl time.Duration) (string, error) {
	if ks.active == nil {
		return "", fmt.Errorf("belum ada kunci penandatangan aktif")
	}
	now := time.Now().UTC()
	claims := Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   sub,
			Audience:  jwt.ClaimStrings{aud},
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			ID:        randomID(),
		},
		Scope: scope,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = ks.active.Kid
	return tok.SignedString(ks.active.Private)
}

func randomID() string {
	// jti hanya perlu unik, bukan rahasia atau tak tertebak.
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

// VerifySelf memverifikasi token yang diterbitkan service ini sendiri untuk dirinya
// sendiri (aud == serviceID), memakai kunci dari KeyStore secara langsung tanpa
// menempuh JWKS lewat jaringan.
func (ks *KeyStore) VerifySelf(raw, issuer, serviceID string) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if ks.active != nil && kid == ks.active.Kid {
			return &ks.active.Private.PublicKey, nil
		}
		return nil, fmt.Errorf("kid tidak dikenal: %s", kid)
	},
		jwt.WithValidMethods([]string{"ES256"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(serviceID),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(5*time.Second),
	)
	if err != nil {
		return nil, err
	}
	return claims, nil
}

// IssuerVerifier memverifikasi token yang diterbitkan penerbit lain yang dipercaya,
// dengan mengambil JWKS mereka lewat jaringan dan menyimpannya di cache. Satu
// instance per penerbit, dibuat sekali saat pertama dibutuhkan, supaya tidak
// mengunduh JWKS yang sama berulang kali untuk setiap permintaan.
type IssuerVerifier struct {
	mu   sync.Mutex
	byJW map[string]keyfunc.Keyfunc
}

// NewIssuerVerifier membuat verifikator penerbit token.
func NewIssuerVerifier() *IssuerVerifier {
	return &IssuerVerifier{byJW: map[string]keyfunc.Keyfunc{}}
}

// VerifyExternal memverifikasi token dari penerbit tepercaya lain. jwksURL dan
// serviceID (aud yang diharapkan) harus sudah diketahui oleh pemanggil (dari daftar
// penerbit tepercaya yang dikonfigurasi, bukan dari klaim token itu sendiri, supaya
// penyerang tidak bisa menyuruh kita mengambil JWKS dari alamat sembarang).
func (v *IssuerVerifier) VerifyExternal(raw, jwksURL, issuer, serviceID string) (*Claims, error) {
	v.mu.Lock()
	k, ok := v.byJW[jwksURL]
	if !ok {
		var err error
		k, err = keyfunc.NewDefaultCtx(context.Background(), []string{jwksURL})
		if err != nil {
			v.mu.Unlock()
			return nil, fmt.Errorf("muat jwks %s: %w", jwksURL, err)
		}
		v.byJW[jwksURL] = k
	}
	v.mu.Unlock()

	claims := &Claims{}
	_, err := jwt.ParseWithClaims(raw, claims, k.Keyfunc,
		jwt.WithValidMethods([]string{"ES256"}),
		jwt.WithIssuer(issuer),
		jwt.WithAudience(serviceID),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(5*time.Second),
	)
	if err != nil {
		return nil, err
	}
	return claims, nil
}
