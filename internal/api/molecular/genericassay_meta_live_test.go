package molecular

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// countingWriter discards a response, keeping its size and its first bytes.
type countingWriter struct {
	header http.Header
	n      int64
	head   []byte
}

func (c *countingWriter) Header() http.Header { return c.header }
func (c *countingWriter) WriteHeader(int)     {}
func (c *countingWriter) Write(p []byte) (int, error) {
	if len(c.head) < 400 {
		c.head = append(c.head, p[:min(len(p), 400-len(c.head))]...)
	}
	c.n += int64(len(p))
	return len(p), nil
}

// TestLiveGenericAssayMetaLargeProfile answers generic-assay-meta/fetch for a
// profile with 400,000 entities, as a methylation profile has, when
// CLICKHOUSE_TEST_URL is set. The answer comes in the entities' numeric-prefix
// order, and the heap stays small while it is written: the rows are streamed
// from ClickHouse to the response, never collected.
func TestLiveGenericAssayMetaLargeProfile(t *testing.T) {
	base := os.Getenv("CLICKHOUSE_TEST_URL")
	if base == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	const entities = 400_000
	db := fmt.Sprintf("cbioportal_go_test_gameta_%d", os.Getpid())
	rawDB := db + "_raw"
	admin := ch.New(base, "default")
	exec := func(sql string) {
		t.Helper()
		if _, err := admin.Execute(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, d := range []string{db, rawDB} {
		exec("CREATE DATABASE " + d)
		t.Cleanup(func() { _, _ = admin.Execute("DROP DATABASE IF EXISTS " + d) })
	}
	exec("CREATE TABLE " + db + ".molecular_profile (molecular_profile_id String, study_id String, profile_stable_id String, " +
		"molecular_alteration_type String, datatype String) ENGINE = MergeTree ORDER BY molecular_profile_id")
	exec("INSERT INTO " + db + ".molecular_profile VALUES ('big_methylation', 'big', 'methylation', 'GENERIC_ASSAY', 'LIMIT-VALUE')")
	exec("CREATE TABLE " + rawDB + ".generic_assay_profile_entity (study_id String, profile_stable_id String, entity_stable_id String) " +
		"ENGINE = MergeTree ORDER BY (study_id, profile_stable_id, entity_stable_id)")
	exec("CREATE TABLE " + rawDB + ".generic_assay_entity_meta (study_id String, entity_stable_id String, entity_type String, " +
		"properties Map(String, String)) ENGINE = MergeTree ORDER BY (entity_stable_id, study_id)")
	exec(fmt.Sprintf("INSERT INTO %s.generic_assay_profile_entity SELECT 'big', 'methylation', concat('cg', toString(number)) FROM numbers(%d)", rawDB, entities))
	exec(fmt.Sprintf("INSERT INTO %s.generic_assay_entity_meta SELECT 'big', concat('cg', toString(number)), 'GENERIC_ASSAY', "+
		"map('NAME', concat('cg', toString(number)), 'DESCRIPTION', 'Methylation probe of the Illumina HumanMethylation450 array', "+
		"'URL', concat('https://example.org/probe/', toString(number)), 'GENE', 'GENE1;GENE2;GENE3', 'CHROMOSOME', '17', "+
		"'GENOMIC_POSITION', toString(number * 7), 'STRAND', '+') FROM numbers(%d)", rawDB, entities))
	exec(fmt.Sprintf("INSERT INTO %s.generic_assay_entity_meta VALUES ('big', '10x', 'GENERIC_ASSAY', map('NAME', 'ten')), "+
		"('big', '9a', 'GENERIC_ASSAY', map('NAME', 'nine'))", rawDB))
	exec(fmt.Sprintf("INSERT INTO %s.generic_assay_profile_entity VALUES ('big', 'methylation', '10x'), ('big', 'methylation', '9a')", rawDB))

	c := ch.New(base, db)
	c.SetDatabaseAliases(rawDB, "")
	mux := http.NewServeMux()
	New(&core.State{CH: c, Props: map[string]string{}}).Routes(mux)

	runtime.GC()
	var peak atomic.Uint64
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		var ms runtime.MemStats
		for {
			runtime.ReadMemStats(&ms)
			if ms.HeapInuse > peak.Load() {
				peak.Store(ms.HeapInuse)
			}
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()

	req := httptest.NewRequest(http.MethodPost, "/api/generic-assay-meta/fetch", strings.NewReader(`{"molecularProfileIds":["big_methylation"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := &countingWriter{header: http.Header{}}
	mux.ServeHTTP(w, req)
	close(done)
	<-stopped

	t.Logf("response %d bytes, peak heap in use %d MB", w.n, peak.Load()>>20)
	if w.n < entities*100 {
		t.Fatalf("response of %d bytes is too short for %d entities", w.n, entities)
	}
	if got := string(w.head); !strings.HasPrefix(got, `[{"stableId":"cg0"`) {
		t.Errorf("response starts %.80s, want cg0 (no numeric prefix, sorting first) first", got)
	}
	if mb := peak.Load() >> 20; mb > 100 {
		t.Errorf("peak heap in use %d MB while answering, want a small bounded amount", mb)
	}
}
