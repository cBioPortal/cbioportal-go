package core

import (
	"fmt"
	"os"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// TestLiveStudyPublicSQL runs the public flag against each shape of study
// row, when CLICKHOUSE_TEST_URL (e.g. http://localhost:18123) is set: a model
// with public_study, a model without it over a raw table that keeps
// study_access, and one over a raw table that does not.
func TestLiveStudyPublicSQL(t *testing.T) {
	base := os.Getenv("CLICKHOUSE_TEST_URL")
	if base == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	pid := os.Getpid()
	rawDB := fmt.Sprintf("cbioportal_go_test_pub_raw_%d", pid)
	admin := ch.New(base, "default")
	exec := func(sql string) {
		t.Helper()
		if _, err := admin.Execute(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	modelDB := func(name, cols, values string) string {
		t.Helper()
		db := fmt.Sprintf("cbioportal_go_test_pub_%s_%d", name, pid)
		exec("CREATE DATABASE " + db)
		t.Cleanup(func() { _, _ = admin.Execute("DROP DATABASE IF EXISTS " + db) })
		exec("CREATE TABLE " + db + ".cancer_study (" + cols + ") ENGINE = MergeTree ORDER BY study_id")
		exec("INSERT INTO " + db + ".cancer_study VALUES " + values)
		return db
	}
	exec("CREATE DATABASE " + rawDB)
	t.Cleanup(func() { _, _ = admin.Execute("DROP DATABASE IF EXISTS " + rawDB) })
	exec("CREATE TABLE " + rawDB + ".cancer_study (study_id String, study_access String) ENGINE = MergeTree ORDER BY study_id")
	exec("INSERT INTO " + rawDB + ".cancer_study VALUES ('a', 'private'), ('b', 'public'), ('c', ''), ('d', ' private ')")

	type row struct {
		StudyID string `json:"study_id"`
		Public  int    `json:"public"`
	}
	for name, tc := range map[string]struct {
		model string
		raw   string
		want  string
	}{
		"public_study": {modelDB("flag", "study_id String, groups String, public_study UInt8",
			"('a', 'PUBLIC', 0), ('b', '', 1), ('c', '', 1), ('d', '', 0)"), rawDB, "a0 b1 c1 d0"},
		"study_access": {modelDB("access", "study_id String, groups String",
			"('a', 'PUBLIC'), ('b', ''), ('c', ''), ('d', '')"), rawDB, "a0 b1 c1 d0"},
		"neither": {modelDB("none", "study_id String, groups String",
			"('a', ''), ('b', 'PUBLIC'), ('c', ''), ('d', '')"), "cbioportal_go_test_pub_missing", "a1 b1 c1 d1"},
	} {
		c := ch.New(base, tc.model)
		c.SetDatabaseAliases(tc.raw, "")
		s := &State{CH: c}
		rows, err := ch.Query[row](c, "SELECT study_id, "+s.StudyPublicSQL("")+" AS public FROM cancer_study ORDER BY study_id")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got := ""
		for i, r := range rows {
			if i > 0 {
				got += " "
			}
			got += fmt.Sprintf("%s%d", r.StudyID, r.Public)
		}
		if got != tc.want {
			t.Errorf("%s: public flags %q, want %q", name, got, tc.want)
		}
	}
}
