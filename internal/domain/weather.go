package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// WeatherClient mengambil prakiraan harian dan ketinggian. Hasil di-cache di memori
// per (lat, lon dibulatkan 2 desimal, tanggal) karena titik yang sama sering
// diminta ulang dalam jendela waktu singkat (pengguna membuka ulang layar yang sama).
type WeatherClient struct {
	baseURL   string
	userAgent string
	http      *http.Client
	ttl       time.Duration

	mu    sync.Mutex
	cache map[string]weatherCacheEntry
}

type weatherCacheEntry struct {
	value   Weather
	expires time.Time
}

// NewWeatherClient membuat klien cuaca.
func NewWeatherClient(baseURL, userAgent string, ttl time.Duration) *WeatherClient {
	return &WeatherClient{
		baseURL:   baseURL,
		userAgent: userAgent,
		http:      &http.Client{Timeout: 4 * time.Second},
		ttl:       ttl,
		cache:     map[string]weatherCacheEntry{},
	}
}

type openMeteoResponse struct {
	Elevation float64 `json:"elevation"`
	Daily     struct {
		TemperatureMax       []float64 `json:"temperature_2m_max"`
		PrecipitationProbMax []float64 `json:"precipitation_probability_max"`
	} `json:"daily"`
}

// Forecast mengembalikan suhu maksimum, peluang hujan, dan ketinggian untuk satu
// titik pada satu tanggal. Mengembalikan error bila tanggal di luar jangkauan
// prakiraan yang disediakan sumbernya atau permintaan gagal; pemanggil yang
// memutuskan apakah itu berarti 422 (tanggal tidak valid) atau bagian tidak
// tersedia (sumber eksternal gagal).
func (c *WeatherClient) Forecast(ctx context.Context, lat, lon float64, date string) (Weather, error) {
	key := fmt.Sprintf("%.2f|%.2f|%s", lat, lon, date)
	if v, ok := c.fromCache(key); ok {
		return v, nil
	}

	url := fmt.Sprintf(
		"%s/forecast?latitude=%f&longitude=%f&daily=temperature_2m_max,precipitation_probability_max&timezone=Asia%%2FJakarta&start_date=%s&end_date=%s",
		c.baseURL, lat, lon, date, date)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil) //nolint:gosec // G704: alamat dasar berasal dari konfigurasi
	if err != nil {
		return Weather{}, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req) //nolint:gosec // G704: alamat dasar berasal dari konfigurasi
	if err != nil {
		return Weather{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Weather{}, fmt.Errorf("open-meteo status %d", resp.StatusCode)
	}
	var body openMeteoResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Weather{}, err
	}
	if len(body.Daily.TemperatureMax) == 0 || len(body.Daily.PrecipitationProbMax) == 0 {
		return Weather{}, fmt.Errorf("open-meteo tidak mengembalikan data harian untuk tanggal ini")
	}
	elevation := body.Elevation
	w := Weather{
		TempMaxC:    &body.Daily.TemperatureMax[0],
		RainProbPct: &body.Daily.PrecipitationProbMax[0],
		ElevationM:  &elevation,
	}
	c.toCache(key, w)
	return w, nil
}

func (c *WeatherClient) fromCache(key string) (Weather, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.cache[key]
	if !ok || time.Now().After(e.expires) {
		return Weather{}, false
	}
	return e.value, true
}

func (c *WeatherClient) toCache(key string, w Weather) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache[key] = weatherCacheEntry{value: w, expires: time.Now().Add(c.ttl)}
}
