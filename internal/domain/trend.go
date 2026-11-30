// Package domain memuat aturan dan data domain wellbeing: check-in, tren, literasi,
// dan bookmark. Paket ini tidak pernah mengimpor internal/auth secara langsung;
// identitas pengguna masuk hanya sebagai string sub lewat authapi.Principal.
package domain

import (
	"slices"
	"time"
)

// CheckinRow adalah satu baris check-in, cukup untuk perhitungan tren dan untuk
// ditampilkan di daftar/kalender.
type CheckinRow struct {
	Date   string `json:"date"` // YYYY-MM-DD
	Mood   int    `json:"mood"`
	Energy int    `json:"energy"`
	Sleep  int    `json:"sleep"`
	Stress int    `json:"stress"`
}

// Ambang penanda tren. Dipisah sebagai konstanta (bukan nilai tersebar di logika)
// supaya mudah disetel ulang tanpa menyentuh algoritma penghitungnya.
const (
	thresholdSleepLow   = 2 // rata-rata tidur <= nilai ini
	thresholdStressHigh = 4 // rata-rata stres >= nilai ini
	thresholdMoodLow    = 2
	thresholdEnergyLow  = 2
	flagWindowDays      = 3
	flagMinCheckins     = 2
)

// Trend merangkum tren check-in.
type Trend struct {
	Days   []CheckinRow
	Mood   *float64
	Energy *float64
	Sleep  *float64
	Stress *float64
	Streak int
	Flags  []string
}

// ComputeTrend menghitung rata-rata jendela `days` hari, flag tren dari 3 hari
// terakhir, dan streak dari seluruh riwayat. all harus sudah terurut tanggal naik
// dan mencakup setidaknya `days` hari terakhir plus riwayat untuk menghitung streak
// (pemanggil yang menyiapkan query, bukan fungsi ini, supaya ComputeTrend tetap
// fungsi murni yang mudah diuji tanpa basis data).
func ComputeTrend(all []CheckinRow, windowDays int, today time.Time) Trend {
	byDate := map[string]CheckinRow{}
	for _, c := range all {
		byDate[c.Date] = c
	}

	var windowRows []CheckinRow
	for i := windowDays - 1; i >= 0; i-- {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		if c, ok := byDate[d]; ok {
			windowRows = append(windowRows, c)
		}
	}

	t := Trend{Days: windowRows}
	t.Mood = avgOf(windowRows, func(c CheckinRow) int { return c.Mood })
	t.Energy = avgOf(windowRows, func(c CheckinRow) int { return c.Energy })
	t.Sleep = avgOf(windowRows, func(c CheckinRow) int { return c.Sleep })
	t.Stress = avgOf(windowRows, func(c CheckinRow) int { return c.Stress })

	t.Streak = computeStreak(byDate, today)
	t.Flags = computeFlags(byDate, today)
	return t
}

func avgOf(rows []CheckinRow, pick func(CheckinRow) int) *float64 {
	if len(rows) == 0 {
		return nil
	}
	sum := 0
	for _, r := range rows {
		sum += pick(r)
	}
	avg := roundTo1(float64(sum) / float64(len(rows)))
	return &avg
}

func roundTo1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10
}

// computeStreak mulai dari hari ini (atau kemarin bila hari ini belum check-in) dan
// menghitung mundur hari berturut-turut yang punya check-in.
func computeStreak(byDate map[string]CheckinRow, today time.Time) int {
	start := today
	if _, ok := byDate[today.Format("2006-01-02")]; !ok {
		start = today.AddDate(0, 0, -1)
	}
	streak := 0
	d := start
	for {
		if _, ok := byDate[d.Format("2006-01-02")]; !ok {
			break
		}
		streak++
		d = d.AddDate(0, 0, -1)
	}
	return streak
}

// computeFlags dihitung dari 3 hari terakhir dan hanya bila ada minimal 2 check-in
// di jendela itu, supaya satu catatan ekstrem saja tidak langsung memicu peringatan.
// Urutan flag dalam slice hasil selalu tetap, bukan urutan ditemukannya kondisi,
// supaya tampilan di aplikasi konsisten.
func computeFlags(byDate map[string]CheckinRow, today time.Time) []string {
	var rows []CheckinRow
	for i := range flagWindowDays {
		d := today.AddDate(0, 0, -i).Format("2006-01-02")
		if c, ok := byDate[d]; ok {
			rows = append(rows, c)
		}
	}
	if len(rows) < flagMinCheckins {
		return nil
	}
	avgSleep := *avgOf(rows, func(c CheckinRow) int { return c.Sleep })
	avgStress := *avgOf(rows, func(c CheckinRow) int { return c.Stress })
	avgMood := *avgOf(rows, func(c CheckinRow) int { return c.Mood })
	avgEnergy := *avgOf(rows, func(c CheckinRow) int { return c.Energy })

	var flags []string
	if avgSleep <= thresholdSleepLow {
		flags = append(flags, "sleep_low")
	}
	if avgStress >= thresholdStressHigh {
		flags = append(flags, "stress_high")
	}
	if avgMood <= thresholdMoodLow {
		flags = append(flags, "mood_low")
	}
	if avgEnergy <= thresholdEnergyLow {
		flags = append(flags, "energy_low")
	}
	return flags
}

// HasFlag memeriksa apakah sebuah flag ada.
func HasFlag(flags []string, name string) bool {
	return slices.Contains(flags, name)
}
