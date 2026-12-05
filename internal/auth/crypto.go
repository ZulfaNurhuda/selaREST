package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Pairwise menghitung identitas pengguna yang berbeda untuk setiap tujuan (aud) dan
// tidak bisa dibalik ke user_id asli. Ini mencegah dua service yang berbeda saling
// mencocokkan pengguna lewat identitas yang sama (korelasi lintas layanan).
func Pairwise(secret []byte, userID, aud string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(userID + "|" + aud))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// PublicJWK mengubah kunci publik P-256 menjadi bentuk JWK untuk diterbitkan di
// /.well-known/jwks.json, sehingga verifikator token lain tidak perlu tahu format
// internal kunci kita.
func PublicJWK(kid string, pub *ecdsa.PublicKey) map[string]string {
	raw, _ := pub.Bytes() // 0x04 || X(32) || Y(32), encoding tak terkompresi SEC 1
	return map[string]string{
		"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "kid": kid,
		"x": base64.RawURLEncoding.EncodeToString(raw[1:33]),
		"y": base64.RawURLEncoding.EncodeToString(raw[33:65]),
	}
}

// argon2Params dipilih untuk menyeimbangkan ketahanan terhadap serangan tebak massal
// dengan beban memori yang masih wajar di perangkat kecil; slot di hashgate.go
// membatasi berapa hash berjalan bersamaan.
const (
	argon2Time    = 2
	argon2MemKiB  = 19456
	argon2Threads = 1
	argon2KeyLen  = 32
	saltLen       = 16
)

// HashPassword menghasilkan hash argon2id dari kata sandi. Mengembalikan ErrBusy
// bila slot argon2 tidak kunjung kosong.
func HashPassword(ctx context.Context, password string) (string, error) {
	release, err := acquireHash(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argon2Time, argon2MemKiB, argon2Threads, argon2KeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argon2MemKiB, argon2Time, argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash)), nil
}

// VerifyPassword memakai hash tersimpan untuk menghasilkan ulang digest dari kandidat
// dan membandingkannya waktu-konstan, supaya durasi respons tidak membocorkan di
// posisi mana kandidat mulai berbeda dari hash asli.
func VerifyPassword(ctx context.Context, stored, candidate string) (bool, error) {
	// Sscanf dengan %s tidak berhenti di "$" (hanya di spasi), jadi parsing format PHC
	// harus memecah per "$" secara eksplisit.
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, nil
	}
	var memKiB, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memKiB, &timeCost, &threads); err != nil {
		return false, nil
	}
	saltB64, hashB64 := parts[4], parts[5]
	salt, err := base64.RawStdEncoding.DecodeString(saltB64)
	if err != nil {
		return false, nil
	}
	want, err := base64.RawStdEncoding.DecodeString(hashB64)
	if err != nil {
		return false, nil
	}
	release, err := acquireHash(ctx)
	if err != nil {
		return false, err
	}
	defer release()
	got := argon2.IDKey([]byte(candidate), salt, timeCost, memKiB, threads, uint32(len(want))) //nolint:gosec // G115: nilainya kecil dan terbatas
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// EncryptKey dan DecryptKey melindungi kunci privat penandatangan token saat disimpan
// di basis data, sehingga membaca berkas basis data saja tidak cukup untuk memalsukan
// token: penyerang juga perlu KEY_ENCRYPTION_SECRET yang hanya ada di lingkungan proses.
func EncryptKey(secret, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// DecryptKey membuka kunci tanda tangan yang tersimpan terenkripsi.
func DecryptKey(secret, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return nil, fmt.Errorf("ciphertext pendek")
	}
	nonce, ct := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, nil)
}
