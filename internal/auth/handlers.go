package auth

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
	"github.com/zulfanurhuda/selarest-core/internal/httpx"
)

// Module menyimpan semua yang dibutuhkan endpoint auth dan juga memenuhi
// authapi.Authenticator, sehingga satu nilai ini bisa diberikan ke middleware
// Identify tanpa paket lain perlu tahu detail internalnya.
type Module struct {
	repo            *Repo
	keys            *KeyStore
	extVerifier     *IssuerVerifier
	issuer          string
	serviceID       string
	accessTTL       time.Duration
	refreshTTL      time.Duration
	exchangeAllow   map[string]map[string]bool // aud -> scope -> boleh
	trustedIssuers  map[string]string          // iss -> jwks_url
	dummyHash       string
	loginByKey      *httpx.Limiter // percobaan login per kunci klien
	loginByAcct     *httpx.Limiter // percobaan login per akun dan kunci klien, klien lain tidak ikut terkunci
	loginGlobal     *httpx.Limiter // langit-langit semua login, melindungi memori argon2
	registerByKey   *httpx.Limiter // pendaftaran per kunci klien per jam
	registerGlobal  *httpx.Limiter // langit-langit pendaftaran per jam
	trustedCIDRs    []netip.Prefix
	clientKeySecret []byte
	deleter         authapi.UserDataDeleter
	writer          *sql.DB
	pairwiseSecret  []byte
}

// Options menampung opsi modul auth.
type Options struct {
	Issuer                string
	ServiceID             string
	AccessTTL             time.Duration
	RefreshTTL            time.Duration
	ExchangeAllow         string // "aud=scope,scope;aud2=scope3"
	TrustedIssuers        string // JSON {"iss":"jwks_url"}
	LoginPerMin           int    // percobaan login per kunci klien per menit; 0 berarti 20
	LoginAcctPerMin       int    // percobaan login per akun dan kunci klien per menit; 0 berarti 20
	LoginGlobalPerMin     int    // langit-langit login semua klien per menit; 0 berarti 300
	RegisterPerHour       int    // pendaftaran per kunci klien per jam; 0 berarti 10
	RegisterGlobalPerHour int    // langit-langit pendaftaran per jam; 0 berarti 120
	TrustedProxyCIDRs     []netip.Prefix
	ClientKeySecret       []byte // rahasia HMAC kunci klien dari IL, nil berarti mati
}

// NewModule merakit modul beserta dependensinya.
func NewModule(writer, reader *sql.DB, keyEncryptionSecret, pairwiseSecret []byte, deleter authapi.UserDataDeleter, opt Options) (*Module, error) {
	m := &Module{
		repo:            NewRepo(writer, reader),
		keys:            NewKeyStore(writer, keyEncryptionSecret),
		extVerifier:     NewIssuerVerifier(),
		issuer:          opt.Issuer,
		serviceID:       opt.ServiceID,
		accessTTL:       opt.AccessTTL,
		refreshTTL:      opt.RefreshTTL,
		deleter:         deleter,
		writer:          writer,
		pairwiseSecret:  pairwiseSecret,
		loginByKey:      httpx.NewLimiter(cmp.Or(opt.LoginPerMin, 20)),
		loginByAcct:     httpx.NewLimiter(cmp.Or(opt.LoginAcctPerMin, 20)),
		loginGlobal:     httpx.NewLimiter(cmp.Or(opt.LoginGlobalPerMin, 300)),
		registerByKey:   httpx.NewLimiterPerHour(cmp.Or(opt.RegisterPerHour, 10)),
		registerGlobal:  httpx.NewLimiterPerHour(cmp.Or(opt.RegisterGlobalPerHour, 120)),
		trustedCIDRs:    opt.TrustedProxyCIDRs,
		clientKeySecret: opt.ClientKeySecret,
	}
	// Dihitung sekali saat start, sebelum ada lalu lintas, supaya login email tak dikenal
	// selalu punya pembanding dan tidak pernah gagal karena slot argon2 penuh.
	dummy, err := HashPassword(context.Background(), "kata-sandi-dummy-untuk-waktu-konstan")
	if err != nil {
		return nil, err
	}
	m.dummyHash = dummy
	m.exchangeAllow = parseExchangeAllow(opt.ExchangeAllow)
	trustedIssuersJSON := opt.TrustedIssuers
	if trustedIssuersJSON == "" {
		trustedIssuersJSON = "{}"
	}
	var trusted map[string]string
	if err := json.Unmarshal([]byte(trustedIssuersJSON), &trusted); err != nil {
		return nil, fmt.Errorf("TRUSTED_ISSUERS bukan JSON valid: %w", err)
	}
	m.trustedIssuers = trusted
	if err := m.keys.EnsureActiveKey(context.Background()); err != nil {
		return nil, err
	}
	return m, nil
}

func parseExchangeAllow(spec string) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, part := range strings.Split(spec, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		audScopes := strings.SplitN(part, "=", 2)
		if len(audScopes) != 2 {
			continue
		}
		aud := audScopes[0]
		set := map[string]bool{}
		for _, s := range strings.Split(audScopes[1], ",") {
			if s = strings.TrimSpace(s); s != "" {
				set[s] = true
			}
		}
		out[aud] = set
	}
	return out
}

// Identify memenuhi authapi.Authenticator: membaca X-API-Key dan Authorization dan
// mengembalikan error hanya bila kredensial yang ADA ternyata tidak valid.
func (m *Module) Identify(r *http.Request) (authapi.Principal, error) {
	p := authapi.Principal{Kind: authapi.Anon}
	hasAny := false

	if key := r.Header.Get("X-API-Key"); key != "" {
		hasAny = true
		c, err := m.repo.VerifyClientKey(r.Context(), key)
		if err != nil {
			return p, err
		}
		p.ClientID, p.Tier = c.ID, c.Tier
		p.Kind = authapi.Client
	}

	if auth := r.Header.Get("Authorization"); auth != "" {
		hasAny = true
		raw, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok {
			return p, errors.New("skema otorisasi tidak dikenal")
		}
		claims, err := m.keys.VerifySelf(raw, m.issuer, m.serviceID)
		if err != nil {
			claims, err = m.verifyFromTrustedIssuer(raw)
			if err != nil {
				return p, err
			}
		}
		p.UserSub = claims.Subject
		p.Issuer = claims.Issuer
		p.Scopes = strings.Fields(claims.Scope)
		if p.Kind == authapi.Client {
			p.Kind = authapi.UserClient
		} else {
			p.Kind = authapi.User
		}
	}

	if !hasAny {
		return authapi.Principal{Kind: authapi.Anon}, nil
	}
	return p, nil
}

func (m *Module) verifyFromTrustedIssuer(raw string) (*Claims, error) {
	// iss dibaca tanpa verifikasi hanya untuk memilih jwks_url dari daftar yang SUDAH
	// kita konfigurasi (TRUSTED_ISSUERS), bukan dari mana pun klaim itu menunjuk.
	unverified := &Claims{}
	parser := jwt.NewParser()
	if _, _, err := parser.ParseUnverified(raw, unverified); err != nil {
		return nil, err
	}
	jwksURL, ok := m.trustedIssuers[unverified.Issuer]
	if !ok {
		return nil, errors.New("penerbit tidak terpercaya")
	}
	return m.extVerifier.VerifyExternal(raw, jwksURL, unverified.Issuer, m.serviceID)
}

// --- payload ---

type registerReq struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

type loginReq struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type tokenPairResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	User         *struct {
		DisplayName string `json:"display_name"`
	} `json:"user,omitempty"`
}

func (m *Module) issuePair(ctx context.Context, u User) (tokenPairResp, error) {
	access, err := m.keys.Issue(m.issuer, u.SubSelf, m.serviceID, "user", m.accessTTL)
	if err != nil {
		return tokenPairResp{}, err
	}
	refresh, err := m.repo.IssueRefreshToken(ctx, u.ID, uuid.NewString(), m.refreshTTL)
	if err != nil {
		return tokenPairResp{}, err
	}
	resp := tokenPairResp{AccessToken: access, RefreshToken: refresh, TokenType: "Bearer", ExpiresIn: int(m.accessTTL.Seconds())}
	resp.User = &struct {
		DisplayName string `json:"display_name"`
	}{DisplayName: u.DisplayName}
	return resp, nil
}

// clientKey mengembalikan kunci klien nyata: IP asli dari IL bila tanda tangannya sah,
// selain itu alamat koneksi atau proksi tepercaya.
func (m *Module) clientKey(r *http.Request) string {
	return httpx.ClientIP(r, m.trustedCIDRs, m.clientKeySecret)
}

// tolakLaju menjawab 429 untuk batas per kunci klien dan batas global.
func tolakLaju(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak permintaan")
}

// batasDaftar menjawab 429 bila pendaftaran melewati batas per kunci klien atau batas global per jam.
func (m *Module) batasDaftar(w http.ResponseWriter, r *http.Request) bool {
	if m.registerByKey.Allow(m.clientKey(r)) && m.registerGlobal.Allow("*") {
		return true
	}
	tolakLaju(w)
	return false
}

// HandleRegister menangani POST /auth/register
func (m *Module) HandleRegister(w http.ResponseWriter, r *http.Request) {
	if !m.batasDaftar(w, r) {
		return
	}
	var req registerReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	if d, ok := validateRegister(req); !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Data tidak valid", d...)
		return
	}
	hash, err := HashPassword(r.Context(), req.Password)
	if errors.Is(err, ErrBusy) {
		writeBusy(w)
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memproses kata sandi")
		return
	}
	userID := uuid.NewString()
	sub := Pairwise(m.pairwiseSecret, userID, m.serviceID)
	u, err := m.repo.CreateUser(r.Context(), strings.ToLower(req.Email), hash, req.DisplayName, sub)
	if errors.Is(err, ErrConflict) {
		httpx.WriteError(w, http.StatusConflict, "conflict", "Email sudah terdaftar")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menyimpan pengguna")
		return
	}
	pair, err := m.issuePair(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menerbitkan token")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, pair)
}

// HandleLogin menangani POST /auth/login. Melakukan satu perbandingan argon2 dummy pada email
// tidak dikenal, supaya waktu respons tidak membedakan "email salah" dari "kata sandi
// salah" (keduanya dijawab dengan pesan yang sama pula).
func (m *Module) HandleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if len(email) > 254 || len(req.Password) > 128 {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "Email atau kata sandi salah")
		return
	}
	key := m.clientKey(r)
	if !m.loginByKey.Allow(key) || !m.loginGlobal.Allow("*") {
		tolakLaju(w)
		return
	}
	// Jatah GAGAL per pasangan (akun, kunci klien) diperiksa tanpa dikonsumsi dan sebelum argon2,
	// sehingga kata sandi benar pun ditolak untuk pasangan yang sudah habis.
	// Percobaan dari klien lain tidak memblok akun korban.
	// shortcut: serangan terdistribusi lintas banyak kunci klien hanya dibatasi langit-langit global, naikkan dengan verifikasi token atau CAPTCHA bila perlu
	pasangan := email + "|" + key
	if m.loginByAcct.Exhausted(pasangan) {
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak percobaan masuk, coba lagi nanti")
		return
	}
	// gagal hanya dipanggil pada kredensial salah: hanya kegagalan yang mengonsumsi jatah pasangan.
	gagal := func() {
		_ = m.loginByAcct.Allow(pasangan)
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "Email atau kata sandi salah")
	}
	u, hash, err := m.repo.FindByEmail(r.Context(), email)
	if errors.Is(err, ErrNotFound) {
		if _, err := VerifyPassword(r.Context(), m.dummyHash, req.Password); errors.Is(err, ErrBusy) {
			writeBusy(w)
			return
		}
		gagal()
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memverifikasi akun")
		return
	}
	ok, err := VerifyPassword(r.Context(), hash, req.Password)
	if errors.Is(err, ErrBusy) {
		writeBusy(w)
		return
	}
	if err != nil || !ok {
		gagal()
		return
	}
	pair, err := m.issuePair(r.Context(), u)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menerbitkan token")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, pair)
}

// writeBusy menjawab 503 saat slot argon2 penuh: kata sandi belum diperiksa, klien boleh mencoba lagi.
func writeBusy(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "2")
	httpx.WriteError(w, http.StatusServiceUnavailable, "busy", "Server sedang sibuk, coba lagi sebentar")
}

type refreshReq struct {
	RefreshToken string `json:"refresh_token"`
}

// HandleRefresh menangani POST /auth/refresh. Pemakaian ulang token yang sudah dicabut
// mencabut seluruh keluarga sekaligus, karena itu tanda token telah dicuri.
func (m *Module) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	rt, err := m.repo.FindRefreshToken(r.Context(), req.RefreshToken)
	if errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "Sesi tidak valid, silakan masuk kembali")
		return
	}
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memverifikasi sesi")
		return
	}
	if rt.RevokedAt != nil || time.Now().After(rt.ExpiresAt) {
		_ = m.repo.RevokeFamily(r.Context(), rt.FamilyID)
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "Sesi tidak valid, silakan masuk kembali")
		return
	}
	u, err := m.repo.userByID(r.Context(), rt.UserID)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat pengguna")
		return
	}
	newRaw, err := m.repo.RotateRefreshToken(r.Context(), rt, m.refreshTTL)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memperbarui sesi")
		return
	}
	access, err := m.keys.Issue(m.issuer, u.SubSelf, m.serviceID, "user", m.accessTTL)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menerbitkan token")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, tokenPairResp{
		AccessToken: access, RefreshToken: newRaw, TokenType: "Bearer", ExpiresIn: int(m.accessTTL.Seconds()),
	})
}

// HandleLogout menangani POST /auth/logout, idempoten.
func (m *Module) HandleLogout(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	if rt, err := m.repo.FindRefreshToken(r.Context(), req.RefreshToken); err == nil {
		_ = m.repo.RevokeFamily(r.Context(), rt.FamilyID)
	}
	w.WriteHeader(http.StatusNoContent)
}

type exchangeReq struct {
	Aud   string `json:"aud"`
	Scope string `json:"scope"`
}

// HandleExchange menangani POST /auth/token/exchange. Hanya menerbitkan untuk pasangan
// aud+scope yang sudah ada di daftar izin yang dikonfigurasi, sehingga token kita
// tidak bisa dipakai untuk melakukan aksi yang tidak kita setujui di service lain.
func (m *Module) HandleExchange(w http.ResponseWriter, r *http.Request) {
	p := httpx.PrincipalFrom(r.Context())
	var req exchangeReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	allowed, ok := m.exchangeAllow[req.Aud]
	if !ok || !allowed[req.Scope] {
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "Kombinasi aud dan scope tidak diizinkan")
		return
	}
	sub := Pairwise(m.pairwiseSecret, p.UserSub, req.Aud)
	access, err := m.keys.Issue(m.issuer, sub, req.Aud, req.Scope, m.accessTTL)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menerbitkan token")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": int(m.accessTTL.Seconds()),
	})
}

type registerClientReq struct {
	Name    string `json:"name"`
	Contact string `json:"contact"`
}

// HandleRegisterClient menangani POST /clients, pendaftaran API key mandiri tier basic.
func (m *Module) HandleRegisterClient(w http.ResponseWriter, r *http.Request) {
	if !m.batasDaftar(w, r) {
		return
	}
	var req registerClientReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "Badan permintaan tidak valid")
		return
	}
	if req.Name == "" || req.Contact == "" {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request", "name dan contact wajib diisi")
		return
	}
	id, key, err := m.repo.RegisterClient(r.Context(), req.Name, req.Contact)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal mendaftarkan klien")
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"id": id, "key": key, "tier": "basic"})
}

// HandleJWKS menangani GET /.well-known/jwks.json (di root host, bukan /api/v1).
func (m *Module) HandleJWKS(w http.ResponseWriter, r *http.Request) {
	jwks, err := m.keys.JWKS(r.Context())
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat kunci publik")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	httpx.WriteJSON(w, http.StatusOK, jwks)
}

// HandleMe menangani GET /me (token wajib).
func (m *Module) HandleMe(w http.ResponseWriter, r *http.Request) {
	p := httpx.PrincipalFrom(r.Context())
	u, err := m.repo.FindBySub(r.Context(), p.UserSub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat profil")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"display_name": u.DisplayName,
		"email":        u.Email,
	})
}

// HandleDeleteMe menangani DELETE /me. Menghapus seluruh data domain pengguna lebih dulu,
// baru baris auth, dalam satu transaksi, lewat UserDataDeleter yang didaftarkan
// modul domain di main.go, supaya penghapusan akun tetap satu operasi atomik
// meski melintasi dua modul yang sengaja tidak saling mengimpor.
func (m *Module) HandleDeleteMe(w http.ResponseWriter, r *http.Request) {
	p := httpx.PrincipalFrom(r.Context())
	u, err := m.repo.FindBySub(r.Context(), p.UserSub)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal memuat profil")
		return
	}
	tx, err := m.writer.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menghapus akun")
		return
	}
	if err := m.deleter.DeleteUserData(r.Context(), tx, p.UserSub); err != nil {
		_ = tx.Rollback()
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menghapus data")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM auth_users WHERE id = ?`, u.ID); err != nil {
		_ = tx.Rollback()
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menghapus akun")
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "Gagal menghapus akun")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validateRegister(req registerReq) ([]httpx.Detail, bool) {
	var d []httpx.Detail
	if !strings.Contains(req.Email, "@") {
		d = append(d, httpx.Detail{Field: "email", Issue: "format email tidak valid"})
	}
	n := utf8.RuneCountInString(req.Password)
	if n < 10 || n > 128 {
		d = append(d, httpx.Detail{Field: "password", Issue: "harus 10 sampai 128 karakter"})
	}
	dn := utf8.RuneCountInString(req.DisplayName)
	if dn < 1 || dn > 50 {
		d = append(d, httpx.Detail{Field: "display_name", Issue: "harus 1 sampai 50 karakter"})
	}
	return d, len(d) == 0
}
