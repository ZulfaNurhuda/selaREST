package domain

import "testing"

func f(v float64) *float64 { return &v }

func TestAssessRiskThresholdsAndHikingBump(t *testing.T) {
	cases := []struct {
		name     string
		w        Weather
		activity string
		want     map[string]RiskLevel
	}{
		{"semua di bawah ambang", Weather{TempMaxC: f(30), RainProbPct: f(10), ElevationM: f(500)}, "",
			map[string]RiskLevel{"HEAT": RiskLow, "RAIN": RiskLow, "ALTITUDE": RiskLow}},
		{"tepat di ambang sedang", Weather{TempMaxC: f(33), RainProbPct: f(60), ElevationM: f(1500)}, "",
			map[string]RiskLevel{"HEAT": RiskMedium, "RAIN": RiskMedium, "ALTITUDE": RiskMedium}},
		{"tepat di ambang tinggi", Weather{TempMaxC: f(35), RainProbPct: f(80), ElevationM: f(2500)}, "",
			map[string]RiskLevel{"HEAT": RiskHigh, "RAIN": RiskHigh, "ALTITUDE": RiskHigh}},
		{"hiking menaikkan satu level dari rendah", Weather{TempMaxC: f(30), RainProbPct: f(10), ElevationM: f(500)}, "hiking",
			map[string]RiskLevel{"HEAT": RiskMedium, "RAIN": RiskMedium, "ALTITUDE": RiskMedium}},
		{"hiking tidak menaikkan dari tinggi", Weather{TempMaxC: f(35), RainProbPct: f(80), ElevationM: f(2500)}, "hiking",
			map[string]RiskLevel{"HEAT": RiskHigh, "RAIN": RiskHigh, "ALTITUDE": RiskHigh}},
		{"metrik nil menghasilkan level kosong", Weather{}, "",
			map[string]RiskLevel{"HEAT": RiskNone, "RAIN": RiskNone, "ALTITUDE": RiskNone}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AssessRisk(c.w, c.activity)
			if len(got) != 3 || got[0].Code != "HEAT" || got[1].Code != "RAIN" || got[2].Code != "ALTITUDE" {
				t.Fatalf("urutan kode risiko harus tetap HEAT,RAIN,ALTITUDE: %+v", got)
			}
			for _, g := range got {
				if g.Level != c.want[g.Code] {
					t.Fatalf("%s: level %s = %q, mau %q", c.name, g.Code, g.Level, c.want[g.Code])
				}
			}
		})
	}
}

func TestAccessScoreBoundaries(t *testing.T) {
	cases := []struct {
		name      string
		in        MedicalAccessInput
		wantLevel string
	}{
		{"tidak ada faskes sama sekali", MedicalAccessInput{}, "terbatas"},
		{"satu faskes sangat dekat dengan gawat darurat", MedicalAccessInput{
			NearestKm: f(0.5), FacilitiesWithin10km: 1, EmergencyUnitKm: f(0.5),
		}, "baik"},
		{"faskes agak dekat tanpa gawat darurat", MedicalAccessInput{
			NearestKm: f(5), FacilitiesWithin10km: 3, EmergencyUnitKm: nil,
		}, "sedang"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			score, level := AccessScore(c.in)
			if level != c.wantLevel {
				t.Fatalf("%s: score=%d level=%q, mau level %q", c.name, score, level, c.wantLevel)
			}
		})
	}
}

func TestBuildChecklistDedupeAndLevelGating(t *testing.T) {
	items := []ChecklistItem{
		{RiskCode: "GENERAL", Level: "semua", Text: "Simpan nomor faskes terdekat"},
		{RiskCode: "HEAT", Level: "sedang", Text: "Bawa air minum"},
		{RiskCode: "HEAT", Level: "tinggi", Text: "Hindari aktivitas berat siang hari"},
		{RiskCode: "RAIN", Level: "sedang", Text: "Bawa jas hujan"},
		{RiskCode: "ACCESS", Level: "terbatas", Text: "Siapkan P3K sendiri"},
	}

	// HEAT sedang: hanya butir level "sedang" yang muncul, bukan "tinggi".
	risks := []RiskFactor{{Code: "HEAT", Level: RiskMedium}, {Code: "RAIN", Level: RiskLow}}
	got := BuildChecklist(items, risks, "baik")
	want := []string{"Simpan nomor faskes terdekat", "Bawa air minum"}
	if !equalStrings(got, want) {
		t.Fatalf("checklist HEAT sedang = %v, mau %v", got, want)
	}

	// Level rendah tidak memicu butir apa pun selain GENERAL.
	risks = []RiskFactor{{Code: "HEAT", Level: RiskLow}, {Code: "RAIN", Level: RiskLow}}
	got = BuildChecklist(items, risks, "baik")
	if !equalStrings(got, []string{"Simpan nomor faskes terdekat"}) {
		t.Fatalf("checklist level rendah seharusnya hanya GENERAL: %v", got)
	}

	// Akses terbatas menambahkan butir ACCESS.
	got = BuildChecklist(items, nil, "terbatas")
	if !equalStrings(got, []string{"Simpan nomor faskes terdekat", "Siapkan P3K sendiri"}) {
		t.Fatalf("checklist akses terbatas salah: %v", got)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] { //nolint:gosec // G602: panjang sudah diperiksa
			return false
		}
	}
	return true
}
