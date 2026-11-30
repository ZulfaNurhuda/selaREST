package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/zulfanurhuda/selarest-core/internal/authapi"
)

func TestRequireUserRejectsAnonymous(t *testing.T) {
	called := false
	h := RequireUser(func(http.ResponseWriter, *http.Request) { called = true })

	req := httptest.NewRequestWithContext(context.Background(), "GET", "/x", nil) // tanpa Principal di context = anon
	rec := httptest.NewRecorder()
	h(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonim harus ditolak 401, dapat %d", rec.Code)
	}
	if called {
		t.Fatal("handler di belakangnya tidak boleh terpanggil untuk anonim")
	}
}

func TestRequireUserAllowsUserAndUserClient(t *testing.T) {
	for _, kind := range []authapi.Kind{authapi.User, authapi.UserClient} {
		called := false
		h := RequireUser(func(http.ResponseWriter, *http.Request) { called = true })
		req := httptest.NewRequestWithContext(context.Background(), "GET", "/x", nil)
		req = req.WithContext(WithPrincipal(context.Background(), authapi.Principal{Kind: kind, UserSub: "u1"}))
		rec := httptest.NewRecorder()
		h(rec, req)
		if !called {
			t.Fatalf("principal kind=%s harus diteruskan ke handler", kind)
		}
	}
}

func TestRequireUserRejectsClientOnly(t *testing.T) {
	h := RequireUser(func(http.ResponseWriter, *http.Request) {})
	req := httptest.NewRequestWithContext(context.Background(), "GET", "/x", nil)
	req = req.WithContext(WithPrincipal(context.Background(), authapi.Principal{Kind: authapi.Client, ClientID: "c1"}))
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("API key saja (tanpa token pengguna) harus ditolak 401, dapat %d", rec.Code)
	}
}
