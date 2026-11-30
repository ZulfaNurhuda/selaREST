package domain

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/httpx"
)

// Module merakit repo, jam acuan (zona waktu), dan layanan fasilitas untuk seluruh
// endpoint domain.
type Module struct {
	repo       *Repo
	tz         *time.Location
	facilities *FacilitiesService
	jobs       chan contentJob // nil sampai StartContent dipanggil
}

// ExternalConfig menampung alamat dan opsi layanan eksternal.
type ExternalConfig struct {
	WeatherBaseURL  string
	OverpassURL     string
	OSRMBaseURL     string
	UserAgent       string
	WeatherCacheTTL time.Duration
	FacilityCellTTL time.Duration

	// Nol berarti bawaan klien masing-masing.
	WeatherTimeout  time.Duration
	OverpassTimeout time.Duration
	OSRMTimeout     time.Duration
}

// NewModule merakit modul beserta dependensinya.
func NewModule(writer, reader *sql.DB, tzName string, ext ExternalConfig) (*Module, error) {
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		loc = time.UTC
	}
	repo := NewRepo(writer, reader)
	weather := NewWeatherClient(ext.WeatherBaseURL, ext.UserAgent, ext.WeatherCacheTTL)
	overpass := NewOverpassClient(ext.OverpassURL, ext.UserAgent)
	routing := NewRoutingClient(ext.OSRMBaseURL, ext.UserAgent)
	weather.http.Timeout = cmp.Or(ext.WeatherTimeout, weather.http.Timeout)
	overpass.http.Timeout = cmp.Or(ext.OverpassTimeout, overpass.http.Timeout)
	routing.http.Timeout = cmp.Or(ext.OSRMTimeout, routing.http.Timeout)
	facilities := NewFacilitiesService(repo, weather, overpass, routing, ext.FacilityCellTTL)
	return &Module{repo: repo, tz: loc, facilities: facilities}, nil
}

// WarmFacilities memanaskan cache fasilitas di sekitar satu titik. Dipakai oleh
// subperintah CLI `core warm-facilities`, bukan oleh jalur HTTP.
func (m *Module) WarmFacilities(ctx context.Context, lat, lon, radiusKm float64) bool {
	return m.facilities.WarmCells(ctx, lat, lon, radiusKm)
}

// today mengembalikan tengah malam waktu lokal (m.tz) hari ini. time.Truncate
// TIDAK bisa dipakai untuk ini: ia membulatkan ke kelipatan durasi sejak waktu
// nol dalam UTC, bukan ke batas hari kalender zona waktu lokal, sehingga untuk
// zona non-UTC seperti Asia/Jakarta (UTC+7) hasilnya meleset dari tengah malam
// sungguhan dan bisa membuat "hari ini" salah dihitung sebagai hari lain.
func (m *Module) today() time.Time {
	now := time.Now().In(m.tz)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, m.tz)
}

// --- check-in ---

type checkinReq struct {
	Date   *string `json:"date"`
	Mood   int     `json:"mood"`
	Energy int     `json:"energy"`
	Sleep  int     `json:"sleep"`
	Stress int     `json:"stress"`
	Note   *string `json:"note"`
}

// HandlePostCheckin menangani POST /checkins.
func (m *Module) HandlePostCheckin(w http.ResponseWriter, r *http.Request) {
	var req checkinReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	date := m.today().Format("2006-01-02")
	if req.Date != nil {
		date = *req.Date
	}
	parsed, err := time.ParseInLocation("2006-01-02", date, m.tz)
	today := m.today()
	if err != nil || parsed.After(today) || parsed.Before(today.AddDate(0, 0, -7)) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "Tanggal tidak valid",
			httpx.Detail{Field: "date", Issue: "tidak boleh di masa depan dan paling jauh 7 hari ke belakang"})
		return
	}
	if d, ok := validateScales(req); !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Nilai skala tidak valid", d...)
		return
	}
	if req.Note != nil && len(*req.Note) > 280 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Catatan maksimal 280 karakter",
			httpx.Detail{Field: "note", Issue: "maksimal 280 karakter"})
		return
	}

	sub := httpx.PrincipalFrom(r.Context()).UserSub
	created, err := m.repo.UpsertCheckin(r.Context(), sub, date, req.Mood, req.Energy, req.Sleep, req.Stress, req.Note)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menyimpan check-in")
		return
	}
	id, mood, energy, sleep, stress, note, createdAt, updatedAt, err := m.repo.GetCheckin(r.Context(), sub, date)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat check-in")
		return
	}
	today = m.today()
	if rows, err := m.repo.ListCheckinsSince(r.Context(), sub, today.Format("2006-01-02"), 400); err == nil {
		m.EnsureCondition(ComputeTrend(rows, flagWindowDays, today).Flags)
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{
		"id": id, "date": date, "mood": mood, "energy": energy, "sleep": sleep, "stress": stress,
		"note": note, "created_at": createdAt, "updated_at": updatedAt,
	})
}

func validateScales(req checkinReq) ([]httpx.Detail, bool) {
	var d []httpx.Detail
	check := func(field string, v int) {
		if v < 1 || v > 5 {
			d = append(d, httpx.Detail{Field: field, Issue: "harus 1 sampai 5"})
		}
	}
	check("mood", req.Mood)
	check("energy", req.Energy)
	check("sleep", req.Sleep)
	check("stress", req.Stress)
	return d, len(d) == 0
}

// HandleListCheckins menangani GET /checkins.
func (m *Module) HandleListCheckins(w http.ResponseWriter, r *http.Request) {
	today := m.today()
	from := today.AddDate(0, 0, -29).Format("2006-01-02")
	to := today.Format("2006-01-02")
	if v := r.URL.Query().Get("from"); v != "" {
		from = v
	}
	if v := r.URL.Query().Get("to"); v != "" {
		to = v
	}
	fromT, err1 := time.Parse("2006-01-02", from)
	toT, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil || toT.Sub(fromT) > 93*24*time.Hour {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "Rentang tanggal tidak valid (maksimal 93 hari)")
		return
	}
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	rows, err := m.repo.ListCheckins(r.Context(), sub, from, to)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat check-in")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": nonNilRows(rows)})
}

func nonNilRows(rows []CheckinRow) []CheckinRow {
	if rows == nil {
		return []CheckinRow{}
	}
	return rows
}

// HandleTrend menangani GET /wellbeing/trend.
func (m *Module) HandleTrend(w http.ResponseWriter, r *http.Request) {
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 3 && n <= 31 {
			days = n
		}
	}
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	today := m.today()
	rows, err := m.repo.ListCheckinsSince(r.Context(), sub, today.Format("2006-01-02"), 400)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat tren")
		return
	}
	tr := ComputeTrend(rows, days, today)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"days": nonNilRows(tr.Days),
		"averages": map[string]any{
			"mood": tr.Mood, "energy": tr.Energy, "sleep": tr.Sleep, "stress": tr.Stress,
		},
		"streak": tr.Streak,
		"flags":  nonNilStrings(tr.Flags),
	})
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// --- topik dan literasi ---

// HandleListTopics menangani GET /health-topics.
func (m *Module) HandleListTopics(w http.ResponseWriter, r *http.Request) {
	topics, err := m.repo.ListTopics(r.Context(), r.URL.Query().Get("category"))
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat topik")
		return
	}
	items := make([]map[string]any, 0, len(topics))
	for _, t := range topics {
		items = append(items, map[string]any{
			"id": t.ID, "title": t.Title, "summary": t.Summary,
			"category": t.Category, "est_read_min": t.EstReadMin, "version": t.Version,
		})
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// HandleGetTopic menangani GET /health-topics/{id}.
func (m *Module) HandleGetTopic(w http.ResponseWriter, r *http.Request) {
	t, bodyMD, err := m.repo.GetTopic(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "Topik tidak ditemukan")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat topik")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"id": t.ID, "title": t.Title, "summary": t.Summary, "body_md": bodyMD,
		"category": t.Category, "risk_codes": t.RiskCodes, "est_read_min": t.EstReadMin, "version": t.Version,
	})
}

// HandleRecommendations menangani GET /literacy/recommendations.
func (m *Module) HandleRecommendations(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	today := m.today()
	checkinRows, err := m.repo.ListCheckinsSince(r.Context(), sub, today.Format("2006-01-02"), 400)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat rekomendasi")
		return
	}
	flags := ComputeTrend(checkinRows, 3, today).Flags
	topicsFull, err := m.repo.ListTopics(r.Context(), "")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat rekomendasi")
		return
	}
	read, err := m.repo.ListTopicProgress(r.Context(), sub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat rekomendasi")
		return
	}
	readSet := map[string]bool{}
	for id := range read {
		readSet[id] = true
	}
	quizPct, err := m.repo.LatestQuizPercentByUser(r.Context(), sub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat rekomendasi")
		return
	}
	topics := make([]Topic, 0, len(topicsFull))
	for _, t := range topicsFull {
		topics = append(topics, t.Topic)
	}
	recs := Recommend(topics, flags, readSet, quizPct)
	items := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		items = append(items, map[string]any{
			"topic_id": rec.TopicID, "title": rec.Title, "summary": rec.Summary, "score": rec.Score, "reason": rec.Reason,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

type progressReq struct {
	TopicID string `json:"topic_id"`
}

// HandlePostProgress menangani POST /literacy/progress.
func (m *Module) HandlePostProgress(w http.ResponseWriter, r *http.Request) {
	var req progressReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	if err := m.repo.MarkTopicProgress(r.Context(), sub, req.TopicID); errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "Topik tidak ditemukan")
		return
	} else if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menyimpan progres")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleListProgress menangani GET /literacy/progress.
func (m *Module) HandleListProgress(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	progress, err := m.repo.ListTopicProgress(r.Context(), sub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat progres")
		return
	}
	items := make([]map[string]any, 0, len(progress))
	for id, at := range progress {
		items = append(items, map[string]any{"topic_id": id, "completed_at": at})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

type quizResultReq struct {
	TopicID    string `json:"topic_id"`
	Score      int    `json:"score"`
	Total      int    `json:"total"`
	AttemptRef string `json:"attempt_ref"`
}

// HandlePostQuizResult menangani POST /literacy/results.
func (m *Module) HandlePostQuizResult(w http.ResponseWriter, r *http.Request) {
	var req quizResultReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	if req.Total < 1 || req.Score < 0 || req.Score > req.Total {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "score dan total tidak konsisten")
		return
	}
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	res, created, err := m.repo.SaveQuizResult(r.Context(), sub, req.TopicID, req.Score, req.Total, req.AttemptRef)
	if errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "Topik tidak ditemukan")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menyimpan hasil kuis")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{
		"id": res.ID, "topic_id": res.TopicID, "score": res.Score, "total": res.Total,
		"attempt_ref": res.AttemptRef, "taken_at": res.TakenAt,
	})
}

// HandleListQuizResults menangani GET /literacy/results.
func (m *Module) HandleListQuizResults(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	results, err := m.repo.ListQuizResults(r.Context(), sub, r.URL.Query().Get("topic_id"))
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat riwayat kuis")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": nonNilResults(results)})
}

func nonNilResults(r []QuizResult) []QuizResult {
	if r == nil {
		return []QuizResult{}
	}
	return r
}

// --- bookmark ---

type bookmarkReq struct {
	Source string `json:"source"`
	Ref    string `json:"ref"`
}

// HandlePostBookmark menangani POST /bookmarks.
func (m *Module) HandlePostBookmark(w http.ResponseWriter, r *http.Request) {
	var req bookmarkReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	if req.Source != "tourism" {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "source tidak dikenal",
			httpx.Detail{Field: "source", Issue: "hanya mendukung tourism"})
		return
	}
	if len(req.Ref) < 1 || len(req.Ref) > 100 {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "ref tidak valid")
		return
	}
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	b, created, err := m.repo.AddBookmark(r.Context(), sub, req.Source, req.Ref)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menyimpan bintang")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, map[string]any{"id": b.ID, "source": b.Source, "ref": b.Ref, "created_at": b.CreatedAt})
}

// HandleListBookmarks menangani GET /bookmarks.
func (m *Module) HandleListBookmarks(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	items, err := m.repo.ListBookmarks(r.Context(), sub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat bintang")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": nonNilBookmarks(items)})
}

func nonNilBookmarks(b []Bookmark) []Bookmark {
	if b == nil {
		return []Bookmark{}
	}
	return b
}

// HandleDeleteBookmark menangani DELETE /bookmarks/{id}.
func (m *Module) HandleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub
	id := r.PathValue("id")
	if err := m.repo.DeleteBookmark(r.Context(), sub, id); errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "Bintang tidak ditemukan")
		return
	} else if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menghapus bintang")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
