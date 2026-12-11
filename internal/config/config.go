// Package config memuat konfigurasi dari environment variable saat start. Nilai wajib
// yang hilang membuat proses berhenti dengan pesan jelas, bukan gagal belakangan saat dipakai.
package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config menampung konfigurasi layanan.
type Config struct {
	AppEnv                    string
	ServiceID                 string
	PublicBaseURL             string
	HTTPAddr                  string
	DBPath                    string
	KeyEncryptionSecret       []byte // 32 byte
	PairwiseSecret            []byte // 32 byte
	ILCoreHMACKey             []byte // 32 byte, nil berarti kunci klien bertanda tangan mati
	TrustedIssuersJSON        string // {"iss":"jwks_url"}
	ExchangeAllow             string // aud=scope,scope;aud2=...
	AccessTokenTTL            time.Duration
	RefreshTokenTTL           time.Duration
	RatePublicPerMin          int
	RateKeyPerMin             int
	RateUserPerMin            int
	RateRegisterPerHour       int // pendaftaran per kunci klien per jam
	RateRegisterGlobalPerHour int // langit-langit pendaftaran per jam
	RateLoginPerMin           int // percobaan login per kunci klien per menit
	RateLoginAcctPerMin       int // percobaan login per akun dan kunci klien per menit
	RateLoginGlobalPerMin     int // langit-langit login semua klien per menit
	MaxInFlight               int // permintaan bersamaan sebelum 503
	TrustedProxyCIDRs         string
	LogLevel                  string
	AppTZ                     string
	OpenMeteoBaseURL          string
	OverpassURL               string
	OSRMBaseURL               string
	ExternalUserAgent         string
	WeatherCacheTTL           time.Duration
	FacilityCellTTL           time.Duration
	LLMBaseURL                string
	LLMAPIKey                 string
	LLMModel                  string
	LLMTimeout                time.Duration
	ContentPromptPath         string
	ContentPrompt             string // diisi RequireLLM

	// Nilai kosong (0) memakai bawaan klien masing-masing.
	WeatherTimeout  time.Duration
	OverpassTimeout time.Duration
	OSRMTimeout     time.Duration
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		fmt.Fprintf(os.Stderr, "config: environment variable wajib %s tidak diisi\n", key)
		os.Exit(1)
	}
	return v
}

func envDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envIntDefault(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s bukan angka: %v\n", key, err)
		os.Exit(1)
	}
	return n
}

func mustDurationDefault(key, def string) time.Duration {
	v := envDefault(key, def)
	d, err := time.ParseDuration(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %s bukan durasi valid: %v\n", key, err)
		os.Exit(1)
	}
	return d
}

func mustBase64Secret32(key string) []byte {
	raw := mustEnv(key)
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) != 32 {
		fmt.Fprintf(os.Stderr, "config: %s harus base64 32 byte: %v\n", key, err)
		os.Exit(1)
	}
	return b
}

// optBase64Secret32 seperti mustBase64Secret32, tetapi kosong berarti fitur dimatikan (nil).
func optBase64Secret32(key string) []byte {
	if os.Getenv(key) == "" {
		return nil
	}
	return mustBase64Secret32(key)
}

// Load membaca konfigurasi dari lingkungan. Berhenti dengan pesan jelas bila wajib-isi hilang.
func Load() Config {
	c := Config{
		AppEnv:                    envDefault("APP_ENV", "development"),
		ServiceID:                 envDefault("SERVICE_ID", "health-core"),
		PublicBaseURL:             mustEnv("PUBLIC_BASE_URL"),
		HTTPAddr:                  envDefault("HTTP_ADDR", ":8080"),
		DBPath:                    envDefault("DB_PATH", "./data/app.db"),
		KeyEncryptionSecret:       mustBase64Secret32("KEY_ENCRYPTION_SECRET"),
		PairwiseSecret:            mustBase64Secret32("PAIRWISE_SECRET"),
		ILCoreHMACKey:             optBase64Secret32("IL_CORE_HMAC_KEY"),
		TrustedIssuersJSON:        envDefault("TRUSTED_ISSUERS", "{}"),
		ExchangeAllow:             envDefault("EXCHANGE_ALLOW", ""),
		AccessTokenTTL:            mustDurationDefault("ACCESS_TOKEN_TTL", "15m"),
		RefreshTokenTTL:           mustDurationDefault("REFRESH_TOKEN_TTL", "720h"),
		RatePublicPerMin:          envIntDefault("RATE_PUBLIC_PER_MIN", 240),
		RateKeyPerMin:             envIntDefault("RATE_KEY_PER_MIN", 120),
		RateUserPerMin:            envIntDefault("RATE_USER_PER_MIN", 240),
		RateRegisterPerHour:       envIntDefault("RATE_REGISTER_PER_HOUR", 10),
		RateRegisterGlobalPerHour: envIntDefault("RATE_REGISTER_GLOBAL_PER_HOUR", 120),
		RateLoginPerMin:           envIntDefault("RATE_LOGIN_PER_MIN", 20),
		RateLoginAcctPerMin:       envIntDefault("RATE_LOGIN_ACCT_PER_MIN", 20),
		RateLoginGlobalPerMin:     envIntDefault("RATE_LOGIN_GLOBAL_PER_MIN", 300),
		MaxInFlight:               envIntDefault("MAX_IN_FLIGHT", 64),
		TrustedProxyCIDRs:         envDefault("TRUSTED_PROXY_CIDRS", "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"),
		LogLevel:                  envDefault("LOG_LEVEL", "info"),
		AppTZ:                     envDefault("APP_TZ", "Asia/Jakarta"),
		OpenMeteoBaseURL:          envDefault("OPEN_METEO_BASE_URL", "https://api.open-meteo.com/v1"),
		OverpassURL:               envDefault("OVERPASS_URL", "https://overpass-api.de/api/interpreter"),
		OSRMBaseURL:               envDefault("OSRM_BASE_URL", "https://router.project-osrm.org"),
		ExternalUserAgent:         envDefault("EXTERNAL_USER_AGENT", "selarest-core/dev (contact unset)"),
		WeatherCacheTTL:           mustDurationDefault("WEATHER_CACHE_TTL", "3h"),
		FacilityCellTTL:           mustDurationDefault("FACILITY_CELL_TTL", "720h"),
		LLMBaseURL:                os.Getenv("LLM_BASE_URL"),
		LLMAPIKey:                 os.Getenv("LLM_API_KEY"),
		LLMModel:                  os.Getenv("LLM_MODEL"),
		LLMTimeout:                mustDurationDefault("LLM_TIMEOUT", "60s"),
		ContentPromptPath:         envDefault("CONTENT_PROMPT_PATH", "/app/CONTENT_PROMPT.txt"),
		WeatherTimeout:            optDuration("OPEN_METEO_TIMEOUT"),
		OverpassTimeout:           optDuration("OVERPASS_TIMEOUT"),
		OSRMTimeout:               optDuration("OSRM_TIMEOUT"),
	}
	return c
}

// RequireLLM menghentikan server bila konfigurasi AI tidak lengkap. Dipanggil
// hanya oleh `serve`, supaya migrate dan healthcheck tidak memerlukan key.
func (c *Config) RequireLLM() {
	for _, key := range []string{"LLM_BASE_URL", "LLM_API_KEY", "LLM_MODEL"} {
		mustEnv(key)
	}
	prompt, err := os.ReadFile(c.ContentPromptPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: berkas CONTENT_PROMPT_PATH tidak terbaca: %v\n", err)
		os.Exit(1)
	}
	c.ContentPrompt = string(prompt)
}

// optDuration dan optInt mengembalikan 0 bila environment variable kosong. Nilai bawaan
// ditentukan di tempat pemakaiannya. Isian yang tidak valid menghentikan proses.
func optDuration(key string) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		fmt.Fprintf(os.Stderr, "config: %s bukan durasi positif\n", key)
		os.Exit(1)
	}
	return d
}
