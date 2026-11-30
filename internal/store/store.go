// Package store membuka SQLite dan menjalankan migrasi. Akses data disembunyikan di
// balik tipe kecil ini supaya mesin penyimpan bisa diganti nanti tanpa menyentuh
// paket lain.
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite" // driver SQLite

	"github.com/zulfanurhuda/selarest-core/migrations"
)

// DB membungkus kolam tulis (satu koneksi) dan kolam baca (beberapa koneksi) ke
// berkas SQLite yang sama. SQLite hanya mengizinkan satu penulis pada satu waktu,
// jadi memaksa semua tulisan lewat satu koneksi di dalam proses mencegah proses ini
// berebut kunci dengan dirinya sendiri (SQLITE_BUSY).
type DB struct {
	Writer *sql.DB
	Reader *sql.DB
}

// Open membuka basis data SQLite.
func Open(path string) (*DB, error) {
	dsn := "file:" + path +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)" +
		"&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)"
	writer, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	reader, err := sql.Open("sqlite", dsn)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	return &DB{Writer: writer, Reader: reader}, nil
}

// Close menghentikan sumber daya yang dipegang.
func (d *DB) Close() {
	_ = d.Writer.Close()
	_ = d.Reader.Close()
}

// Migrate menjalankan migrasi goose tertanam terhadap kolam tulis. Dipanggil sekali
// saat start sehingga skema selalu sinkron dengan versi kode yang berjalan, tanpa
// langkah manual terpisah.
func (d *DB) Migrate(ctx context.Context) error {
	provider, err := goose.NewProvider(goose.DialectSQLite3, d.Writer, migrations.FS)
	if err != nil {
		return fmt.Errorf("goose provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	return nil
}

// WithTx memulai transaksi tulis, menjalankan fn, lalu commit atau rollback. Operasi
// yang harus atomik (hapus akun, rotasi refresh token) wajib memakai ini supaya
// kegagalan di tengah jalan tidak menyisakan sebagian data.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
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
