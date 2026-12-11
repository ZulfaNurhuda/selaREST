package httpx

import "testing"

func TestExhaustedTidakMengonsumsiJatah(t *testing.T) {
	l := NewLimiter(5) // burst minimum 5
	if l.Exhausted("a") {
		t.Fatal("kunci yang belum pernah dipakai tidak boleh habis")
	}
	for i := 0; i < 5; i++ {
		if !l.Allow("a") {
			t.Fatalf("percobaan %d seharusnya masih punya jatah", i)
		}
	}
	for i := 0; i < 3; i++ {
		if !l.Exhausted("a") {
			t.Fatal("setelah jatah habis, Exhausted harus true")
		}
	}
	if l.Allow("a") {
		t.Fatal("Exhausted tidak boleh mengubah jatah: Allow harus tetap menolak")
	}
	if l.Exhausted("b") {
		t.Fatal("kunci lain tidak boleh ikut habis")
	}
}
