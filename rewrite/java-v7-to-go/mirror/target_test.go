package mirror

import (
	"context"
	"strings"
	"testing"
)

func TestCheckTarget(t *testing.T) {
	base := Config{Prefix: "dev_go", ActiveDB: "dev_go_blue", SrcPrefix: "cbioportal_public_", MgmtDB: "mgmt"}
	for _, tc := range []struct {
		name, target, src string
		want              string // substring of the refusal; "": allowed
	}{
		{"no fixed target", "", "", ""},
		{"a preview database", "pr42", "", ""},
		{"the served database", "dev_go_blue", "", "a database in use"},
		{"the served raw database", "dev_go_blue_raw", "", "served raw database"},
		{"production's color", "cbioportal_public_blue", "", "production database"},
		{"production's prefix, other case", "CBIOPORTAL_PUBLIC_x", "", "production database"},
		{"under the configured source prefix", "src_green_copy", "", ""},
		{"the source", "pr42", "pr42", "a database in use"},
		{"the management database", "mgmt", "", "a database in use"},
		{"a system database", "system", "", "system database"},
		{"default", "default", "", "system database"},
	} {
		cfg := base
		cfg.TargetDB, cfg.SrcDB = tc.target, tc.src
		err := cfg.checkTarget()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: err %v, want %q", tc.name, err, tc.want)
		}
	}
	cfg := base
	cfg.SrcPrefix, cfg.TargetDB = "other_prod_", "other_prod_blue"
	if err := cfg.checkTarget(); err == nil || !strings.Contains(err.Error(), "production database") {
		t.Errorf("target under the configured SrcPrefix: %v", err)
	}
}

// Run refuses a protected target before it touches any database.
func TestRunRefusesProtectedTarget(t *testing.T) {
	e := &recordingExec{}
	r := &Runner{Cfg: Config{TargetDB: "cbioportal_public_green", Workdir: t.TempDir()}, C: e, Logf: func(string, ...any) {}}
	if _, err := r.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "refusing TARGET_DB") {
		t.Fatalf("err %v", err)
	}
	if len(e.sql) != 0 {
		t.Errorf("statements ran before the refusal: %q", e.sql)
	}
}

type recordingExec struct{ sql []string }

func (e *recordingExec) ExecuteServerwide(sql string) (string, error) {
	e.sql = append(e.sql, sql)
	return "", nil
}
