// Program core adalah service inti selaREST: modul auth dan modul domain dalam satu
// proses. main.go sengaja menjadi satu-satunya tempat yang merakit kedua modul,
// supaya aturan "domain tidak mengimpor auth" bisa ditegakkan lewat impor paket
// sekaligus tetap berbagi satu basis data dan satu transaksi untuk hapus akun.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/zulfanurhuda/selarest-core/api/openapi"
	"github.com/zulfanurhuda/selarest-core/internal/auth"
	"github.com/zulfanurhuda/selarest-core/internal/config"
	"github.com/zulfanurhuda/selarest-core/internal/domain"
	"github.com/zulfanurhuda/selarest-core/internal/httpx"
	"github.com/zulfanurhuda/selarest-core/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "pakai: core <serve|healthcheck|migrate>")
		os.Exit(1)
	}
	switch os.Args[1] {
	case "serve":
		runServe()
	case "healthcheck":
		runHealthcheck()
	case "migrate":
		runMigrate()
	case "warm-facilities":
		runWarmFacilities()
	default:
		fmt.Fprintf(os.Stderr, "subperintah tidak dikenal: %s\n", os.Args[1])
		os.Exit(1)
	}
}

func setupLogger(cfg config.Config) {
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	var h slog.Handler
	if cfg.AppEnv == "production" {
		h = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	} else {
		h = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	}
	slog.SetDefault(slog.New(h).With("service", cfg.ServiceID))
}

func runMigrate() {
	cfg := config.Load()
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "buka basis data:", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "migrasi:", err)
		db.Close()
		os.Exit(1) //nolint:gocritic // basis data sudah ditutup di atas
	}
	fmt.Println("migrasi selesai")
}

// runWarmFacilities mengambil data fasilitas di sekitar satu titik lebih dulu,
// dipakai sebelum demo atau di lokasi yang diperkirakan ramai diakses, supaya
// pengguna pertama di sana tidak menunggu panggilan Overpass yang lambat.
func runWarmFacilities() {
	fs := flag.NewFlagSet("warm-facilities", flag.ExitOnError)
	lat := fs.Float64("lat", 0, "lintang titik pusat")
	lon := fs.Float64("lon", 0, "bujur titik pusat")
	radius := fs.Float64("radius-km", 20, "radius pemanasan cache dalam kilometer")
	_ = fs.Parse(os.Args[2:])

	cfg := config.Load()
	db, err := store.Open(cfg.DBPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "buka basis data:", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "migrasi:", err)
		db.Close()
		os.Exit(1) //nolint:gocritic // basis data sudah ditutup di atas
	}
	domainMod, err := domain.NewModule(db.Writer, db.Reader, cfg.AppTZ, domain.ExternalConfig{
		WeatherBaseURL: cfg.OpenMeteoBaseURL, OverpassURL: cfg.OverpassURL, OSRMBaseURL: cfg.OSRMBaseURL,
		UserAgent: cfg.ExternalUserAgent, WeatherCacheTTL: cfg.WeatherCacheTTL, FacilityCellTTL: cfg.FacilityCellTTL,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "inisialisasi modul domain:", err)
		os.Exit(1)
	}
	partial := domainMod.WarmFacilities(context.Background(), *lat, *lon, *radius)
	if partial {
		fmt.Println("selesai, sebagian sel belum tertangani (coba jalankan ulang)")
		return
	}
	fmt.Println("selesai, semua sel dalam radius berhasil dipanaskan")
}

func runHealthcheck() {
	cfg := config.Load()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://localhost"+cfg.HTTPAddr+"/api/v1/health", nil)
	if err != nil {
		os.Exit(1)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		os.Exit(1)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	os.Exit(0)
}

func runServe() {
	cfg := config.Load()
	setupLogger(cfg)
	cfg.RequireLLM()

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		slog.Error("buka basis data", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		slog.Error("migrasi", "err", err)
		db.Close()
		os.Exit(1) //nolint:gocritic // basis data sudah ditutup di atas
	}

	domainMod, err := domain.NewModule(db.Writer, db.Reader, cfg.AppTZ, domain.ExternalConfig{
		WeatherBaseURL:  cfg.OpenMeteoBaseURL,
		OverpassURL:     cfg.OverpassURL,
		OSRMBaseURL:     cfg.OSRMBaseURL,
		UserAgent:       cfg.ExternalUserAgent,
		WeatherCacheTTL: cfg.WeatherCacheTTL,
		FacilityCellTTL: cfg.FacilityCellTTL,
		WeatherTimeout:  cfg.WeatherTimeout,
		OverpassTimeout: cfg.OverpassTimeout,
		OSRMTimeout:     cfg.OSRMTimeout,
	})
	if err != nil {
		slog.Error("inisialisasi modul domain", "err", err)
		os.Exit(1)
	}

	trustedCIDRs := httpx.ParseCIDRs(cfg.TrustedProxyCIDRs)
	authMod, err := auth.NewModule(db.Writer, db.Reader, cfg.KeyEncryptionSecret, cfg.PairwiseSecret, domain.Deleter{}, auth.Options{
		Issuer:                cfg.PublicBaseURL,
		ServiceID:             cfg.ServiceID,
		AccessTTL:             cfg.AccessTokenTTL,
		RefreshTTL:            cfg.RefreshTokenTTL,
		ExchangeAllow:         cfg.ExchangeAllow,
		TrustedIssuers:        cfg.TrustedIssuersJSON,
		LoginPerMin:           cfg.RateLoginPerMin,
		LoginAcctPerMin:       cfg.RateLoginAcctPerMin,
		LoginGlobalPerMin:     cfg.RateLoginGlobalPerMin,
		RegisterPerHour:       cfg.RateRegisterPerHour,
		RegisterGlobalPerHour: cfg.RateRegisterGlobalPerHour,
		TrustedProxyCIDRs:     trustedCIDRs,
		ClientKeySecret:       cfg.ILCoreHMACKey,
	})
	if err != nil {
		slog.Error("inisialisasi modul auth", "err", err)
		os.Exit(1)
	}

	contentCtx, stopContent := context.WithCancel(context.Background())
	defer stopContent()
	domainMod.StartContent(contentCtx, domain.LLMConfig{
		BaseURL: cfg.LLMBaseURL, APIKey: cfg.LLMAPIKey, Model: cfg.LLMModel, Timeout: cfg.LLMTimeout, Prompt: cfg.ContentPrompt,
	})

	mux := http.NewServeMux()
	openapi.Mount(mux)
	registerAuthRoutes(mux, authMod)
	registerDomainRoutes(mux, domainMod)
	registerHealthRoute(mux, db)

	limiterIP := httpx.NewLimiter(cfg.RatePublicPerMin)
	limiterKey := httpx.NewLimiter(cfg.RateKeyPerMin)
	limiterUser := httpx.NewLimiter(cfg.RateUserPerMin)
	defer limiterIP.Close()
	defer limiterKey.Close()
	defer limiterUser.Close()

	// Urutan: batas bersamaan paling luar supaya beban berlebih ditolak sebelum kerja apa pun,
	// lalu batas badan 1 MiB (semua badan permintaan di sini JSON kecil).
	handler := httpx.Recover(
		httpx.RequestID(
			httpx.AccessLog(
				httpx.LimitInFlight(cfg.MaxInFlight, "/api/v1/health")(
					http.MaxBytesHandler(
						httpx.Compress(
							httpx.Identify(authMod)(
								httpx.RateLimit(limiterIP, limiterKey, limiterUser, trustedCIDRs, cfg.ILCoreHMACKey)(httpx.CaptureRoute(mux)),
							),
						), 1<<20),
				),
			),
		),
	)

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	go func() {
		slog.Info("mendengarkan", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("server berhenti", "err", err)
			os.Exit(1)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func registerAuthRoutes(mux *http.ServeMux, m *auth.Module) {
	mux.HandleFunc("POST /api/v1/clients", m.HandleRegisterClient)
	mux.HandleFunc("POST /api/v1/auth/register", m.HandleRegister)
	mux.HandleFunc("POST /api/v1/auth/login", m.HandleLogin)
	mux.HandleFunc("POST /api/v1/auth/refresh", m.HandleRefresh)
	mux.HandleFunc("POST /api/v1/auth/logout", httpx.RequireUser(m.HandleLogout))
	mux.HandleFunc("POST /api/v1/auth/token/exchange", httpx.RequireUser(m.HandleExchange))
	mux.HandleFunc("GET /api/v1/me", httpx.RequireUser(m.HandleMe))
	mux.HandleFunc("DELETE /api/v1/me", httpx.RequireUser(m.HandleDeleteMe))
	mux.HandleFunc("GET /.well-known/jwks.json", m.HandleJWKS)
}

func registerDomainRoutes(mux *http.ServeMux, m *domain.Module) {
	mux.HandleFunc("POST /api/v1/checkins", httpx.RequireUser(m.HandlePostCheckin))
	mux.HandleFunc("GET /api/v1/checkins", httpx.RequireUser(m.HandleListCheckins))
	mux.HandleFunc("GET /api/v1/wellbeing/trend", httpx.RequireUser(m.HandleTrend))
	mux.HandleFunc("GET /api/v1/health-topics", m.HandleListTopics)
	mux.HandleFunc("GET /api/v1/health-topics/{id}", m.HandleGetTopic)
	mux.HandleFunc("GET /api/v1/literacy/recommendations", httpx.RequireUser(m.HandleRecommendations))
	mux.HandleFunc("POST /api/v1/literacy/progress", httpx.RequireUser(m.HandlePostProgress))
	mux.HandleFunc("GET /api/v1/literacy/progress", httpx.RequireUser(m.HandleListProgress))
	mux.HandleFunc("POST /api/v1/literacy/results", httpx.RequireUser(m.HandlePostQuizResult))
	mux.HandleFunc("GET /api/v1/literacy/results", httpx.RequireUser(m.HandleListQuizResults))
	mux.HandleFunc("GET /api/v1/bookmarks", httpx.RequireUser(m.HandleListBookmarks))
	mux.HandleFunc("POST /api/v1/bookmarks", httpx.RequireUser(m.HandlePostBookmark))
	mux.HandleFunc("DELETE /api/v1/bookmarks/{id}", httpx.RequireUser(m.HandleDeleteBookmark))
	mux.HandleFunc("GET /api/v1/facilities/nearby", m.HandleFacilitiesNearby)
	mux.HandleFunc("GET /api/v1/facilities/access-score", m.HandleFacilitiesAccessScore)
	mux.HandleFunc("GET /api/v1/visit-readiness", m.HandleVisitReadiness)
	mux.HandleFunc("GET /api/v1/me/visit-readiness", httpx.RequireUser(m.HandleMeVisitReadiness))
}

func registerHealthRoute(mux *http.ServeMux, db *store.DB) {
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		if err := db.Writer.PingContext(r.Context()); err != nil {
			httpx.WriteError(w, http.StatusServiceUnavailable, "upstream_unavailable", "Basis data tidak tersedia")
			return
		}
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": os.Getenv("SERVICE_ID"),
			"time":    time.Now().UTC().Format(time.RFC3339),
		})
	})
}
