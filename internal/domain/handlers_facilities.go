package domain

import (
	"net/http"
	"strconv"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/httpx"
)

func parseLatLon(r *http.Request) (lat, lon float64, ok bool) {
	lat, err1 := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	if err1 != nil || err2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

// HandleFacilitiesNearby menangani GET /facilities/nearby.
func (m *Module) HandleFacilitiesNearby(w http.ResponseWriter, r *http.Request) {
	lat, lon, ok := parseLatLon(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "lat dan lon wajib diisi dan berada dalam rentang valid")
		return
	}
	radiusKm := 10.0
	if v := r.URL.Query().Get("radius_km"); v != "" {
		if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && n <= 50 {
			radiusKm = n
		}
	}
	typeFilter := r.URL.Query().Get("type")

	items, partial := m.facilities.Nearby(r.Context(), lat, lon, radiusKm, typeFilter)
	out := make([]map[string]any, 0, len(items))
	for _, f := range items {
		out = append(out, map[string]any{
			"id": f.ID, "name": f.Name, "type": f.Type, "lat": f.Lat, "lon": f.Lon,
			"distance_km": f.DistanceKm, "has_emergency": f.HasEmergency,
			"opening_hours": f.OpeningHours, "open_now": f.OpenNow,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "partial": partial})
}

// HandleFacilitiesAccessScore menangani GET /facilities/access-score.
func (m *Module) HandleFacilitiesAccessScore(w http.ResponseWriter, r *http.Request) {
	lat, lon, ok := parseLatLon(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "lat dan lon wajib diisi dan berada dalam rentang valid")
		return
	}
	access, partial := m.facilities.AssessAccess(r.Context(), lat, lon)
	var nearestKm *float64
	if access.NearestFacility != nil {
		d := access.NearestFacility.DistanceKm
		nearestKm = &d
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"access_score": access.Score, "level": access.Level,
		"nearest_facility_km": nearestKm, "facilities_within_10km": access.FacilitiesWithin10km,
		"emergency_unit_within_25km": access.EmergencyUnitWithin, "partial": partial,
	})
}

const maxForecastDaysAhead = 15

func (m *Module) visitReadiness(w http.ResponseWriter, r *http.Request, extraTopicIDs, extraChecklist, personalNotes []string) {
	lat, lon, ok := parseLatLon(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "lat dan lon wajib diisi dan berada dalam rentang valid")
		return
	}
	today := m.today()
	date := today.Format("2006-01-02")
	if v := r.URL.Query().Get("date"); v != "" {
		date = v
	}
	parsed, err := time.ParseInLocation("2006-01-02", date, m.tz)
	if err != nil || parsed.Before(today) || parsed.After(today.AddDate(0, 0, maxForecastDaysAhead)) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "unprocessable", "Tanggal di luar jangkauan prakiraan",
			httpx.Detail{Field: "date", Issue: "harus hari ini sampai 15 hari ke depan"})
		return
	}
	activity := r.URL.Query().Get("activity")

	topics, err := m.repo.ListTopics(r.Context(), "")
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat panduan")
		return
	}
	vr := m.facilities.BuildVisitReadiness(r.Context(), lat, lon, date, activity, topics, extraTopicIDs, extraChecklist)
	httpx.WriteJSON(w, http.StatusOK, visitReadinessResponse(lat, lon, date, vr, personalNotes))
}

// HandleVisitReadiness menangani GET /visit-readiness.
func (m *Module) HandleVisitReadiness(w http.ResponseWriter, r *http.Request) {
	m.visitReadiness(w, r, nil, nil, nil)
}

// HandleMeVisitReadiness menambahkan catatan dan checklist personal berdasarkan
// progres belajar pengguna: materi keselamatan yang belum dibaca, skor kuisnya yang
// rendah, dan flag tren stres atau tidur yang sedang aktif. Bagian umum (cuaca,
// akses faskes) tetap sama seperti varian publik.
func (m *Module) HandleMeVisitReadiness(w http.ResponseWriter, r *http.Request) {
	sub := httpx.PrincipalFrom(r.Context()).UserSub

	var extraTopicIDs, extraChecklist []string
	personalNotes := []string{} // selalu disertakan (bisa kosong) agar membedakan dari varian publik
	read, err := m.repo.ListTopicProgress(r.Context(), sub)
	if err == nil {
		if _, done := read["keselamatan"]; !done {
			extraTopicIDs = append(extraTopicIDs, "keselamatan")
			extraChecklist = append(extraChecklist, "Baca materi keselamatan sebelum berangkat")
		}
	}
	if quizPct, err := m.repo.LatestQuizPercentByUser(r.Context(), sub); err == nil {
		if pct, ok := quizPct["keselamatan"]; ok && pct < 60 {
			personalNotes = append(personalNotes, "Skor kuis keselamatanmu masih rendah, ulangi materinya")
		}
	}
	today := m.today()
	if checkinRows, err := m.repo.ListCheckinsSince(r.Context(), sub, today.Format("2006-01-02"), 400); err == nil {
		flags := ComputeTrend(checkinRows, 3, today).Flags
		if HasFlag(flags, "stress_high") {
			personalNotes = append(personalNotes, "Stresmu sedang tinggi, beri waktu istirahat di jadwal kunjungan")
		}
		if HasFlag(flags, "sleep_low") {
			personalNotes = append(personalNotes, "Tidurmu kurang, hindari berangkat terlalu pagi")
		}
	}

	m.visitReadiness(w, r, extraTopicIDs, extraChecklist, personalNotes)
}

func visitReadinessResponse(lat, lon float64, date string, vr VisitReadiness, personalNotes []string) map[string]any {
	var weather map[string]any
	if vr.Weather != nil {
		weather = map[string]any{
			"date": date, "temp_max_c": vr.Weather.TempMaxC,
			"rain_probability_pct": vr.Weather.RainProbPct, "elevation_m": vr.Weather.ElevationM,
		}
	}
	var nearest map[string]any
	if vr.Access.NearestFacility != nil {
		f := vr.Access.NearestFacility
		nearest = map[string]any{
			"name": f.Name, "type": f.Type, "distance_km": f.DistanceKm,
			"eta_min": vr.NearestETAMin, "open_now": f.OpenNow,
		}
	}
	riskFactors := make([]map[string]any, 0, len(vr.RiskFactors))
	for _, rf := range vr.RiskFactors {
		riskFactors = append(riskFactors, map[string]any{"code": rf.Code, "level": nullableLevel(rf.Level)})
	}
	relatedTopics := make([]map[string]any, 0, len(vr.RelatedTopics))
	for _, t := range vr.RelatedTopics {
		relatedTopics = append(relatedTopics, map[string]any{"id": t.ID, "title": t.Title})
	}
	resp := map[string]any{
		"location": map[string]any{"lat": lat, "lon": lon},
		"weather":  weather,
		"medical_access": map[string]any{
			"nearest_facility":           nearest,
			"facilities_within_10km":     vr.Access.FacilitiesWithin10km,
			"emergency_unit_within_25km": vr.Access.EmergencyUnitWithin,
			"access_score":               vr.Access.Score,
			"level":                      vr.Access.Level,
		},
		"risk_factors":   riskFactors,
		"checklist":      nonNilStrings(vr.Checklist),
		"related_topics": relatedTopics,
		"meta": map[string]any{
			"partial":     len(vr.Unavailable) > 0,
			"unavailable": nonNilStrings(vr.Unavailable),
		},
	}
	if personalNotes != nil {
		resp["personal_notes"] = nonNilStrings(personalNotes)
	}
	return resp
}

func nullableLevel(l RiskLevel) any {
	if l == RiskNone {
		return nil
	}
	return string(l)
}
