package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound menandai data yang tidak ditemukan.
var ErrNotFound = errors.New("tidak ditemukan")

// ErrConflict menandai data yang bentrok.
var ErrConflict = errors.New("sudah ada")

// User adalah akun pengguna.
type User struct {
	ID          string
	SubSelf     string
	Email       string
	DisplayName string
}

// Repo adalah satu-satunya tempat SQL untuk tabel auth_*, dipisah dari handler agar
// logika alur (register, login, refresh) tetap bisa diuji tanpa basis data nyata
// lewat mock antarmuka ini di tempat lain bila diperlukan.
type Repo struct {
	writer *sql.DB
	reader *sql.DB
}

// NewRepo membuat repositori di atas koneksi tulis dan baca.
func NewRepo(writer, reader *sql.DB) *Repo { return &Repo{writer: writer, reader: reader} }

// CreateUser menyimpan akun baru.
func (r *Repo) CreateUser(ctx context.Context, email, passwordHash, displayName, subSelf string) (User, error) {
	id := uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := r.writer.ExecContext(ctx,
		`INSERT INTO auth_users (id, sub_self, email, password_hash, display_name, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, subSelf, email, passwordHash, displayName, now)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, ErrConflict
		}
		return User{}, err
	}
	return User{ID: id, SubSelf: subSelf, Email: email, DisplayName: displayName}, nil
}

// FindByEmail mencari akun beserta hash kata sandinya lewat email.
func (r *Repo) FindByEmail(ctx context.Context, email string) (User, string, error) {
	var u User
	var hash string
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, sub_self, email, password_hash, display_name FROM auth_users WHERE email = ? COLLATE NOCASE`,
		email).Scan(&u.ID, &u.SubSelf, &u.Email, &hash, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	return u, hash, err
}

func (r *Repo) userByID(ctx context.Context, id string) (User, error) {
	var u User
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, sub_self, email, display_name FROM auth_users WHERE id = ?`, id).
		Scan(&u.ID, &u.SubSelf, &u.Email, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// FindBySub mencari akun lewat subjek token.
func (r *Repo) FindBySub(ctx context.Context, sub string) (User, error) {
	var u User
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, sub_self, email, display_name FROM auth_users WHERE sub_self = ?`, sub).
		Scan(&u.ID, &u.SubSelf, &u.Email, &u.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// hashToken menyimpan hanya digest token, tidak pernah nilai aslinya, sehingga
// kebocoran basis data saja tidak cukup untuk memalsukan sesi pengguna.
func hashToken(raw string) string {
	s := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(s[:])
}

// RefreshToken adalah catatan refresh token.
type RefreshToken struct {
	ID        string
	UserID    string
	FamilyID  string
	ExpiresAt time.Time
	RevokedAt *time.Time
}

// IssueRefreshToken menerbitkan refresh token dalam satu keluarga.
func (r *Repo) IssueRefreshToken(ctx context.Context, userID, familyID string, ttl time.Duration) (raw string, err error) {
	raw = uuid.NewString() + uuid.NewString() // 72 byte acak cukup untuk token buram
	now := time.Now().UTC()
	_, err = r.writer.ExecContext(ctx,
		`INSERT INTO auth_refresh_tokens (id, user_id, family_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), userID, familyID, hashToken(raw), now.Add(ttl).Format(time.RFC3339), now.Format(time.RFC3339))
	return raw, err
}

// FindRefreshToken mencari refresh token dari nilai mentahnya.
func (r *Repo) FindRefreshToken(ctx context.Context, raw string) (RefreshToken, error) {
	var rt RefreshToken
	var expiresAtStr string
	var revokedAtStr sql.NullString
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, user_id, family_id, expires_at, revoked_at FROM auth_refresh_tokens WHERE token_hash = ?`,
		hashToken(raw)).Scan(&rt.ID, &rt.UserID, &rt.FamilyID, &expiresAtStr, &revokedAtStr)
	if errors.Is(err, sql.ErrNoRows) {
		return RefreshToken{}, ErrNotFound
	}
	if err != nil {
		return RefreshToken{}, err
	}
	rt.ExpiresAt, err = time.Parse(time.RFC3339, expiresAtStr)
	if err != nil {
		return RefreshToken{}, err
	}
	if revokedAtStr.Valid {
		t, err := time.Parse(time.RFC3339, revokedAtStr.String)
		if err != nil {
			return RefreshToken{}, err
		}
		rt.RevokedAt = &t
	}
	return rt, nil
}

// RotateRefreshToken mencabut token lama dan menerbitkan yang baru dalam keluarga
// yang sama. Rotasi mendeteksi pemakaian ulang: bila token yang sudah dicabut dipakai
// lagi, itu tanda token dicuri, sehingga pemanggil harus mencabut seluruh keluarga.
func (r *Repo) RotateRefreshToken(ctx context.Context, old RefreshToken, ttl time.Duration) (newRaw string, err error) {
	newRaw = uuid.NewString() + uuid.NewString()
	newID := uuid.NewString()
	now := time.Now().UTC()
	err = withTx(ctx, r.writer, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE auth_refresh_tokens SET revoked_at = ?, replaced_by = ? WHERE id = ?`,
			now.Format(time.RFC3339), newID, old.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO auth_refresh_tokens (id, user_id, family_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			newID, old.UserID, old.FamilyID, hashToken(newRaw), now.Add(ttl).Format(time.RFC3339), now.Format(time.RFC3339))
		return err
	})
	return newRaw, err
}

// RevokeFamily mencabut seluruh token dalam satu keluarga.
func (r *Repo) RevokeFamily(ctx context.Context, familyID string) error {
	_, err := r.writer.ExecContext(ctx,
		`UPDATE auth_refresh_tokens SET revoked_at = ? WHERE family_id = ? AND revoked_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339), familyID)
	return err
}

func withTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// isUniqueViolation mengenali pelanggaran UNIQUE dari pesan error driver modernc.org/sqlite,
// karena driver ini tidak mengekspos tipe error terstruktur untuk kode SQLite.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint")
}
