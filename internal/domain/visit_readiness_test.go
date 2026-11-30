package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/zulfanurhuda/selarest-core/internal/store"
)

func TestVisitReadinessEndToEndWithFakeExternalSources(t *testing.T) {
	weather := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"elevation":1600,"daily":{"temperature_2m_max":[34],"precipitation_probability_max":[65]}}`))
	}))
	defer weather.Close()

	overpass := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"elements":[
			{"type":"node","id":1,"lat":-6.901,"lon":107.601,"tags":{"name":"Puskesmas Dekat","amenity":"clinic"}}
		]}`))
	}))
	defer overpass.Close()

	osrm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"routes":[{"duration":300}]}`))
	}))
	defer osrm.Close()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	m, err := NewModule(db.Writer, db.Reader, "Asia/Jakarta", ExternalConfig{
		WeatherBaseURL: weather.URL, OverpassURL: overpass.URL, OSRMBaseURL: osrm.URL,
		UserAgent: "test-agent", WeatherCacheTTL: time.Hour, FacilityCellTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Tanggal relatif supaya uji tidak kedaluwarsa (handler menolak tanggal lampau).
	besok := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/x?lat=-6.9&lon=107.6&activity=hiking&date="+besok, nil)
	rec := httptest.NewRecorder()
	m.HandleVisitReadiness(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("visit-readiness: status %d, body %s", rec.Code, rec.Body)
	}

	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	weatherResp, ok := resp["weather"].(map[string]any)
	if !ok || weatherResp["temp_max_c"] == nil {
		t.Fatalf("respons harus memuat cuaca: %+v", resp)
	}
	access, ok := resp["medical_access"].(map[string]any)
	if !ok || access["nearest_facility"] == nil {
		t.Fatalf("respons harus memuat faskes terdekat: %+v", resp)
	}
	// Radius 25 km bisa menyentuh beberapa sel, jadi cukup pastikan meta ada.
	if _, ok := resp["meta"].(map[string]any); !ok {
		t.Fatalf("respons harus memuat meta: %+v", resp)
	}

	riskFactors, _ := resp["risk_factors"].([]any)
	if len(riskFactors) != 3 {
		t.Fatalf("harus ada 3 faktor risiko: %+v", riskFactors)
	}
}
