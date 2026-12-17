package api

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
)

func TestSafeProxyPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/annotate/mutations/byProteinChange": true,
		"/a/b..c/d":                           true,
		"/../admin":                           false,
		"/a/./b":                              false,
		"/a/..":                               false,
		"/a?x=1":                              false,
		"/a#frag":                             false,
		`/a\b`:                                false,
		"/a/%2e%2E/b":                         false,
		"/a%2Fb":                              false,
		"/a\nb":                               false,
	} {
		if got := safeProxyPath(path); got != want {
			t.Errorf("safeProxyPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestOncokbProxyRejectsPathEscapes(t *testing.T) {
	reached := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
	}))
	defer upstream.Close()
	h := NewRouter(newState(&core.State{Opts: core.Options{OncoKBURL: upstream.URL + "/api/v1"}}))
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for _, p := range []string{"/../../other", "/x?admin=1", "/x#y"} {
		req := httptest.NewRequest(http.MethodGet, oncokbProxyPrefix+enc(p), nil)
		req.Header.Set("X-Proxy-User-Agreement", oncokbUserAgreement)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", p, rec.Code)
		}
	}
	if reached {
		t.Error("an unsafe path reached the upstream")
	}
}

func TestOncokbProxyBodyLimit(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer upstream.Close()
	h := NewRouter(newState(&core.State{Opts: core.Options{OncoKBURL: upstream.URL + "/api/v1"}}))
	enc := base64.StdEncoding.EncodeToString([]byte("/annotate"))
	var zbuf bytes.Buffer
	zw := gzip.NewWriter(&zbuf)
	zw.Write(bytes.Repeat([]byte("a"), core.MaxBodyBytes+1))
	zw.Close()
	req := httptest.NewRequest(http.MethodPost, oncokbProxyPrefix+enc, &zbuf)
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("X-Proxy-User-Agreement", oncokbUserAgreement)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), core.MsgBodyTooLarge) {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
}
