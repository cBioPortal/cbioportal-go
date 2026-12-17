package transform

import (
	"strings"
	"testing"

	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

func TestNamespaceColumnsSQLEscapesNames(t *testing.T) {
	for _, name := range []string{
		"O'Brien",
		`back\slash`,
		`quote"d`,
		"x') OR 1=1 --",
		`a\'b"c`,
	} {
		has := map[string]bool{strings.ToLower(name) + "_sub": true}
		sql := namespaceColumnsSQL([]string{name}, "raw", has, "m.")
		wantKey := ch.SQLLit(jsonString(name)) + ":{"
		if !strings.Contains(sql, wantKey) {
			t.Errorf("%q: JSON key %s not in %s", name, wantKey, sql)
		}
		if !strings.Contains(sql, "'"+ch.SQLLit(strings.ToLower(name))+"'") {
			t.Errorf("%q: lower-cased name literal not escaped in %s", name, sql)
		}
	}
}

func TestNamespaceColumnsSQLNumbersAreValidJSON(t *testing.T) {
	sql := namespaceColumnsSQL([]string{"NS"}, "raw", map[string]bool{"ns_v": true}, "m.")
	if !strings.Contains(sql, `^-?(0|[1-9][0-9]*)(\\.[0-9]+)?([eE][-+]?[0-9]+)?$`) {
		t.Errorf("number pattern allows leading zeros: %s", sql)
	}
}

func TestAttrIDRenameRowsUsesAssignedColumns(t *testing.T) {
	text := strings.Join([]string{
		"s1\tBMI>25\tBMI_25",
		"s1\tBMI<25\tBMI_25_2",
		"s1\tAGE\tAGE",
		"s2\t1P19Q\t_1P19Q",
		"s3\tOLD>1\t",
	}, "\n")
	got := attrIDRenameRows(text)
	rows := strings.Split(got, " UNION ALL ")
	want := []string{
		"SELECT 's1' AS study_id, 'BMI_25' AS col, 'BMI>25' AS attr_id",
		"SELECT 's1' AS study_id, 'BMI_25_2' AS col, 'BMI<25' AS attr_id",
		"SELECT 's2' AS study_id, '_1P19Q' AS col, '1P19Q' AS attr_id",
		"SELECT 's3' AS study_id, 'OLD_1' AS col, 'OLD>1' AS attr_id",
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows: %s", len(rows), got)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, rows[i], want[i])
		}
	}
}

func TestAttrIDRenameRowsKeepsOneAttributePerColumn(t *testing.T) {
	got := attrIDRenameRows("s1\tBMI>25\tBMI_25\ns1\tBMI<25\tBMI_25")
	if strings.Count(got, "SELECT") != 1 {
		t.Errorf("a column maps to more than one attribute: %s", got)
	}
}
