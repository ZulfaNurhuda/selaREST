package domain

import "sort"

// RiskLevel mengikuti tingkatan rendah < sedang < tinggi. "Rendah" juga berarti
// "aman", bukan absennya informasi: itu dibedakan lewat level kosong "" yang dipakai
// ketika sumber data (misalnya cuaca) gagal diambil.
type RiskLevel string

const (
	// RiskNone dan konstanta berikutnya adalah tingkat risiko.
	RiskNone RiskLevel = ""
	// RiskLow adalah risiko rendah.
	RiskLow RiskLevel = "rendah"
	// RiskMedium adalah risiko sedang.
	RiskMedium RiskLevel = "sedang"
	// RiskHigh adalah risiko tinggi.
	RiskHigh RiskLevel = "tinggi"
)

// RiskFactor adalah satu faktor risiko.
type RiskFactor struct {
	Code  string // HEAT, RAIN, ALTITUDE
	Level RiskLevel
}

// Weather adalah masukan penilaian risiko. Pointer dipakai karena satu atau lebih
// bisa tidak tersedia (sumber eksternal gagal) tanpa menggagalkan penilaian metrik
// lain.
type Weather struct {
	TempMaxC    *float64
	RainProbPct *float64
	ElevationM  *float64
}

// AssessRisk menilai tiga faktor risiko dari data cuaca dan ketinggian. Aktivitas
// "hiking" menaikkan satu tingkat untuk ketiganya karena pejalan kaki jauh lebih
// terdedah pada panas, hujan, dan ketinggian dibanding pengunjung yang naik kendaraan.
// Hasil selalu berisi ketiga kode dalam urutan tetap (HEAT, RAIN, ALTITUDE) supaya
// tampilan di aplikasi konsisten, dan metrik yang nil menghasilkan level kosong
// (bukan "rendah") karena kita memang tidak tahu, bukan tahu bahwa risikonya rendah.
func AssessRisk(w Weather, activity string) []RiskFactor {
	bump := activity == "hiking"
	return []RiskFactor{
		{Code: "HEAT", Level: levelFromThresholds(w.TempMaxC, 33, 35, bump)},
		{Code: "RAIN", Level: levelFromThresholds(w.RainProbPct, 60, 80, bump)},
		{Code: "ALTITUDE", Level: levelFromThresholds(w.ElevationM, 1500, 2500, bump)},
	}
}

func levelFromThresholds(v *float64, mediumAt, highAt float64, bumpOneLevel bool) RiskLevel {
	if v == nil {
		return RiskNone
	}
	level := RiskLow
	switch {
	case *v >= highAt:
		level = RiskHigh
	case *v >= mediumAt:
		level = RiskMedium
	}
	if bumpOneLevel {
		level = bumpLevel(level)
	}
	return level
}

func bumpLevel(l RiskLevel) RiskLevel {
	switch l {
	case RiskLow:
		return RiskMedium
	case RiskMedium:
		return RiskHigh
	default:
		return l
	}
}

// MedicalAccessInput adalah masukan skor akses faskes.
type MedicalAccessInput struct {
	NearestKm            *float64 // nil bila tidak ada faskes sama sekali
	FacilitiesWithin10km int
	EmergencyUnitKm      *float64 // nil bila tidak ada unit gawat darurat dalam radius pencarian
}

// AccessScore menghitung skor 0..100 dari jarak ke faskes terdekat, jumlah faskes
// dalam 10 km, dan jarak ke unit gawat darurat terdekat. Rumus memberi bobot
// terbesar pada kedekatan unit gawat darurat karena itu yang paling menentukan saat
// keadaan darurat sungguhan, diikuti jarak ke faskes mana pun, lalu jumlah pilihan.
func AccessScore(in MedicalAccessInput) (score int, level string) {
	if in.NearestKm == nil {
		return 0, "terbatas"
	}
	distanceComponent := clamp01(1 - *in.NearestKm/20)
	countComponent := clampFloat(float64(in.FacilitiesWithin10km), 0, 5) / 5
	emergencyComponent := 0.0
	if in.EmergencyUnitKm != nil {
		emergencyComponent = clamp01(1 - *in.EmergencyUnitKm/25)
	}
	raw := 50*distanceComponent + 20*countComponent + 30*emergencyComponent
	score = int(raw + 0.5)
	switch {
	case score >= 70:
		level = "baik"
	case score >= 40:
		level = "sedang"
	default:
		level = "terbatas"
	}
	return score, level
}

func clamp01(v float64) float64 { return clampFloat(v, 0, 1) }

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ChecklistItem adalah satu baris aturan checklist seperti tersimpan di basis data.
type ChecklistItem struct {
	RiskCode string // GENERAL, HEAT, RAIN, ALTITUDE, ACCESS
	Level    string // semua, sedang, tinggi, terbatas
	Text     string
	TopicID  string // boleh kosong
}

// BuildChecklist menyusun daftar saran yang relevan: butir umum selalu ada, butir
// per faktor risiko hanya muncul bila levelnya sudah sedang atau tinggi (level
// rendah dianggap tidak perlu disebut, supaya daftar tidak penuh hal sepele), dan
// butir akses hanya bila skor akses faskes terbatas. Duplikat teks dibuang supaya
// dua aturan yang kebetulan menghasilkan saran yang sama tidak tampil dua kali.
func BuildChecklist(items []ChecklistItem, risks []RiskFactor, accessLevel string) []string {
	var texts []string
	for _, it := range selectChecklist(items, risks, accessLevel) {
		texts = append(texts, it.Text)
	}
	return texts
}

// ChecklistTopicIDs mengembalikan `topic_id` (tanpa duplikat, kosong dilewati) dari
// butir checklist yang TERPILIH oleh risks dan accessLevel yang sama seperti
// BuildChecklist, supaya "topik terkait" di respons selalu konsisten dengan
// checklist yang ditampilkan.
func ChecklistTopicIDs(items []ChecklistItem, risks []RiskFactor, accessLevel string) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range selectChecklist(items, risks, accessLevel) {
		if it.TopicID != "" && !seen[it.TopicID] {
			seen[it.TopicID] = true
			out = append(out, it.TopicID)
		}
	}
	return out
}

// selectChecklist menerapkan aturan kapan satu butir checklist relevan: butir umum
// selalu ikut, butir per faktor risiko hanya muncul bila levelnya sedang atau tinggi,
// dan butir akses hanya muncul bila akses benar-benar terbatas. Duplikat teks dibuang
// supaya dua aturan yang kebetulan menghasilkan saran sama tidak tampil dua kali.
func selectChecklist(items []ChecklistItem, risks []RiskFactor, accessLevel string) []ChecklistItem {
	riskLevelByCode := map[string]RiskLevel{}
	for _, r := range risks {
		riskLevelByCode[r.Code] = r.Level
	}

	seenText := map[string]bool{}
	var out []ChecklistItem
	add := func(it ChecklistItem) {
		if !seenText[it.Text] {
			seenText[it.Text] = true
			out = append(out, it)
		}
	}
	for _, it := range items {
		switch it.RiskCode {
		case "GENERAL":
			add(it)
		case "ACCESS":
			if it.Level == accessLevel && accessLevel == "terbatas" {
				add(it)
			}
		default:
			lvl := riskLevelByCode[it.RiskCode]
			if (lvl == RiskMedium || lvl == RiskHigh) && string(lvl) == it.Level {
				add(it)
			}
		}
	}
	return out
}

// RelatedTopics mengumpulkan id topik dari butir checklist yang terpilih ditambah
// topik yang risk_codes-nya memuat kode faktor berlevel sedang atau tinggi, tanpa
// duplikat dan dibatasi maksimal 4 supaya kartu "topik terkait" di aplikasi tetap
// ringkas.
func RelatedTopics(checklistTopicIDs []string, risks []RiskFactor, topics []TopicFull, extra []string) []string {
	activeCodes := map[string]bool{}
	for _, r := range risks {
		if r.Level == RiskMedium || r.Level == RiskHigh {
			activeCodes[r.Code] = true
		}
	}

	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range checklistTopicIDs {
		add(id)
	}
	for _, id := range extra {
		add(id)
	}
	// Topik yang cocok dengan kode risiko aktif diurutkan berdasarkan id supaya
	// hasilnya stabil antar pemanggilan, lalu ditambahkan sampai batas tercapai.
	var matched []string
	for _, t := range topics {
		for _, code := range t.RiskCodes {
			if activeCodes[code] {
				matched = append(matched, t.ID)
				break
			}
		}
	}
	sort.Strings(matched)
	for _, id := range matched {
		add(id)
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}
