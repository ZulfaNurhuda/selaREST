package domain

import (
	"context"
	"database/sql"
)

// Deleter memenuhi authapi.UserDataDeleter tanpa perlu mengimpor paket authapi di
// sini (metodenya cocok secara struktural). Dipanggil modul auth di dalam transaksi
// yang sama dengan penghapusan baris identitas, sehingga akun tidak pernah berhenti
// di tengah jalan dengan sebagian data domain masih tersisa.
type Deleter struct{}

// DeleteUserData menghapus seluruh data domain milik pengguna.
func (Deleter) DeleteUserData(ctx context.Context, tx *sql.Tx, userSub string) error {
	for _, stmt := range []string{
		`DELETE FROM checkins WHERE user_sub = ?`,
		`DELETE FROM topic_progress WHERE user_sub = ?`,
		`DELETE FROM quiz_results WHERE user_sub = ?`,
		`DELETE FROM bookmarks WHERE user_sub = ?`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, userSub); err != nil {
			return err
		}
	}
	return nil
}
