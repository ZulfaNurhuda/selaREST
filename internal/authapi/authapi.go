// Package authapi adalah antarmuka kecil yang dipakai modul domain untuk mengenali
// pemanggil, sengaja dipisah dari modul auth supaya domain tidak pernah bergantung
// langsung padanya (dan modul auth bisa diekstrak jadi service sendiri nanti tanpa
// menulis ulang domain).
package authapi

import (
	"context"
	"database/sql"
	"net/http"
)

// Kind menyatakan jenis pemanggil.
type Kind string

const (
	// Anon dan konstanta berikutnya adalah jenis pemanggil yang dikenal.
	Anon Kind = "anon"
	// Client adalah aplikasi lain yang memakai API key.
	Client Kind = "client"
	// User adalah pengguna yang membawa token.
	User Kind = "user"
	// UserClient adalah pengguna yang datang lewat aplikasi lain.
	UserClient Kind = "user+client"
)

// Principal adalah identitas pemanggil yang sudah diverifikasi.
type Principal struct {
	Kind     Kind
	UserSub  string   // sub token; kosong bila tidak ada Bearer
	Issuer   string   // iss token (untuk pengguna eksternal)
	ClientID string   // id key; kosong bila tidak ada key
	Tier     string   // basic, write, admin
	Scopes   []string // scope token
}

// Authenticator mengenali pemanggil dari header permintaan. Error berarti kredensial
// ada tetapi tidak valid (harus dijawab 401 oleh middleware Identify), sedangkan tidak
// ada kredensial sama sekali bukan error.
type Authenticator interface {
	Identify(r *http.Request) (Principal, error)
}

// UserDataDeleter dipenuhi modul domain dan dipanggil modul auth saat hapus akun, di
// dalam transaksi yang sama dengan penghapusan baris auth, supaya tidak ada data
// domain yang tersisa bila sebagian penghapusan gagal.
type UserDataDeleter interface {
	DeleteUserData(ctx context.Context, tx *sql.Tx, userSub string) error
}
