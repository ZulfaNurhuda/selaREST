// Package auth menangani akun, token, dan klien API.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// APIClient adalah klien API terdaftar.
type APIClient struct {
	ID     string
	Name   string
	Scopes []string
	Tier   string
}

// RegisterClient membuat API key baru dengan tier basic. Hanya 24 byte acak yang
// pernah ada dalam bentuk asli, kembali sekali di respons; sejak itu kita hanya
// menyimpan hash-nya, seperti kata sandi.
func (r *Repo) RegisterClient(ctx context.Context, name, contact string) (id, rawKey string, err error) {
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return "", "", err
	}
	encoded := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret))
	prefix := encoded[:8]
	rawKey = "ak_" + encoded
	id = uuid.NewString()
	sum := sha256.Sum256([]byte(rawKey))
	_, err = r.writer.ExecContext(ctx,
		`INSERT INTO auth_api_clients (id, name, contact, key_prefix, key_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, name, contact, prefix, hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339))
	return id, rawKey, err
}

// VerifyClientKey mencocokkan key mentah terhadap hash tersimpan dan mengembalikan
// identitas klien bila cocok, belum dicabut.
func (r *Repo) VerifyClientKey(ctx context.Context, rawKey string) (APIClient, error) {
	sum := sha256.Sum256([]byte(rawKey))
	want := hex.EncodeToString(sum[:])
	var c APIClient
	var scopesCSV string
	var revokedAt sql.NullString
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, name, scopes, tier, revoked_at FROM auth_api_clients WHERE key_hash = ?`, want).
		Scan(&c.ID, &c.Name, &scopesCSV, &c.Tier, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return APIClient{}, ErrNotFound
	}
	if err != nil {
		return APIClient{}, err
	}
	if revokedAt.Valid {
		return APIClient{}, ErrNotFound
	}
	if scopesCSV != "" {
		c.Scopes = strings.Fields(scopesCSV)
	}
	return c, nil
}

// GrantClientScopes menaikkan tier dan scope klien secara manual, dipanggil lewat
// subperintah admin (bukan endpoint publik) sesuai kebijakan pemberian hak tinggi.
func (r *Repo) GrantClientScopes(ctx context.Context, clientID, tier string, scopes []string) error {
	_, err := r.writer.ExecContext(ctx,
		`UPDATE auth_api_clients SET tier = ?, scopes = ? WHERE id = ?`,
		tier, strings.Join(scopes, " "), clientID)
	return err
}
