package domain

import (
	"testing"
	"time"
)

// TestTodayIsLocalMidnightNotUTCTruncated mencegah regresi: time.Truncate(24h)
// membulatkan ke kelipatan 24 jam sejak epoch UTC, bukan ke tengah malam zona
// waktu lokal. Untuk Asia/Jakarta (UTC+7), ini membuat "hari ini" salah
// dihitung menjadi hari sebelumnya setiap kali jam lokal masih di bawah jam
// 07:00, yang pada gilirannya membuat validasi tanggal (check-in, rentang
// prakiraan cuaca) menolak tanggal hari ini yang sebenarnya valid.
func TestTodayIsLocalMidnightNotUTCTruncated(t *testing.T) {
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Skip("zona waktu Asia/Jakarta tidak tersedia di lingkungan uji")
	}

	m := &Module{tz: jakarta}
	got := m.today()

	nowLocal := time.Now().In(jakarta)
	wantY, wantM, wantD := nowLocal.Date()
	gotY, gotM, gotD := got.Date()

	if wantY != gotY || wantM != gotM || wantD != gotD {
		t.Fatalf("today() = %v (tanggal %d-%d-%d), mau tanggal lokal %d-%d-%d",
			got, gotY, gotM, gotD, wantY, wantM, wantD)
	}
	if got.Hour() != 0 || got.Minute() != 0 || got.Second() != 0 {
		t.Fatalf("today() harus tepat tengah malam, dapat jam %02d:%02d:%02d", got.Hour(), got.Minute(), got.Second())
	}
	if got.Location() != jakarta {
		t.Fatalf("today() harus berada di zona waktu lokal, dapat %v", got.Location())
	}
}
