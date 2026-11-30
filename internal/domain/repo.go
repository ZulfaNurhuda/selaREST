package domain

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound menandai data yang tidak ditemukan.
var ErrNotFound = errors.New("tidak ditemukan")

// Repo adalah satu-satunya tempat SQL untuk tabel domain. Dipisah dari handler
// supaya aturan murni (trend.go, recommend.go) tetap bisa diuji tanpa basis data.
type Repo struct {
	writer *sql.DB
	reader *sql.DB
}

// NewRepo membuat repositori di atas koneksi tulis dan baca.
func NewRepo(writer, reader *sql.DB) *Repo { return &Repo{writer: writer, reader: reader} }

func withTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// --- check-in ---

// UpsertCheckin menyimpan atau memperbarui check-in harian.
func (r *Repo) UpsertCheckin(ctx context.Context, userSub, date string, mood, energy, sleep, stress int, note *string) (created bool, err error) {
	// "Baru atau diperbarui" ditentukan dari KEBERADAAN baris sebelum upsert
	// dijalankan, bukan dari membandingkan stempel waktu: timestamp hanya beresolusi
	// detik, sehingga dua panggilan dalam detik yang sama bisa punya created_at dan
	// updated_at yang identik meski baris itu sudah ada sebelumnya.
	var existed int
	err = r.reader.QueryRowContext(ctx,
		`SELECT 1 FROM checkins WHERE user_sub = ? AND checkin_date = ?`, userSub, date).Scan(&existed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	rowExisted := err == nil

	now := time.Now().UTC().Format(time.RFC3339)
	_, err = r.writer.ExecContext(ctx,
		`INSERT INTO checkins (id, user_sub, checkin_date, mood, energy, sleep, stress, note, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (user_sub, checkin_date) DO UPDATE SET
		   mood = excluded.mood, energy = excluded.energy, sleep = excluded.sleep,
		   stress = excluded.stress, note = excluded.note, updated_at = excluded.updated_at`,
		uuid.NewString(), userSub, date, mood, energy, sleep, stress, note, now, now)
	if err != nil {
		return false, err
	}
	return !rowExisted, nil
}

// GetCheckin mengambil check-in pada satu tanggal.
func (r *Repo) GetCheckin(ctx context.Context, userSub, date string) (id string, mood, energy, sleep, stress int, note *string, createdAt, updatedAt string, err error) {
	err = r.reader.QueryRowContext(ctx,
		`SELECT id, mood, energy, sleep, stress, note, created_at, updated_at FROM checkins WHERE user_sub = ? AND checkin_date = ?`,
		userSub, date).Scan(&id, &mood, &energy, &sleep, &stress, &note, &createdAt, &updatedAt)
	return
}

// ListCheckins mengambil check-in dalam rentang tanggal.
func (r *Repo) ListCheckins(ctx context.Context, userSub, from, to string) ([]CheckinRow, error) {
	rows, err := r.reader.QueryContext(ctx,
		`SELECT checkin_date, mood, energy, sleep, stress FROM checkins
		 WHERE user_sub = ? AND checkin_date BETWEEN ? AND ? ORDER BY checkin_date ASC`,
		userSub, from, to)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CheckinRow
	for rows.Next() {
		var c CheckinRow
		if err := rows.Scan(&c.Date, &c.Mood, &c.Energy, &c.Sleep, &c.Stress); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListCheckinsSince diambil menurun dari `until` dengan batas baris, cukup untuk
// menghitung streak tanpa memuat seluruh riwayat pengguna yang sudah lama memakai
// aplikasi.
func (r *Repo) ListCheckinsSince(ctx context.Context, userSub, until string, limit int) ([]CheckinRow, error) {
	rows, err := r.reader.QueryContext(ctx,
		`SELECT checkin_date, mood, energy, sleep, stress FROM checkins
		 WHERE user_sub = ? AND checkin_date <= ? ORDER BY checkin_date DESC LIMIT ?`,
		userSub, until, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CheckinRow
	for rows.Next() {
		var c CheckinRow
		if err := rows.Scan(&c.Date, &c.Mood, &c.Energy, &c.Sleep, &c.Stress); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- topik dan literasi ---

// TopicFull adalah topik kesehatan lengkap.
type TopicFull struct {
	Topic
	Category   string
	RiskCodes  []string
	EstReadMin int
	Version    int
}

// ListTopics mengambil daftar topik.
func (r *Repo) ListTopics(ctx context.Context, category string) ([]TopicFull, error) {
	query := `SELECT id, title, summary, category, risk_codes, est_read_min, version FROM health_topics WHERE published = 1`
	args := []any{}
	if category != "" {
		query += ` AND category = ?`
		args = append(args, category)
	}
	query += ` ORDER BY title ASC`
	rows, err := r.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []TopicFull
	for rows.Next() {
		var t TopicFull
		var riskJSON string
		if err := rows.Scan(&t.ID, &t.Title, &t.Summary, &t.Category, &riskJSON, &t.EstReadMin, &t.Version); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(riskJSON), &t.RiskCodes)
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTopic mengambil satu topik.
func (r *Repo) GetTopic(ctx context.Context, id string) (TopicFull, string, error) {
	var t TopicFull
	var riskJSON, bodyMD string
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, title, summary, body_md, category, risk_codes, est_read_min, version FROM health_topics WHERE id = ? AND published = 1`,
		id).Scan(&t.ID, &t.Title, &t.Summary, &bodyMD, &t.Category, &riskJSON, &t.EstReadMin, &t.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return TopicFull{}, "", ErrNotFound
	}
	if err != nil {
		return TopicFull{}, "", err
	}
	_ = json.Unmarshal([]byte(riskJSON), &t.RiskCodes)
	return t, bodyMD, nil
}

// MarkTopicProgress menandai topik sudah dipelajari.
func (r *Repo) MarkTopicProgress(ctx context.Context, userSub, topicID string) error {
	var exists int
	if err := r.reader.QueryRowContext(ctx, `SELECT 1 FROM health_topics WHERE id = ?`, topicID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	_, err := r.writer.ExecContext(ctx,
		`INSERT INTO topic_progress (user_sub, topic_id, completed_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		userSub, topicID, time.Now().UTC().Format(time.RFC3339))
	return err
}

// ListTopicProgress mengambil progres topik pengguna.
func (r *Repo) ListTopicProgress(ctx context.Context, userSub string) (map[string]string, error) {
	rows, err := r.reader.QueryContext(ctx, `SELECT topic_id, completed_at FROM topic_progress WHERE user_sub = ?`, userSub)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// QuizResult adalah hasil satu kuis.
type QuizResult struct {
	ID         string `json:"id"`
	TopicID    string `json:"topic_id"`
	Score      int    `json:"score"`
	Total      int    `json:"total"`
	AttemptRef string `json:"attempt_ref"`
	TakenAt    string `json:"taken_at"`
}

// SaveQuizResult menyimpan hasil kuis.
func (r *Repo) SaveQuizResult(ctx context.Context, userSub, topicID string, score, total int, attemptRef string) (QuizResult, bool, error) {
	var existing QuizResult
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, topic_id, score, total, attempt_ref, taken_at FROM quiz_results WHERE user_sub = ? AND attempt_ref = ?`,
		userSub, attemptRef).Scan(&existing.ID, &existing.TopicID, &existing.Score, &existing.Total, &existing.AttemptRef, &existing.TakenAt)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return QuizResult{}, false, err
	}
	var topicExists int
	if err := r.reader.QueryRowContext(ctx, `SELECT 1 FROM health_topics WHERE id = ?`, topicID).Scan(&topicExists); errors.Is(err, sql.ErrNoRows) {
		return QuizResult{}, false, ErrNotFound
	} else if err != nil {
		return QuizResult{}, false, err
	}
	id := uuid.NewString()
	takenAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := r.writer.ExecContext(ctx,
		`INSERT INTO quiz_results (id, user_sub, topic_id, score, total, attempt_ref, taken_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, userSub, topicID, score, total, attemptRef, takenAt); err != nil {
		return QuizResult{}, false, err
	}
	return QuizResult{ID: id, TopicID: topicID, Score: score, Total: total, AttemptRef: attemptRef, TakenAt: takenAt}, true, nil
}

// ListQuizResults mengambil riwayat hasil kuis.
func (r *Repo) ListQuizResults(ctx context.Context, userSub, topicID string) ([]QuizResult, error) {
	query := `SELECT id, topic_id, score, total, attempt_ref, taken_at FROM quiz_results WHERE user_sub = ?`
	args := []any{userSub}
	if topicID != "" {
		query += ` AND topic_id = ?`
		args = append(args, topicID)
	}
	query += ` ORDER BY taken_at DESC LIMIT 100`
	rows, err := r.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []QuizResult
	for rows.Next() {
		var q QuizResult
		if err := rows.Scan(&q.ID, &q.TopicID, &q.Score, &q.Total, &q.AttemptRef, &q.TakenAt); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// LatestQuizPercentByUser mengambil persentase hasil kuis TERBARU per topik untuk
// satu pengguna, dipakai sebagai masukan Recommend.
func (r *Repo) LatestQuizPercentByUser(ctx context.Context, userSub string) (LatestQuizPercent, error) {
	rows, err := r.reader.QueryContext(ctx,
		`SELECT topic_id, score, total FROM quiz_results qr
		 WHERE user_sub = ? AND taken_at = (
		   SELECT MAX(taken_at) FROM quiz_results WHERE user_sub = qr.user_sub AND topic_id = qr.topic_id
		 )`, userSub)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := LatestQuizPercent{}
	for rows.Next() {
		var topicID string
		var score, total int
		if err := rows.Scan(&topicID, &score, &total); err != nil {
			return nil, err
		}
		if total > 0 {
			out[topicID] = score * 100 / total
		}
	}
	return out, rows.Err()
}

// --- bookmark ---

// Bookmark adalah destinasi yang ditandai pengguna.
type Bookmark struct {
	ID        string `json:"id"`
	Source    string `json:"source"`
	Ref       string `json:"ref"`
	CreatedAt string `json:"created_at"`
}

// AddBookmark menambah penanda destinasi.
func (r *Repo) AddBookmark(ctx context.Context, userSub, source, ref string) (Bookmark, bool, error) {
	var existing Bookmark
	err := r.reader.QueryRowContext(ctx,
		`SELECT id, source, ref, created_at FROM bookmarks WHERE user_sub = ? AND source = ? AND ref = ?`,
		userSub, source, ref).Scan(&existing.ID, &existing.Source, &existing.Ref, &existing.CreatedAt)
	if err == nil {
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Bookmark{}, false, err
	}
	id := uuid.NewString()
	createdAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := r.writer.ExecContext(ctx,
		`INSERT INTO bookmarks (id, user_sub, source, ref, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, userSub, source, ref, createdAt); err != nil {
		return Bookmark{}, false, err
	}
	return Bookmark{ID: id, Source: source, Ref: ref, CreatedAt: createdAt}, true, nil
}

// ListBookmarks mengambil penanda milik pengguna.
func (r *Repo) ListBookmarks(ctx context.Context, userSub string) ([]Bookmark, error) {
	rows, err := r.reader.QueryContext(ctx,
		`SELECT id, source, ref, created_at FROM bookmarks WHERE user_sub = ? ORDER BY created_at DESC`, userSub)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.ID, &b.Source, &b.Ref, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// --- fasilitas kesehatan ---

// FacilityRow adalah baris fasilitas tersimpan.
type FacilityRow struct {
	ID           string
	Name         string
	Type         string
	Lat          float64
	Lon          float64
	HasEmergency bool
	OpeningHours *string
}

// CellFetchedAt mengembalikan kapan sebuah sel terakhir diambil dari Overpass, atau
// zero time bila belum pernah.
func (r *Repo) CellFetchedAt(ctx context.Context, cell string) (time.Time, error) {
	var s string
	err := r.reader.QueryRowContext(ctx, `SELECT fetched_at FROM facility_cells WHERE cell = ?`, cell).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, s)
}

// SaveCellFacilities menyimpan hasil pengambilan satu sel dalam satu transaksi:
// upsert setiap fasilitas lalu tandai selnya sudah diambil, supaya kegagalan di
// tengah jalan tidak meninggalkan sel yang ditandai "sudah diambil" padahal
// datanya belum lengkap.
func (r *Repo) SaveCellFacilities(ctx context.Context, cell string, facilities []FacilityRow) error {
	return withTx(ctx, r.writer, func(tx *sql.Tx) error {
		now := time.Now().UTC().Format(time.RFC3339)
		for _, f := range facilities {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO facilities (id, osm_id, name, type, lat, lon, has_emergency, opening_hours, fetched_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT (id) DO UPDATE SET
				   name = excluded.name, type = excluded.type, lat = excluded.lat, lon = excluded.lon,
				   has_emergency = excluded.has_emergency, opening_hours = excluded.opening_hours, fetched_at = excluded.fetched_at`,
				f.ID, f.ID, f.Name, f.Type, f.Lat, f.Lon, boolToInt(f.HasEmergency), f.OpeningHours, now); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO facility_cells (cell, fetched_at) VALUES (?, ?) ON CONFLICT (cell) DO UPDATE SET fetched_at = excluded.fetched_at`,
			cell, now)
		return err
	})
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// FacilitiesInBox mengambil kandidat faskes di dalam kotak batas (penyaringan jarak
// sebenarnya dilakukan pemanggil dengan haversine terhadap titik pusat).
func (r *Repo) FacilitiesInBox(ctx context.Context, s, w, n, e float64, typeFilter string) ([]FacilityRow, error) {
	query := `SELECT id, name, type, lat, lon, has_emergency, opening_hours FROM facilities WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`
	args := []any{s, n, w, e}
	if typeFilter != "" {
		query += ` AND type = ?`
		args = append(args, typeFilter)
	}
	rows, err := r.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []FacilityRow
	for rows.Next() {
		var f FacilityRow
		var hasEmergency int
		if err := rows.Scan(&f.ID, &f.Name, &f.Type, &f.Lat, &f.Lon, &hasEmergency, &f.OpeningHours); err != nil {
			return nil, err
		}
		f.HasEmergency = hasEmergency == 1
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListRiskRuleChecklistItems mengambil butir checklist untuk aturan risiko.
func (r *Repo) ListRiskRuleChecklistItems(ctx context.Context) ([]ChecklistItem, error) {
	rows, err := r.reader.QueryContext(ctx, `SELECT risk_code, level, text, CASE risk_code WHEN 'HEAT' THEN 'nutrisi' ELSE 'keselamatan' END FROM checklist_items`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ChecklistItem
	for rows.Next() {
		var c ChecklistItem
		if err := rows.Scan(&c.RiskCode, &c.Level, &c.Text, &c.TopicID); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteBookmark menghapus penanda.
func (r *Repo) DeleteBookmark(ctx context.Context, userSub, id string) error {
	res, err := r.writer.ExecContext(ctx, `DELETE FROM bookmarks WHERE id = ? AND user_sub = ?`, id, userSub)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
