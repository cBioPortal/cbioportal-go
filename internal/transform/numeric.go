package transform

import "fmt"

// The study-view filters read a stored value as a number, and test it for
// NA, on every request. clinical_data_derived stores both answers next to
// each value, worked out once by the import with the expressions below. The
// API uses the same expressions on the tables that do not store them, so a
// stored answer and a computed one always agree.

// NumericValueSQL reads a stored value as a number the way cBioPortal bins
// it. A value may start with <, <=, > or >=. A value starting with < is
// read as a tiny bit less than its number, and one starting with > as a
// tiny bit more. Any other text, such as "1e5" or "1,5", gives NULL.
func NumericValueSQL(col string) string {
	return fmt.Sprintf("multiIf(NOT match(%[1]s, '^[><]?=?[-+]?[0-9]*[.,]?[0-9]+$'), NULL, "+
		"startsWith(%[1]s, '<=') OR startsWith(%[1]s, '>='), toFloat64OrNull(substr(%[1]s, 3)), "+
		"startsWith(%[1]s, '<'), toFloat64OrNull(substr(%[1]s, 2)) - exp(-10), "+
		"startsWith(%[1]s, '>'), toFloat64OrNull(substr(%[1]s, 2)) + exp(-10), "+
		"toFloat64OrNull(%[1]s))", col)
}

// ValueBoundSQL tells which way a value is open: -1 when it starts with <
// (an upper bound, such as "<5" or "<=5"), 1 when it starts with > (a lower
// bound), and 0 otherwise. A range filter with only a start accepts 0 and
// 1, one with only an end accepts 0 and -1, and one with both accepts 0.
func ValueBoundSQL(col string) string {
	return fmt.Sprintf("toInt8(multiIf(startsWith(%[1]s, '<'), -1, startsWith(%[1]s, '>'), 1, 0))", col)
}

// IsNASQL matches the NA spellings (and the empty string) of a stored value.
// upper, not upperUTF8: the spellings are ASCII, and chDB's macOS engine
// has no upperUTF8 (it is built without ICU).
func IsNASQL(col string) string {
	return fmt.Sprintf("(%[1]s = '' OR upper(%[1]s) IN ('NA', 'NAN', 'N/A'))", col)
}

// clinicalValueColumnsSQL lists the columns clinical_data_derived stores
// next to attribute_value: its number (attribute_value_num), which way it
// is open (attribute_value_bound) and whether it is NA (is_na).
func clinicalValueColumnsSQL(col string) string {
	return fmt.Sprintf("%s AS attribute_value_num, %s AS attribute_value_bound, toUInt8(%s) AS is_na",
		NumericValueSQL(col), ValueBoundSQL(col), IsNASQL(col))
}
