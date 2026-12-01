package openapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMount(t *testing.T) {
	mux := http.NewServeMux()
	Mount(mux)
	for path, want := range map[string]string{"/": "createApiReference", "/openapi.yaml": "openapi: 3", "/tidak-ada": "404"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: status %d, tidak memuat %q", path, rec.Code, want)
		}
	}
}
