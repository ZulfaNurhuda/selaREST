package domain

import (
	"testing"
	"time"
)

func date(t *testing.T, s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestComputeTrendAveragesAndEmpty(t *testing.T) {
	today := date(t, "2026-11-20")
	rows := []CheckinRow{
		{Date: "2026-11-19", Mood: 3, Energy: 2, Sleep: 2, Stress: 4},
		{Date: "2026-11-20", Mood: 4, Energy: 3, Sleep: 3, Stress: 2},
	}
	tr := ComputeTrend(rows, 7, today)
	if tr.Mood == nil || *tr.Mood != 3.5 {
		t.Fatalf("mood rata-rata salah: %v", tr.Mood)
	}
	if tr.Stress == nil || *tr.Stress != 3.0 {
		t.Fatalf("stress rata-rata salah: %v", tr.Stress)
	}

	empty := ComputeTrend(nil, 7, today)
	if empty.Mood != nil {
		t.Fatalf("tanpa check-in harus nil, bukan %v", empty.Mood)
	}
}

func TestComputeStreak(t *testing.T) {
	today := date(t, "2026-11-20")
	cases := []struct {
		name string
		rows []CheckinRow
		want int
	}{
		{"hari ini ada, 3 hari berturut", []CheckinRow{
			{Date: "2026-11-18"}, {Date: "2026-11-19"}, {Date: "2026-11-20"},
		}, 3},
		{"hari ini belum, kemarin ada", []CheckinRow{
			{Date: "2026-11-18"}, {Date: "2026-11-19"},
		}, 2},
		{"putus di tengah", []CheckinRow{
			{Date: "2026-11-15"}, {Date: "2026-11-19"}, {Date: "2026-11-20"},
		}, 2},
		{"lintas pergantian bulan", []CheckinRow{
			{Date: "2026-10-31"}, {Date: "2026-11-01"},
		}, 0}, // today 2026-11-20, tidak nyambung ke hari ini/kemarin
		{"kosong", nil, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			byDate := map[string]CheckinRow{}
			for _, r := range c.rows {
				byDate[r.Date] = r
			}
			got := computeStreak(byDate, today)
			if got != c.want {
				t.Fatalf("%s: streak = %d, mau %d", c.name, got, c.want)
			}
		})
	}
}

func TestComputeFlagsThresholdsAndMinimum(t *testing.T) {
	today := date(t, "2026-11-20")

	// Tepat di ambang: sleep rata-rata 2 -> sleep_low aktif, stress rata-rata 4 -> stress_high aktif.
	rows := []CheckinRow{
		{Date: "2026-11-19", Mood: 3, Energy: 3, Sleep: 2, Stress: 4},
		{Date: "2026-11-20", Mood: 3, Energy: 3, Sleep: 2, Stress: 4},
	}
	byDate := map[string]CheckinRow{}
	for _, r := range rows {
		byDate[r.Date] = r
	}
	flags := computeFlags(byDate, today)
	if !HasFlag(flags, "sleep_low") || !HasFlag(flags, "stress_high") {
		t.Fatalf("flag di ambang harus aktif: %v", flags)
	}
	if HasFlag(flags, "mood_low") || HasFlag(flags, "energy_low") {
		t.Fatalf("flag yang tidak di ambang tidak boleh aktif: %v", flags)
	}

	// Kurang dari 2 check-in dalam jendela 3 hari tidak boleh memicu flag apa pun.
	single := map[string]CheckinRow{"2026-11-20": {Date: "2026-11-20", Sleep: 1, Stress: 5}}
	if got := computeFlags(single, today); got != nil {
		t.Fatalf("satu check-in saja tidak boleh memicu flag: %v", got)
	}

	// Urutan flag harus tetap: sleep_low, stress_high, mood_low, energy_low.
	allRows := map[string]CheckinRow{
		"2026-11-19": {Date: "2026-11-19", Mood: 1, Energy: 1, Sleep: 1, Stress: 5},
		"2026-11-20": {Date: "2026-11-20", Mood: 1, Energy: 1, Sleep: 1, Stress: 5},
	}
	allFlags := computeFlags(allRows, today)
	want := []string{"sleep_low", "stress_high", "mood_low", "energy_low"}
	if len(allFlags) != len(want) {
		t.Fatalf("flags = %v, mau %v", allFlags, want)
	}
	for i := range want {
		if allFlags[i] != want[i] {
			t.Fatalf("urutan flag salah di indeks %d: %v, mau %v", i, allFlags, want)
		}
	}
}
