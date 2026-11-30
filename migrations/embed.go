// Package migrations menanam berkas migrasi goose supaya bisa diakses dari internal/store
// (go:embed tidak boleh memakai ".." untuk naik direktori).
package migrations

import "embed"

// FS memuat berkas migrasi SQL.
//
//go:embed *.sql
var FS embed.FS
