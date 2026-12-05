package auth

import (
	"context"
	"errors"
	"os"
	"strconv"
	"time"
)

// ErrBusy berarti semua slot argon2 terpakai dan antrean melewati batas tunggu.
// Handler menjawabnya 503 dengan Retry-After, bukan 401, supaya klien tahu
// kata sandinya belum diperiksa.
var ErrBusy = errors.New("hash kata sandi sedang sibuk")

// Satu hash argon2id memakai argon2MemKiB (sekitar 19 MiB). Tanpa pembatas, N login
// bersamaan memakai N kali itu dan melampaui mem_limit kontainer (160 MiB), sehingga
// proses dimatikan OOM. Dengan slot terbatas, kelebihan permintaan mengantre.
var (
	hashSlots = make(chan struct{}, envPositiveInt("ARGON2_MAX_PARALLEL", 2))
	hashWait  = 8 * time.Second // batas antre sebelum ErrBusy
)

func envPositiveInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return def
}

// acquireHash menunggu slot argon2. Panggil fungsi yang dikembalikan untuk melepas slot.
func acquireHash(ctx context.Context) (func(), error) {
	t := time.NewTimer(hashWait)
	defer t.Stop()
	select {
	case hashSlots <- struct{}{}:
		return func() { <-hashSlots }, nil
	case <-t.C:
		return nil, ErrBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
