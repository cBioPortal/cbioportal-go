package studyview

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/cbioportal/cbioportal-go/internal/api/core"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
	"github.com/cbioportal/cbioportal-go/internal/transform"
)

// TestLiveNumericalValuesSQL checks, when CLICKHOUSE_TEST_URL is set, that
// a numeric range filter selects the same values whether it reads the
// columns clinical_data_derived stores or works them out from the text, and
// that both match cBioPortal's rule written with patterns over the text.
func TestLiveNumericalValuesSQL(t *testing.T) {
	url := os.Getenv("CLICKHOUSE_TEST_URL")
	if url == "" {
		t.Skip("CLICKHOUSE_TEST_URL not set")
	}
	c := ch.New(url, "default")
	values := []string{"5", "5.0", "<5", "<=5", ">5", ">=5", "=5", "1,5", ".5", "-3", "+7", "1e5", "NA", "",
		"abc", "10", ">10", "<=0.3", "0.3", "6", "<0", ">-1"}
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "('" + v + "')"
	}
	stored := fmt.Sprintf("(SELECT v AS attribute_value, %s AS attribute_value_num, %s AS attribute_value_bound, "+
		"toUInt8(%s) AS is_na FROM values('v String', %s))",
		transform.NumericValueSQL("v"), transform.ValueBoundSQL("v"), transform.IsNASQL("v"), strings.Join(quoted, ", "))
	num := func(s string) *json.Number { n := json.Number(s); return &n }
	// patterns is the rule as cBioPortal states it: the text must look like
	// a number, open only in the direction the range is.
	patterns := func(v dataFilterValue) string {
		f := transform.NumericValueSQL("attribute_value")
		switch {
		case v.Start != nil && v.End == nil:
			return fmt.Sprintf("match(attribute_value, '^>?=?[-+]?[0-9]*[.,]?[0-9]+$') AND %s > %s", f, *v.Start)
		case v.Start == nil:
			return fmt.Sprintf("match(attribute_value, '^<?=?[-+]?[0-9]*[.,]?[0-9]+$') AND %s <= %s", f, *v.End)
		case *v.Start == *v.End:
			return fmt.Sprintf("match(attribute_value, '^[-+]?[0-9]*[.,]?[0-9]+$') AND abs(%s - %s) < exp(-11)", f, *v.Start)
		}
		return fmt.Sprintf("match(attribute_value, '^[-+]?[0-9]*[.,]?[0-9]+$') AND %s > %s AND %s <= %s", f, *v.Start, f, *v.End)
	}
	for _, v := range []dataFilterValue{
		{Start: num("5")}, {End: num("5")}, {Start: num("0.3"), End: num("10")}, {Start: num("5"), End: num("5")},
		{Start: num("-2")}, {End: num("0")},
	} {
		sel := func(where string) string {
			out, err := c.Execute("SELECT groupArray(attribute_value) FROM (SELECT attribute_value FROM " + stored +
				" WHERE " + where + " ORDER BY attribute_value) FORMAT TabSeparated")
			if err != nil {
				t.Fatal(err)
			}
			return strings.TrimSpace(out)
		}
		want := sel(patterns(v))
		got := sel(numericalValuesSQL(core.NewArgs(), valueCols{"attribute_value", "attribute_value_num", "attribute_value_bound", "is_na"},
			[]dataFilterValue{v}))
		computed := sel(numericalValuesSQL(core.NewArgs(), computedValueCols("attribute_value"), []dataFilterValue{v}))
		if got != want || computed != want {
			t.Errorf("start %v end %v: stored columns select %s, computed %s, want %s", v.Start, v.End, got, computed, want)
		}
	}
}
