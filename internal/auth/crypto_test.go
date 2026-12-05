package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPairwiseDifferentPerAudience(t *testing.T) {
	secret := []byte("12345678901234567890123456789012")
	a := Pairwise(secret, "user-1", "service-a")
	b := Pairwise(secret, "user-1", "service-b")
	if a == b {
		t.Fatalf("sub pairwise harus berbeda antar aud, keduanya %q", a)
	}
	if got := Pairwise(secret, "user-1", "service-a"); got != a {
		t.Fatalf("sub pairwise harus stabil untuk (user, aud) yang sama: %q != %q", got, a)
	}
}

func TestPasswordHashRoundtrip(t *testing.T) {
	hash, err := HashPassword(context.Background(), "kata-sandi-yang-cukup-panjang")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(context.Background(), hash, "kata-sandi-yang-cukup-panjang"); err != nil || !ok {
		t.Fatal("kata sandi benar harus lolos verifikasi")
	}
	if ok, _ := VerifyPassword(context.Background(), hash, "kata-sandi-salah"); ok {
		t.Fatal("kata sandi salah tidak boleh lolos verifikasi")
	}
}

func TestEncryptDecryptKeyRoundtrip(t *testing.T) {
	secret := []byte("12345678901234567890123456789012")
	plain := []byte("rahasia-kunci-privat")
	ct, err := EncryptKey(secret, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptKey(secret, ct)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(plain) {
		t.Fatalf("hasil dekripsi tidak sama: %q != %q", got, plain)
	}
}

func TestHashGateBatasiParalel(t *testing.T) {
	oldWait := hashWait
	hashWait = 50 * time.Millisecond
	defer func() { hashWait = oldWait }()

	var rel []func()
	for i := 0; i < cap(hashSlots); i++ {
		r, err := acquireHash(context.Background())
		if err != nil {
			t.Fatalf("slot %d harus tersedia: %v", i, err)
		}
		rel = append(rel, r)
	}
	if _, err := acquireHash(context.Background()); !errors.Is(err, ErrBusy) {
		t.Fatalf("slot penuh harus ErrBusy, dapat %v", err)
	}
	if _, err := HashPassword(context.Background(), "x-kata-sandi-panjang"); !errors.Is(err, ErrBusy) {
		t.Fatalf("HashPassword saat penuh harus ErrBusy, dapat %v", err)
	}
	for _, r := range rel {
		r()
	}
	if r, err := acquireHash(context.Background()); err != nil {
		t.Fatalf("slot harus tersedia setelah dilepas: %v", err)
	} else {
		r()
	}
}
