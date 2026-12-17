package core

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func bodyLimitHandler(read func(*http.Request)) http.Handler {
	return GunzipBody(LimitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		read(r)
		w.WriteHeader(http.StatusOK)
	})))
}

func gzipOf(n int) *bytes.Buffer {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Write(bytes.Repeat([]byte("a"), n))
	zw.Close()
	return &b
}

func TestLimitBodyDeclaredLength(t *testing.T) {
	h := bodyLimitHandler(func(r *http.Request) { t.Error("handler reached") })
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader("{}"))
	req.ContentLength = MaxBodyBytes + 1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestLimitBodyGzipBomb(t *testing.T) {
	for name, read := range map[string]func(*http.Request){
		"ReadBody":     func(r *http.Request) { var v []string; ReadBody(r, &v) },
		"BufferedBody": func(r *http.Request) { BufferedBody(r) },
		"ReadAllBody":  func(r *http.Request) { ReadAllBody(r) },
	} {
		req := httptest.NewRequest(http.MethodPost, "/x", gzipOf(MaxBodyBytes+1))
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		bodyLimitHandler(read).ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: status %d, want 413", name, rec.Code)
		}
	}
}

func TestLimitBodyThroughBodyErrors(t *testing.T) {
	h := GunzipBody(LimitBody(BodyErrors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v []string
		ReadBody(r, &v)
	}))))
	req := httptest.NewRequest(http.MethodPost, "/x", gzipOf(MaxBodyBytes+1))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), MsgBodyTooLarge) {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
}

func TestLimitBodyAllowsLargeRealBody(t *testing.T) {
	body := `[` + strings.Repeat(`"x",`, 5_000_000) + `"y"]`
	h := bodyLimitHandler(func(r *http.Request) {
		var v []string
		ReadBody(r, &v)
		if len(v) != 5_000_001 {
			t.Errorf("decoded %d", len(v))
		}
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
}
