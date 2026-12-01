// Package openapi menyajikan spec OpenAPI beserta halaman dokumentasinya.
package openapi

import (
	_ "embed"
	"net/http"
)

//go:embed core.yaml
var spec []byte

//go:embed docs.html
var page []byte

// Mount memasang halaman dokumentasi di root dan spec mentah di /openapi.yaml.
func Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", serve("text/html; charset=utf-8", page))
	mux.HandleFunc("GET /openapi.yaml", serve("application/yaml; charset=utf-8", spec))
}

func serve(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}
