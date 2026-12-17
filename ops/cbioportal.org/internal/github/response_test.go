package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetResponseErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/empty":
		case "/truncated":
			w.Header().Set("Content-Length", "100")
			fmt.Fprint(w, `{"state":"op`)
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		default:
			fmt.Fprint(w, `{"state":"open"}`)
		}
	}))
	defer srv.Close()
	c := &Client{API: srv.URL}
	ctx := context.Background()

	var pr PullRequest
	if err := c.Get(ctx, "/ok", &pr); err != nil || pr.State != "open" {
		t.Fatalf("ok: %+v, %v", pr, err)
	}
	pr = PullRequest{}
	if err := c.Get(ctx, "/empty", &pr); err == nil {
		t.Errorf("an empty body read into a value is an error, got %+v", pr)
	}
	if err := c.Get(ctx, "/empty", nil); err != nil {
		t.Errorf("an empty body with no value to fill: %v", err)
	}
	pr = PullRequest{}
	if err := c.Get(ctx, "/truncated", &pr); err == nil {
		t.Errorf("a body cut short is an error, got %+v", pr)
	}
}
