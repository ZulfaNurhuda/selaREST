package domain

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestContentMadeOnceAndInvalidDiscarded(t *testing.T) {
	m := newTestModule(t)
	ctx := context.Background()

	if topics, _ := m.repo.ListTopics(ctx, ""); len(topics) != 0 {
		t.Fatalf("basis data baru tidak boleh berisi topik: %d", len(topics))
	}

	calls := 0
	write := func(ctx context.Context, category string, flags []string) (article, error) {
		calls++
		return fakeWrite(ctx, category, flags)
	}
	job := contentJob{id: "kondisi-sleep_low-stress_high", category: "tidur", flags: []string{"sleep_low", "stress_high"}}
	m.makeContent(ctx, write, job)
	m.makeContent(ctx, write, job)
	topic, body, err := m.repo.GetTopic(ctx, job.id)
	if err != nil || calls != 1 || topic.Category != "tidur" || !strings.HasSuffix(body, disclaimer) {
		t.Fatalf("materi: calls=%d topik=%+v err=%v", calls, topic, err)
	}

	bad := 0
	m.makeContent(ctx, func(context.Context, string, []string) (article, error) {
		bad++
		return article{Title: "Judul", Summary: "Ringkasan cukup panjang", Body: "pendek"}, nil
	}, contentJob{id: "stres", category: "stres"})
	if ok, _ := m.repo.TopicExists(ctx, "stres"); ok || bad != 3 {
		t.Fatalf("materi tidak valid harus dibuang setelah 3 kali: ada=%v coba=%d", ok, bad)
	}
}

func TestLiveWriterSendsOnlyCategoryAndFlags(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		got = r.URL.Path + " " + r.Header.Get("Authorization") + " " + string(buf[:n])
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"title\":\"A\",\"summary\":\"B\",\"body\":\"C\"}"}}]}`))
	}))
	defer srv.Close()
	a, err := LLMConfig{BaseURL: srv.URL, APIKey: "k", Model: "m", Timeout: time.Second}.writer()(context.Background(), "tidur", []string{"sleep_low"})
	if err != nil || a.Title != "A" || !strings.HasPrefix(got, "/chat/completions Bearer k ") ||
		!strings.Contains(got, "Kategori: tidur. Kondisi pembaca: kurang tidur.") {
		t.Fatalf("err=%v artikel=%+v permintaan=%s", err, a, got)
	}
}

func TestStartContentMakesBaseAndCheckinMakesCondition(t *testing.T) {
	m := newTestModule(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.startContent(ctx, fakeWrite)
	for _, day := range []int{-1, 0} {
		date := m.today().AddDate(0, 0, day).Format("2006-01-02")
		rec := doAs(t, m.HandlePostCheckin, "POST", `{"date":"`+date+`","mood":3,"energy":3,"sleep":1,"stress":5}`, "u", nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("check-in: %d %s", rec.Code, rec.Body)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		topics, _ := m.repo.ListTopics(ctx, "")
		if len(topics) == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("materi: %d, mau 6", len(topics))
		}
		time.Sleep(20 * time.Millisecond)
	}
	rec := doAs(t, m.HandleRecommendations, "GET", "", "u", nil)
	if !strings.Contains(rec.Body.String(), `"topic_id":"kondisi-sleep_low-stress_high"`) {
		t.Fatalf("rekomendasi: %s", rec.Body)
	}
}

// Penyedia AI mati saat boot: materi dasar tetap dibuat setelah pulih.
func TestBaseContentRetriedAfterProviderRecovers(t *testing.T) {
	m := newTestModule(t)
	old := contentRetryEvery
	contentRetryEvery = 50 * time.Millisecond
	t.Cleanup(func() { contentRetryEvery = old })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	m.startContent(ctx, func(c context.Context, category string, flags []string) (article, error) {
		if time.Since(start) < 100*time.Millisecond {
			return article{}, errors.New("penyedia mati")
		}
		return fakeWrite(c, category, flags)
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		topics, _ := m.repo.ListTopics(ctx, "")
		if len(topics) == len(categories) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("materi: %d, mau %d", len(topics), len(categories))
		}
	}
}
