package domain

// Materi literasi dibuat AI per kondisi dan dipakai bersama: satu materi dasar
// per kategori, ditambah satu per kombinasi penanda tren. Yang dikirim ke
// penyedia AI hanya kategori dan nama penanda, tanpa data pengguna.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var categories = []string{"tidur", "stres", "nutrisi", "aktivitas", "keselamatan"}

var categoryRiskCodes = map[string][]string{
	"keselamatan": {"RAIN", "HEAT", "ALTITUDE"},
	"nutrisi":     {"HEAT"},
}

var flagCategory = map[string]string{
	"sleep_low":   "tidur",
	"stress_high": "stres",
	"mood_low":    "aktivitas",
	"energy_low":  "nutrisi",
}

var flagLabel = map[string]string{
	"sleep_low":   "kurang tidur",
	"stress_high": "stres tinggi",
	"mood_low":    "suasana hati rendah",
	"energy_low":  "energi rendah",
}

const (
	conditionPrefix = "kondisi-"
	disclaimer      = "*Informasi ini bersifat umum dan bukan pengganti nasihat tenaga kesehatan.*"
)

// conditionID mengembalikan id materi untuk kombinasi penanda, urutannya sama
// dengan keluaran computeFlags. Kosong bila tidak ada penanda.
func conditionID(flags []string) string {
	if len(flags) == 0 {
		return ""
	}
	return conditionPrefix + strings.Join(flags, "-")
}

type article struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Body    string `json:"body"`
}

// problem mengembalikan aturan pertama yang dilanggar, atau nil bila materi layak.
func (a article) problem() error {
	title, summary := utf8.RuneCountInString(strings.TrimSpace(a.Title)), utf8.RuneCountInString(strings.TrimSpace(a.Summary))
	words, body := len(strings.Fields(a.Body)), strings.ToLower(a.Body)
	switch {
	case title < 3 || title > 80:
		return fmt.Errorf("judul %d karakter", title)
	case summary < 10 || summary > 160:
		return fmt.Errorf("ringkasan %d karakter", summary)
	case words < 80 || words > 400:
		return fmt.Errorf("isi %d kata", words)
	case strings.Contains(body, "http") || strings.Contains(body, "www."):
		return errors.New("isi memuat tautan")
	}
	return nil
}

// LLMConfig adalah sambungan ke penyedia AI penulis materi.
type LLMConfig struct {
	BaseURL, APIKey, Model string
	Timeout                time.Duration
	Prompt                 string // isi berkas CONTENT_PROMPT_PATH
}

// contentRetryEvery adalah jeda sebelum materi dasar yang gagal dicoba lagi.
var contentRetryEvery = 5 * time.Minute

type writeFunc func(ctx context.Context, category string, flags []string) (article, error)

func (c LLMConfig) writer() writeFunc {
	client := &http.Client{Timeout: c.Timeout}
	return func(ctx context.Context, category string, flags []string) (article, error) {
		labels := make([]string, 0, len(flags))
		for _, f := range flags {
			labels = append(labels, flagLabel[f])
		}
		condition := "umum"
		if len(labels) > 0 {
			condition = strings.Join(labels, ", ")
		}
		body, err := json.Marshal(map[string]any{
			"model": c.Model, "temperature": 0.4, "max_tokens": 2000,
			"thinking":        map[string]string{"type": "disabled"},
			"response_format": map[string]string{"type": "json_object"},
			"messages": []map[string]string{
				{"role": "system", "content": c.Prompt},
				{"role": "user", "content": fmt.Sprintf("Kategori: %s. Kondisi pembaca: %s.", category, condition)},
			},
		})
		if err != nil {
			return article{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return article{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
		resp, err := client.Do(req)
		if err != nil {
			return article{}, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return article{}, fmt.Errorf("penyedia AI menjawab %d", resp.StatusCode)
		}
		var env struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&env); err != nil || len(env.Choices) == 0 {
			return article{}, errors.New("jawaban penyedia AI tidak terbaca")
		}
		var a article
		if err := json.Unmarshal([]byte(env.Choices[0].Message.Content), &a); err != nil {
			return article{}, errors.New("isi jawaban bukan JSON")
		}
		return a, nil
	}
}

type contentJob struct {
	id, category string
	flags        []string
}

// StartContent menjalankan pembuat materi di latar belakang sampai ctx batal,
// lalu mengantre materi dasar yang belum ada. Satu permintaan AI pada satu waktu.
func (m *Module) StartContent(ctx context.Context, cfg LLMConfig) {
	m.startContent(ctx, cfg.writer())
}

func (m *Module) startContent(ctx context.Context, write writeFunc) {
	m.jobs = make(chan contentJob, 64)
	retry := time.NewTicker(contentRetryEvery)
	go func() {
		defer retry.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-m.jobs:
				m.makeContent(ctx, write, job)
			case <-retry.C:
				// Penyedia AI bisa sedang mati saat boot: materi dasar yang belum
				// ada diantre lagi, yang sudah ada dilewati.
				m.enqueueBase()
			}
		}
	}()
	m.enqueueBase()
}

func (m *Module) enqueueBase() {
	for _, c := range categories {
		m.enqueue(contentJob{id: c, category: c})
	}
}

// EnsureCondition mengantre materi untuk kombinasi penanda ini.
func (m *Module) EnsureCondition(flags []string) {
	if len(flags) == 0 {
		return
	}
	m.enqueue(contentJob{id: conditionID(flags), category: flagCategory[flags[0]], flags: slices.Clone(flags)})
}

// enqueue tidak pernah memblokir permintaan pengguna. Antrean penuh diabaikan,
// pemicu berikutnya akan mengantre lagi.
func (m *Module) enqueue(job contentJob) {
	if m.jobs == nil {
		return
	}
	select {
	case m.jobs <- job:
	default:
	}
}

func (m *Module) makeContent(ctx context.Context, write writeFunc, job contentJob) {
	exists, err := m.repo.TopicExists(ctx, job.id)
	if err != nil || exists {
		return
	}
	for try := 1; try <= 3; try++ {
		a, err := write(ctx, job.category, job.flags)
		if err == nil {
			err = a.problem()
		}
		if err == nil {
			err = m.repo.InsertTopic(ctx, job, a)
		}
		if err == nil {
			slog.Info("materi dibuat", "topic_id", job.id)
			return
		}
		slog.Warn("materi gagal dibuat", "topic_id", job.id, "try", try, "err", err)
	}
}

// TopicExists melaporkan apakah materi dengan id ini sudah tersimpan.
func (r *Repo) TopicExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := r.reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM health_topics WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// InsertTopic menyimpan materi buatan AI beserta disclaimer tetap.
func (r *Repo) InsertTopic(ctx context.Context, job contentJob, a article) error {
	risks := []string{}
	if len(job.flags) == 0 {
		risks = append(risks, categoryRiskCodes[job.category]...)
	}
	riskJSON, err := json.Marshal(risks)
	if err != nil {
		return err
	}
	_, err = r.writer.ExecContext(ctx,
		`INSERT INTO health_topics (id, title, summary, body_md, category, risk_codes, est_read_min)
		 VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO NOTHING`,
		job.id, strings.TrimSpace(a.Title), strings.TrimSpace(a.Summary), strings.TrimSpace(a.Body)+"\n\n"+disclaimer,
		job.category, string(riskJSON), (len(strings.Fields(a.Body))+199)/200)
	return err
}
