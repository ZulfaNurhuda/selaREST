package domain

import (
	"sort"
	"strings"
)

// Bobot skor rekomendasi dan pemetaan flag ke topik. Dipisah sebagai nilai bernama
// (bukan angka tersebar di tengah logika) supaya mudah disetel tanpa membongkar
// algoritmanya.
const (
	scoreFlagMatch     = 50
	scoreUnread        = 20
	scoreLowQuizResult = 30
	lowQuizThreshold   = 60 // persen
	maxRecommendations = 5
)

// Topic adalah bentuk ringkas topik yang dibutuhkan untuk menghitung rekomendasi,
// terpisah dari bentuk lengkap (dengan body_md) yang dikembalikan endpoint detail.
type Topic struct {
	ID      string
	Title   string
	Summary string
}

// LatestQuizPercent memetakan topik ke persen skor terakhir.
type LatestQuizPercent map[string]int // topic_id -> persen skor terakhir (0..100)

// Recommendation adalah satu rekomendasi topik.
type Recommendation struct {
	TopicID string
	Title   string
	Summary string
	Score   int
	Reason  string
}

// Recommend menghitung skor dan alasan tiap topik dari flag tren aktif, status
// progres baca, dan hasil kuis terakhir, lalu mengembalikan maksimal 5 topik dengan
// skor tertinggi (urut skor menurun, lalu judul, untuk hasil yang stabil).
func Recommend(topics []Topic, activeFlags []string, readTopicIDs map[string]bool, latestQuizPercent LatestQuizPercent) []Recommendation {
	flagTopics := map[string]string{} // topic_id -> nama flag yang cocok (prioritas flag pertama yang cocok)
	for _, flag := range []string{"sleep_low", "stress_high", "energy_low", "mood_low"} {
		if !HasFlag(activeFlags, flag) {
			continue
		}
		for _, tid := range []string{conditionID(activeFlags), flagCategory[flag]} {
			if _, exists := flagTopics[tid]; !exists {
				flagTopics[tid] = flag
			}
		}
	}

	var out []Recommendation
	for _, t := range topics {
		// Materi untuk kombinasi kondisi lain tidak relevan bagi pengguna ini.
		if strings.HasPrefix(t.ID, conditionPrefix) && t.ID != conditionID(activeFlags) {
			continue
		}
		score := 0
		var reason string

		if flag, ok := flagTopics[t.ID]; ok {
			score += scoreFlagMatch
			reason = flagReasonText(flag)
		}
		lowQuiz := latestQuizPercent[t.ID] > 0 && latestQuizPercent[t.ID] < lowQuizThreshold
		if lowQuiz {
			score += scoreLowQuizResult
			if reason == "" {
				reason = "Skor kuis terakhirmu di bawah 60 persen"
			}
		}
		if !readTopicIDs[t.ID] {
			score += scoreUnread
			if reason == "" {
				reason = "Belum kamu baca"
			}
		}
		if score > 0 {
			out = append(out, Recommendation{TopicID: t.ID, Title: t.Title, Summary: t.Summary, Score: score, Reason: reason})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Title < out[j].Title
	})
	if len(out) > maxRecommendations {
		out = out[:maxRecommendations]
	}
	return out
}

func flagReasonText(flag string) string {
	switch flag {
	case "sleep_low":
		return "Tidurmu rendah 3 hari terakhir"
	case "stress_high":
		return "Stresmu tinggi 3 hari terakhir"
	case "energy_low":
		return "Energimu rendah 3 hari terakhir"
	case "mood_low":
		return "Moodmu rendah 3 hari terakhir"
	default:
		return ""
	}
}
