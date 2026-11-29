package domain

import "testing"

func TestRecommendScoringAndOrder(t *testing.T) {
	topics := []Topic{
		{ID: "tidur", Title: "Tidur"},
		{ID: "stres", Title: "Mengelola stres"},
		{ID: "aktivitas", Title: "Aktivitas fisik"},
		{ID: "nutrisi", Title: "Hidrasi"},
	}
	// sleep_low aktif -> tidur +50. tidur belum dibaca -> +20 = 70.
	// stres sudah dibaca dan tidak ada flag cocok, tapi kuis rendah -> +30.
	readTopicIDs := map[string]bool{"stres": true}
	quiz := LatestQuizPercent{"stres": 50}

	recs := Recommend(topics, []string{"sleep_low"}, readTopicIDs, quiz)

	if len(recs) == 0 || recs[0].TopicID != "tidur" || recs[0].Score != 70 {
		t.Fatalf("urutan/skor teratas salah: %+v", recs)
	}
	if recs[0].Reason != "Tidurmu rendah 3 hari terakhir" {
		t.Fatalf("alasan teratas salah: %q", recs[0].Reason)
	}

	found := false
	for _, r := range recs {
		if r.TopicID == "stres" {
			found = true
			if r.Score != scoreLowQuizResult {
				t.Fatalf("skor stres salah: %d", r.Score)
			}
		}
		if r.TopicID == "aktivitas" || r.TopicID == "nutrisi" {
			if r.Score != scoreUnread {
				t.Fatalf("topik tanpa flag/kuis hanya dapat skor belum-dibaca: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("stres harus ikut muncul karena skor kuis rendah")
	}
}

func TestRecommendCapsAtFive(t *testing.T) {
	var topics []Topic
	for i := range 8 {
		topics = append(topics, Topic{ID: string(rune('a' + i)), Title: string(rune('a' + i))})
	}
	recs := Recommend(topics, nil, map[string]bool{}, nil)
	if len(recs) != maxRecommendations {
		t.Fatalf("jumlah rekomendasi = %d, mau %d", len(recs), maxRecommendations)
	}
}
