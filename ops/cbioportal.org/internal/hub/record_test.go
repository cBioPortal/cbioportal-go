package hub

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/studyimport"
)

// fakeClickHouse records the SQL it receives and answers the queries
// tests care about.
type fakeClickHouse struct {
	mu     sync.Mutex
	sql    []string
	mode   string   // answer to the import log's last-mode query
	tables []string // answer to the list of tables in the raw database
}

func (f *fakeClickHouse) client(t *testing.T) *ch.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		q := string(b)
		if q == "" {
			q = r.URL.Query().Get("query")
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.sql = append(f.sql, q)
		switch {
		case strings.Contains(q, "FROM system.databases"):
			io.WriteString(w, "1\n")
		case strings.Contains(q, "argMax(mode"):
			io.WriteString(w, f.mode+"\n")
		case strings.Contains(q, "FROM system.tables"):
			io.WriteString(w, strings.Join(f.tables, "\n")+"\n")
		case strings.HasPrefix(q, "DROP DATABASE"):
			f.mode = ""
		}
	}))
	t.Cleanup(srv.Close)
	return ch.New(srv.URL, "default")
}

func (f *fakeClickHouse) matching(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, q := range f.sql {
		if strings.HasPrefix(q, prefix) {
			out = append(out, q)
		}
	}
	return out
}

func TestRecordRun(t *testing.T) {
	failedStudy := []studyimport.StudyResult{{Dir: "/x/public/b", Status: studyimport.Failed, Err: errors.New("bad")}}
	for _, tt := range []struct {
		name    string
		res     *studyimport.Result
		err     error
		failed  []string
		wantErr bool
		want    []string // substrings of the recorded row
	}{
		{"error without a result", nil, errors.New("reference data"), nil, true, []string{"'failure'", "reference data"}},
		{"success", &studyimport.Result{}, nil, nil, false, []string{"'success'", "[]"}},
		{"failed studies", &studyimport.Result{Studies: failedStudy}, nil, []string{"public/b"}, false, []string{"'partial'", "['public/b']"}},
		{"unbuilt keeps failed studies", &studyimport.Result{BuildPending: true, TransformErr: errors.New("oom")}, nil, []string{"public/b"}, true, []string{"'unbuilt'", "['public/b']"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeClickHouse{}
			if err := recordRun(f.client(t), "raw", "abc1234", tt.res, tt.err, 0, tt.failed); (err != nil) != tt.wantErr {
				t.Fatalf("error %v, want error %v", err, tt.wantErr)
			}
			rows := f.matching("INSERT INTO")
			if len(rows) != 1 {
				t.Fatalf("want one recorded row, got %q", f.sql)
			}
			for _, w := range tt.want {
				if !strings.Contains(rows[0], w) {
					t.Errorf("row %q lacks %q", rows[0], w)
				}
			}
		})
	}
}

func TestFailedStudiesNilResult(t *testing.T) {
	if got := failedStudies("/x", nil); got != nil {
		t.Errorf("got %q", got)
	}
}

func TestResetForModeKeepsTheLock(t *testing.T) {
	f := &fakeClickHouse{mode: ModePRStudiesPlusHub, tables: []string{"_hub_import_log", "cancer_study"}}
	r := &run{Settings: &Settings{DB: "pr_1", Raw: "pr_1_raw", Ref: "pr_1_ref"}, ch: f.client(t)}

	last, err := r.resetForMode(ModePRStudiesPlusHub)
	if err != nil || last != ModePRStudiesPlusHub || len(f.matching("DROP")) != 0 {
		t.Fatalf("same mode: %q, %v, dropped %q", last, err, f.matching("DROP"))
	}

	last, err = r.resetForMode(ModePRStudies)
	if err != nil || last != "" {
		t.Fatalf("other mode: %q, %v", last, err)
	}
	drops := strings.Join(f.matching("DROP"), "\n")
	for _, want := range []string{"DROP DATABASE IF EXISTS `pr_1` SYNC", "DROP DATABASE IF EXISTS `pr_1_ref` SYNC",
		"DROP TABLE IF EXISTS `pr_1_raw`.`cancer_study` SYNC", "DROP TABLE IF EXISTS `pr_1_raw`.`_hub_import_log` SYNC"} {
		if !strings.Contains(drops, want) {
			t.Errorf("missing %q in\n%s", want, drops)
		}
	}
	if strings.Contains(drops, "DROP DATABASE IF EXISTS `pr_1_raw`") || strings.Contains(drops, HubLockTable) {
		t.Errorf("the raw database and its lock must stay:\n%s", drops)
	}
	if q := strings.Join(f.matching("SELECT name FROM system.tables"), ""); !strings.Contains(q, "name != '"+HubLockTable+"'") {
		t.Errorf("the table list must exclude the lock: %q", q)
	}
}
