package transform

import (
	"fmt"
	"os"
	"strings"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// TestLiveStudyAccess: a study is public unless its meta_study.txt says
// study_access: private (cbioportal-core CancerStudyReader.publicStudy), and
// its groups are kept in the order cbioportal-core stores them. A staging
// table from a build that did not keep study_access reads as all public.
func TestLiveStudyAccess(t *testing.T) {
	base := os.Getenv("CLICKHOUSE_TEST_URL")
	if base == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	rawDB, db, refDB := scratchDatabases(t, base, "transform_access_test")
	studies := map[string]string{
		"access_private": "study_access: private\ngroups: COMPONC;SOLITD;PUBLIC\n",
		"access_public":  "study_access: public\n",
		"access_absent":  "",
		"access_padded":  "study_access:   private  \n",
	}
	files := map[string]string{}
	for id, extra := range studies {
		files[id+"/meta_study.txt"] = "type_of_cancer: brca\ncancer_study_identifier: " + id + "\nname: a\ndescription: d\n" + extra
	}
	for id := range studies {
		ingestFiles(t, base, rawDB, map[string]string{"meta_study.txt": files[id+"/meta_study.txt"]})
	}
	read := func() string {
		t.Helper()
		if _, err := Apply(ch.New(base, rawDB), rawDB, db, refDB); err != nil {
			t.Fatal(err)
		}
		out, err := ch.New(base, "default").Execute(fmt.Sprintf(
			"SELECT study_id, public_study, groups FROM `%s`.cancer_study ORDER BY study_id FORMAT TabSeparated", db))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	want := "access_absent\t1\t\n" +
		"access_padded\t0\t\n" +
		"access_private\t0\tSOLITD;COMPONC;PUBLIC\n" +
		"access_public\t1\t"
	if got := read(); got != strings.TrimSpace(want) {
		t.Errorf("public_study and groups:\n%s\nwant:\n%s", got, want)
	}

	if _, err := ch.New(base, "default").Execute(fmt.Sprintf(
		"ALTER TABLE `%s`.cancer_study DROP COLUMN study_access", rawDB)); err != nil {
		t.Fatal(err)
	}
	want = "access_absent\t1\t\n" +
		"access_padded\t1\t\n" +
		"access_private\t1\tSOLITD;COMPONC;PUBLIC\n" +
		"access_public\t1\t"
	if got := read(); got != strings.TrimSpace(want) {
		t.Errorf("without a staged study_access:\n%s\nwant:\n%s", got, want)
	}
}
