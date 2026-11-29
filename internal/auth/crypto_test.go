package auth

import "testing"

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
	hash, err := HashPassword("kata-sandi-yang-cukup-panjang")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "kata-sandi-yang-cukup-panjang") {
		t.Fatal("kata sandi benar harus lolos verifikasi")
	}
	if VerifyPassword(hash, "kata-sandi-salah") {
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
