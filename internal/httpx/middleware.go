package httpx

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxPrincipal
	ctxReqInfo
)

type reqInfo struct {
	Route    string
	ClientID string
	SubHash  string
}

// NoteIdentity mencatat ID klien dan potongan hash sub ke log akses permintaan ini.
func NoteIdentity(ctx context.Context, clientID, sub string) {
	info, ok := ctx.Value(ctxReqInfo).(*reqInfo)
	if !ok {
		return
	}
	info.ClientID = clientID
	if sub != "" {
		sum := sha256.Sum256([]byte(sub))
		info.SubHash = hex.EncodeToString(sum[:])[:8]
	}
}

// CaptureRoute membungkus ServeMux agar pola rute yang cocok terekam di log akses
// walaupun middleware di antara AccessLog dan mux membuat salinan Request lewat WithContext.
func CaptureRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if info, ok := r.Context().Value(ctxReqInfo).(*reqInfo); ok {
			info.Route = r.Pattern
		}
	})
}

func normalizeRoute(pattern string) string {
	if pattern == "" {
		return "unmatched"
	}
	if _, rest, ok := strings.Cut(pattern, " "); ok && strings.HasPrefix(rest, "/") {
		return rest
	}
	return pattern
}

func logLevel(status int) slog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case status >= http.StatusBadRequest:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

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
				reqID := RequestIDFrom(r.Context())
				if reqID == "" {
					reqID = w.Header().Get("X-Request-ID")
				}
				slog.Error("panic",
					"request_id", reqID,
					"method", r.Method,
					"path", r.URL.Path,
					"panic", fmt.Sprint(rec),
				)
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
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// AccessLog mencatat satu baris log JSON terstruktur per permintaan tanpa badan atau rahasia.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &reqInfo{}
		ctx := context.WithValue(r.Context(), ctxReqInfo, info)
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(ctx))
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		route := info.Route
		if route == "" {
			route = r.Pattern
		}
		attrs := []any{
			"request_id", RequestIDFrom(ctx),
			"method", r.Method,
			"route", normalizeRoute(route),
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"bytes_out", rec.bytes,
		}
		if info.ClientID != "" {
			attrs = append(attrs, "client_id", info.ClientID)
		}
		if info.SubHash != "" {
			attrs = append(attrs, "user_sub_hash", info.SubHash)
		}
		slog.Log(ctx, logLevel(status), "request", attrs...)
	})
}

// gzipMin adalah ambang badan di atas mana respons baru di-gzip. Di bawahnya overhead gzip tidak sepadan.
const gzipMin = 1 << 10

var gzipPool = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

// compressWriter menahan badan sampai ambang gzipMin tercapai atau handler selesai,
// lalu memutuskan: gzip, atau polos bila badan kecil, status 204 atau 304, atau respons
// sudah punya Content-Encoding dari handler (misalnya respons proksi yang sudah dikompresi).
type compressWriter struct {
	http.ResponseWriter
	status int          // kode dari WriteHeader, 0 bila belum ada
	buf    []byte       // badan yang ditahan sebelum keputusan diambil
	gw     *gzip.Writer // nil bila respons tidak dikompresi
	done   bool         // keputusan sudah diambil dan header sudah ditulis
}

func (c *compressWriter) WriteHeader(status int) {
	if !c.done && c.status == 0 {
		c.status = status
	}
}

func (c *compressWriter) Write(b []byte) (int, error) {
	if c.done {
		return c.out(b)
	}
	c.buf = append(c.buf, b...)
	if len(c.buf) <= gzipMin {
		return len(b), nil
	}
	c.begin(c.compressible())
	_, err := c.out(c.buf)
	c.buf = nil
	return len(b), err
}

// compressible mengembalikan true bila respons boleh di-gzip.
func (c *compressWriter) compressible() bool {
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	return status != http.StatusNoContent && status != http.StatusNotModified && c.Header().Get("Content-Encoding") == ""
}

// begin menulis header yang tertahan. Saat dikompresi, Content-Length dibuang karena
// ukuran badan berubah: Content-Length basi membuat klien menolak responsnya.
func (c *compressWriter) begin(compress bool) {
	c.done = true
	status := c.status
	if status == 0 {
		status = http.StatusOK
	}
	if compress {
		c.Header().Del("Content-Length")
		c.Header().Set("Content-Encoding", "gzip")
		c.gw = gzipPool.Get().(*gzip.Writer)
		c.gw.Reset(c.ResponseWriter)
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *compressWriter) out(b []byte) (int, error) {
	if c.gw != nil {
		return c.gw.Write(b)
	}
	return c.ResponseWriter.Write(b)
}

// finish dipanggil sesudah handler selesai: badan yang masih ditahan keluar polos,
// dan gzip ditutup lalu dikembalikan ke pool.
func (c *compressWriter) finish() {
	if !c.done {
		c.begin(false)
		_, _ = c.out(c.buf)
		c.buf = nil
	}
	if c.gw != nil {
		_ = c.gw.Close()
		c.gw.Reset(io.Discard)
		gzipPool.Put(c.gw)
		c.gw = nil
	}
}

// Compress mengompresi respons dengan gzip bila klien mendukung dan badan melewati 1 KiB.
func Compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		cw := &compressWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		cw.finish()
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
			NoteIdentity(r.Context(), p.ClientID, p.UserSub)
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

// ClientIP mengambil alamat klien. Kunci klien dari IL dipercaya hanya bila tanda
// tangannya sah (clientKeySecret). Header pemalsu-alamat (CF-Connecting-IP,
// X-Forwarded-For) hanya dipercaya bila paket ini benar-benar datang dari jaringan
// proksi tepercaya (trustedCIDRs); jika tidak, siapa pun bisa menulis header itu
// sendiri untuk melewati pembatasan laju per IP.
func ClientIP(r *http.Request, trustedCIDRs []netip.Prefix, clientKeySecret []byte) string {
	if key, ok := verifiedClientKey(r, clientKeySecret); ok {
		return key
	}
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

// RateLimit menegakkan batas laju per kunci klien (anon), per ClientID, atau per UserSub.
func RateLimit(byIP, byClient, byUser *Limiter, trustedCIDRs []netip.Prefix, clientKeySecret []byte) func(http.Handler) http.Handler {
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
				key, lim = "ip:"+ClientIP(r, trustedCIDRs, clientKeySecret), byIP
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
func LimitInFlight(limit int, exempt string) func(http.Handler) http.Handler {
	if limit <= 0 { // nilai kosong atau salah tidak boleh menolak semua permintaan
		limit = 64
	}
	sem := make(chan struct{}, limit)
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
