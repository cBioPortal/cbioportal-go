package javaschema

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

func TestJavaDBGuard(t *testing.T) {
	base := Config{DB: "go_blue", RawDB: "go_blue_raw", RefDB: "go_blue_ref"}
	for _, tc := range []struct {
		javaDB, want string // want: substring of the refusal; "": allowed
	}{
		{"java_import", ""},
		{"go_blue_java", ""},
		{"go_blue", "go's own databases"},
		{"go_blue_raw", "go's own databases"},
		{"go_blue_ref", "go's own databases"},
		{"cbioportal_public_blue", "production database"},
		{"CBIOPORTAL_PUBLIC_green", "production database"},
		{"system", "system database"},
		{"default", "system database"},
		{"information_schema", "system database"},
	} {
		cfg := base
		cfg.JavaDB = tc.javaDB
		err := cfg.check()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.javaDB, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: err %v, want %q", tc.javaDB, err, tc.want)
		}
	}
}

// Write refuses a protected Java database before it sends anything.
func TestWriteRefusesProtectedJavaDB(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer srv.Close()
	err := Write(Config{URL: srv.URL, DB: "go_blue", RawDB: "go_blue_raw", RefDB: "go_blue_ref", JavaDB: "go_blue"})
	if err == nil || hits != 0 {
		t.Fatalf("err %v after %d requests", err, hits)
	}
}

// With no studies in go's import, plan refuses instead of deleting every
// study of the Java database.
func TestPlanRefusesEmptyGoImport(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = append(sent, string(b))
	}))
	defer srv.Close()
	w := &writer{cfg: Config{DB: "go_blue", RawDB: "go_blue_raw", JavaDB: "java"}, j: ch.New(srv.URL, "java"), studyCols: map[string]string{}}
	_, _, _, err := w.plan()
	if err == nil || !strings.Contains(err.Error(), "has no studies") {
		t.Fatalf("err %v", err)
	}
	for _, sql := range sent {
		if !strings.HasPrefix(sql, "SELECT") {
			t.Errorf("plan changed something: %s", sql)
		}
	}
}
