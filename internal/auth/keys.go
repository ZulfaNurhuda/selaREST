package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// signingKey adalah kunci penandatangan dalam bentuk siap pakai (sudah didekripsi).
// Disimpan di memori hanya selama proses berjalan, tidak pernah ditulis ke disk polos.
type signingKey struct {
	Kid        string
	Private    *ecdsa.PrivateKey
	ActiveFrom time.Time
	RetireAt   *time.Time
}

// KeyStore menjaga kunci penandatangan aktif di memori dan menyinkronkannya dengan
// basis data. Membaca kunci dari memori (bukan query setiap kali) membuat penandatanganan
// token tidak terbebani biaya dekripsi berulang pada jalur permintaan yang sering dipanggil.
type KeyStore struct {
	db            *sql.DB
	encryptSecret []byte
	active        *signingKey
}

// NewKeyStore membuat penyimpanan kunci tanda tangan.
func NewKeyStore(db *sql.DB, encryptSecret []byte) *KeyStore {
	return &KeyStore{db: db, encryptSecret: encryptSecret}
}

// EnsureActiveKey memuat kunci aktif dari basis data, atau membuat yang baru bila
// belum ada satu pun. Dipanggil sekali saat start agar service selalu punya kunci
// untuk menandatangani token sejak permintaan pertama.
func (ks *KeyStore) EnsureActiveKey(ctx context.Context) error {
	row := ks.db.QueryRowContext(ctx,
		`SELECT kid, private_key_enc, active_from FROM auth_signing_keys WHERE retire_at IS NULL ORDER BY active_from DESC LIMIT 1`)
	var kid string
	var encBytes []byte
	var activeFromStr string
	err := row.Scan(&kid, &encBytes, &activeFromStr)
	if errors.Is(err, sql.ErrNoRows) {
		return ks.rotate(ctx)
	}
	if err != nil {
		return fmt.Errorf("muat kunci aktif: %w", err)
	}
	der, err := DecryptKey(ks.encryptSecret, encBytes)
	if err != nil {
		return fmt.Errorf("dekripsi kunci: %w", err)
	}
	priv, err := x509.ParseECPrivateKey(der)
	if err != nil {
		return fmt.Errorf("urai kunci privat: %w", err)
	}
	activeFrom, err := time.Parse(time.RFC3339, activeFromStr)
	if err != nil {
		return err
	}
	ks.active = &signingKey{Kid: kid, Private: priv, ActiveFrom: activeFrom}
	return nil
}

// Rotate membuat kunci baru menjadi aktif dan menandai kunci lama pensiun setelah
// dua kali masa berlaku refresh token, supaya token yang ditandatangani kunci lama
// masih bisa diverifikasi (lewat JWKS) sampai benar-benar kedaluwarsa.
func (ks *KeyStore) Rotate(ctx context.Context, refreshTTL time.Duration) error {
	if ks.active != nil {
		retireAt := time.Now().Add(2 * refreshTTL).UTC().Format(time.RFC3339)
		if _, err := ks.db.ExecContext(ctx,
			`UPDATE auth_signing_keys SET retire_at = ? WHERE kid = ? AND retire_at IS NULL`,
			retireAt, ks.active.Kid); err != nil {
			return fmt.Errorf("tandai kunci lama pensiun: %w", err)
		}
	}
	return ks.rotate(ctx)
}

func (ks *KeyStore) rotate(ctx context.Context) error {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return err
	}
	enc, err := EncryptKey(ks.encryptSecret, der)
	if err != nil {
		return err
	}
	kid := uuid.NewString()
	jwk, err := json.Marshal(PublicJWK(kid, &priv.PublicKey))
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if _, err := ks.db.ExecContext(ctx,
		`INSERT INTO auth_signing_keys (kid, alg, private_key_enc, public_jwk, active_from) VALUES (?, 'ES256', ?, ?, ?)`,
		kid, enc, string(jwk), now.Format(time.RFC3339)); err != nil {
		return fmt.Errorf("simpan kunci baru: %w", err)
	}
	ks.active = &signingKey{Kid: kid, Private: priv, ActiveFrom: now}
	return nil
}

func (ks *KeyStore) Active() *signingKey { return ks.active } //nolint:revive // hanya dipakai di dalam modul

// JWKS mengembalikan kumpulan kunci publik yang masih berlaku (aktif dan yang sedang
// masa transisi pensiun), dalam bentuk siap pakai untuk endpoint /.well-known/jwks.json.
func (ks *KeyStore) JWKS(ctx context.Context) (map[string]any, error) {
	rows, err := ks.db.QueryContext(ctx,
		`SELECT public_jwk FROM auth_signing_keys WHERE retire_at IS NULL OR retire_at > ?`,
		time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	keys := []json.RawMessage{}
	for rows.Next() {
		var jwk string
		if err := rows.Scan(&jwk); err != nil {
			return nil, err
		}
		keys = append(keys, json.RawMessage(jwk))
	}
	return map[string]any{"keys": keys}, rows.Err()
}
