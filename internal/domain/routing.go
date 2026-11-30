package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// RoutingClient mengambil estimasi waktu tempuh berkendara antara dua titik lewat
// OSRM. Dipakai hanya untuk beberapa faskes terdekat per permintaan (dibatasi oleh
// pemanggil), bukan untuk seluruh daftar, karena satu panggilan rute lebih mahal
// daripada satu perhitungan jarak garis lurus.
type RoutingClient struct {
	baseURL   string
	userAgent string
	http      *http.Client
}

// NewRoutingClient membuat klien rute OSRM.
func NewRoutingClient(baseURL, userAgent string) *RoutingClient {
	return &RoutingClient{baseURL: baseURL, userAgent: userAgent, http: &http.Client{Timeout: 3 * time.Second}}
}

type osrmResponse struct {
	Routes []struct {
		Duration float64 `json:"duration"` // detik
	} `json:"routes"`
}

// ETAMinutes mengembalikan estimasi waktu tempuh dalam menit dari (lat1, lon1) ke
// (lat2, lon2).
func (c *RoutingClient) ETAMinutes(ctx context.Context, lat1, lon1, lat2, lon2 float64) (int, error) {
	url := fmt.Sprintf("%s/route/v1/driving/%f,%f;%f,%f?overview=false", c.baseURL, lon1, lat1, lon2, lat2)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // G704: alamat dasar berasal dari konfigurasi
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req) //nolint:gosec // G704: alamat dasar berasal dari konfigurasi
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("osrm status %d", resp.StatusCode)
	}
	var body osrmResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, err
	}
	if len(body.Routes) == 0 {
		return 0, fmt.Errorf("osrm tidak mengembalikan rute")
	}
	return int(body.Routes[0].Duration/60 + 0.5), nil
}
