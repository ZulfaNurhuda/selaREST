package httpx

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

var (
	badanKecil = strings.Repeat("a", 500)
	badanBesar = strings.Repeat("b", 3<<10)
)

func jalankanCompress(t *testing.T, acceptEncoding string, h http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	rec := httptest.NewRecorder()
	Compress(h).ServeHTTP(rec, req)
	return rec
}

func bacaGzip(t *testing.T, b []byte) string {
	t.Helper()
	gr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("badan bukan gzip yang valid: %v", err)
	}
	out, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("dekompresi gagal: %v", err)
	}
	return string(out)
}

func tulis(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, s) }
}

func TestCompressBadanKecilTetapPolos(t *testing.T) {
	rec := jalankanCompress(t, "gzip", tulis(badanKecil))
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("badan 500 byte harus polos, dapat Content-Encoding %q", enc)
	}
	if rec.Body.String() != badanKecil {
		t.Fatal("badan kecil berubah padahal harus polos")
	}
}

func TestCompressBadanBesarDigzipDanBisaDibaca(t *testing.T) {
	rec := jalankanCompress(t, "gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(badanBesar)))
		_, _ = io.WriteString(w, badanBesar)
	})
	if enc := rec.Header().Get("Content-Encoding"); enc != "gzip" {
		t.Fatalf("badan 3 KiB harus gzip, dapat Content-Encoding %q", enc)
	}
	if cl := rec.Header().Get("Content-Length"); cl != "" {
		t.Fatalf("Content-Length basi harus dibuang, masih %q", cl)
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatal("Vary: Accept-Encoding wajib ada saat respons bisa dikompresi")
	}
	if got := bacaGzip(t, rec.Body.Bytes()); got != badanBesar {
		t.Fatal("hasil dekompresi tidak sama dengan badan asli")
	}
}

func TestCompressTidakMenggzipUlangResponsBerEncoding(t *testing.T) {
	var pre bytes.Buffer
	zw := gzip.NewWriter(&pre)
	_, _ = zw.Write([]byte(badanBesar))
	_ = zw.Close()

	rec := jalankanCompress(t, "gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(pre.Bytes())
	})
	if !bytes.Equal(rec.Body.Bytes(), pre.Bytes()) {
		t.Fatal("respons yang sudah ber-Content-Encoding harus lewat apa adanya, tanpa gzip kedua")
	}
	if got := bacaGzip(t, rec.Body.Bytes()); got != badanBesar {
		t.Fatal("respons ber-Content-Encoding tidak bisa didekompresi sekali")
	}
}

func TestCompressTanpaAcceptEncoding(t *testing.T) {
	rec := jalankanCompress(t, "", tulis(badanBesar))
	if enc := rec.Header().Get("Content-Encoding"); enc != "" {
		t.Fatalf("klien tanpa dukungan gzip harus dapat polos, dapat %q", enc)
	}
	if rec.Body.String() != badanBesar {
		t.Fatal("badan berubah untuk klien tanpa dukungan gzip")
	}
}

func TestCompressMelewatiStatus204Dan304(t *testing.T) {
	rec := jalankanCompress(t, "gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if rec.Code != http.StatusNoContent || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("204 harus lewat polos: status %d, Content-Encoding %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}

	rec = jalankanCompress(t, "gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
		_, _ = io.WriteString(w, badanBesar)
	})
	if rec.Code != http.StatusNotModified || rec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("304 harus lewat polos: status %d, Content-Encoding %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
}
