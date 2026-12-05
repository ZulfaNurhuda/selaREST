package httpx

import (
	"compress/gzip"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxPrincipal
)

// RequestIDFrom mengambil ID permintaan dari context.
func RequestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxRequestID).(string); ok {
		return v
	}
	return ""
}

// WithPrincipal menaruh Principal di context secara manual. Dipakai oleh handler
// internal yang perlu memanggil handler lain tanpa lewat middleware Identify, dan
// oleh uji handler yang menyimulasikan pengguna sudah terotentikasi.
func WithPrincipal(ctx context.Context, p authapi.Principal) context.Context {
	return context.WithValue(ctx, ctxPrincipal, p)
}

// PrincipalFrom mengambil identitas pemanggil dari context.
func PrincipalFrom(ctx context.Context) authapi.Principal {
	if v, ok := ctx.Value(ctxPrincipal).(authapi.Principal); ok {
		return v
	}
	return authapi.Principal{Kind: authapi.Anon}
}

// Recover menangkap panic di satu permintaan dan mengembalikan 500, sehingga satu
// handler yang panic tidak mematikan seluruh proses untuk permintaan lain yang
// sedang berjalan bersamaan.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("panic", "err", rec, "request_id", RequestIDFrom(r.Context()), "path", r.URL.Path)
				WriteError(w, http.StatusInternalServerError, "internal", "Terjadi kesalahan pada server")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// RequestID menerima X-Request-ID valid (UUID) dari pemanggil atau membuat yang baru,
// lalu menaruhnya di respons. Satu ID yang konsisten dari aplikasi sampai service
// memudahkan menyambungkan log saat melacak satu permintaan yang gagal.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if _, err := uuid.Parse(id); err != nil {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := context.WithValue(r.Context(), ctxRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// AccessLog mencatat method, pola rute (bukan nilai parameter, untuk menghindari
// kardinalitas log yang meledak), status, dan durasi tiap permintaan.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r)
		p := PrincipalFrom(r.Context())
		attrs := []any{
			"request_id", RequestIDFrom(r.Context()),
			"method", r.Method,
			"path", r.Pattern,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
		}
		if p.ClientID != "" {
			attrs = append(attrs, "client_id", p.ClientID)
		}
		slog.Info("request", attrs...)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	gw *gzip.Writer
}

func (g *gzipWriter) Write(b []byte) (int, error) { return g.gw.Write(b) }

// WriteHeader buang Content-Length yang mungkin sudah disiapkan handler di
// belakangnya untuk badan ASLI: begitu badan itu di-gzip ukurannya berubah,
// dan Content-Length basi membuat klien menolak responsnya karena tidak
// cocok dengan jumlah byte yang sebenarnya diterima.
func (g *gzipWriter) WriteHeader(status int) {
	g.Header().Del("Content-Length")
	g.ResponseWriter.WriteHeader(status)
}

// Compress mengompresi respons dengan gzip bila klien mendukung. Badan kecil (<1 KiB)
// tetap polos karena overhead gzip tidak sepadan.
func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gw := gzip.NewWriter(w)
		defer func() { _ = gw.Close() }()
		next.ServeHTTP(&gzipWriter{ResponseWriter: w, gw: gw}, r)
	})
}

// Identify membaca X-API-Key dan Authorization secara oportunistik dan menyimpan
// Principal di context, terpisah dari penegakan izin per endpoint. Pemisahan ini
// membuat kebijakan "publik atau key" tetap bisa mengenali key saat ada, tanpa
// mewajibkannya untuk endpoint yang memang terbuka. Kredensial yang ada tapi tidak
// valid tetap dijawab 401 seketika, bukan diteruskan sebagai anonim.
func Identify(auth authapi.Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-API-Key") == "" && r.Header.Get("Authorization") == "" {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipal, authapi.Principal{Kind: authapi.Anon})))
				return
			}
			p, err := auth.Identify(r)
			if err != nil {
				WriteError(w, http.StatusUnauthorized, "unauthorized", "Kredensial tidak valid")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipal, p)))
		})
	}
}

// RequireUser menolak permintaan yang tidak membawa Bearer token pengguna yang
// valid dengan 401, sebelum handler dipanggil. Tanpa ini, handler yang membaca
// PrincipalFrom(ctx).UserSub akan menerima string kosong untuk pemanggil anonim
// dan diam-diam memproses permintaan atas nama "pengguna kosong" bukannya menolak.
func RequireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := PrincipalFrom(r.Context())
		if p.Kind != authapi.User && p.Kind != authapi.UserClient {
			WriteError(w, http.StatusUnauthorized, "unauthorized", "Memerlukan token pengguna")
			return
		}
		next(w, r)
	}
}

// ClientIP mengambil alamat klien. Header pemalsu-alamat (CF-Connecting-IP,
// X-Forwarded-For) hanya dipercaya bila paket ini benar-benar datang dari jaringan
// proksi tepercaya (trustedCIDRs); jika tidak, siapa pun bisa menulis header itu
// sendiri untuk melewati pembatasan laju per IP.
func ClientIP(r *http.Request, trustedCIDRs []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	trusted := false
	for _, c := range trustedCIDRs {
		if c.Contains(addr) {
			trusted = true
			break
		}
	}
	if trusted {
		if fwd := r.Header.Get("CF-Connecting-IP"); fwd != "" {
			return fwd
		}
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			return strings.TrimSpace(strings.Split(fwd, ",")[0])
		}
	}
	return host
}

// RateLimit menegakkan batas laju per IP (anon), per ClientID, atau per UserSub.
func RateLimit(byIP, byClient, byUser *Limiter, trustedCIDRs []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			var key string
			var lim *Limiter
			switch {
			case p.UserSub != "":
				key, lim = "user:"+p.UserSub, byUser
			case p.ClientID != "":
				key, lim = "client:"+p.ClientID, byClient
			default:
				key, lim = "ip:"+ClientIP(r, trustedCIDRs), byIP
			}
			if !lim.Allow(key) {
				w.Header().Set("Retry-After", "5")
				WriteError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak permintaan")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ParseCIDRs menguraikan daftar CIDR dipisah koma dari TRUSTED_PROXY_CIDRS.
func ParseCIDRs(csv string) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range strings.Split(csv, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// LimitInFlight membatasi jumlah permintaan yang diproses bersamaan. Kelebihannya
// langsung dijawab 503 + Retry-After (load shedding) alih-alih menumpuk dan
// menghabiskan memori kontainer. Rute exempt (healthcheck) selalu lolos supaya
// Docker tidak menandai layanan yang sedang sibuk sebagai mati.
func LimitInFlight(max int, exempt string) func(http.Handler) http.Handler {
	if max <= 0 { // nilai kosong atau salah tidak boleh menolak semua permintaan
		max = 64
	}
	sem := make(chan struct{}, max)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == exempt {
				next.ServeHTTP(w, r)
				return
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
				next.ServeHTTP(w, r)
			default:
				w.Header().Set("Retry-After", "2")
				WriteError(w, http.StatusServiceUnavailable, "busy", "Server sedang sibuk, coba lagi sebentar")
			}
		})
	}
}
