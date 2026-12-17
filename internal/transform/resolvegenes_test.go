package transform

import (
	"strings"
	"testing"
)

// resolveGenesSQL applies the disambiguation list to an alias that names
// several genes, and takes any other alias only when it names one.
func TestResolveGenesSQLDisambiguates(t *testing.T) {
	sql := resolveGenesSQL("ref", "SELECT 'MLL2' AS sym")
	for _, want := range []string{"t.sym = 'MLL2', toInt64(8085)", "t.sym = 'CDC2', toInt64(983)", "ga.n = 1, ga.e", "ga.n > 1"} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %q:\n%s", want, sql)
		}
	}
}
