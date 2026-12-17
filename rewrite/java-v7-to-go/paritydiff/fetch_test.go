package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetFreshBypassesCache(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		fmt.Fprintf(w, "[%d]", hits)
	}))
	defer srv.Close()
	f := &fetcher{origin: srv.URL, client: srv.Client(), cacheDir: t.TempDir()}
	rq := request{Method: "GET", Path: "/x"}
	first, _ := f.get(rq)
	cached, _ := f.get(rq)
	fresh, _ := f.getFresh(rq)
	if hits != 2 {
		t.Fatalf("origin asked %d times, want 2 (the first get, the fresh get)", hits)
	}
	b1, _ := first.bytes()
	b2, _ := cached.bytes()
	b3, _ := fresh.bytes()
	if string(b1) != string(b2) || string(b3) == string(b1) {
		t.Fatalf("answers %s %s %s", b1, b2, b3)
	}
}
