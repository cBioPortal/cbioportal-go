package contract

import (
	"strconv"
	"testing"
)

// ClickHouse fills the sort value of a sample without a string attribute with
// the empty string when the sort data is left-joined (only a NUMBER attribute
// is parsed with toFloat64OrNull and so stays NULL), so such samples come
// first in ascending order and last in descending order.
func TestContractClinicalDataTableMissingStringValue(t *testing.T) {
	requireAPI(t)
	all := clinicalTable(t, "pageSize=10000&sortBy=sampleId")
	present := map[string]map[string]bool{}
	text := map[string]bool{}
	for key, cells := range all {
		for _, c := range cells {
			attr, value := c["clinicalAttributeId"].(string), c["value"].(string)
			if present[attr] == nil {
				present[attr] = map[string]bool{}
			}
			present[attr][key] = true
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				text[attr] = true
			}
		}
	}
	for attr := range text {
		missing := len(all) - len(present[attr])
		if missing == 0 {
			continue
		}
		first := clinicalTable(t, "pageSize="+strconv.Itoa(missing)+"&sortBy="+attr+"&direction=ASC")
		wantEq(t, len(first), missing)
		for key := range first {
			if present[attr][key] {
				t.Errorf("%s ascending: sample %s has a value but is among the first %d, where the samples without one belong", attr, key, missing)
			}
		}
		rest := len(all) - missing
		descending := clinicalTable(t, "pageSize="+strconv.Itoa(rest)+"&sortBy="+attr+"&direction=DESC")
		for key := range descending {
			if !present[attr][key] {
				t.Errorf("%s descending: sample %s has no value but is among the first %d", attr, key, rest)
			}
		}
		return
	}
	t.Skip("no text sample attribute is missing on some samples of the fixture")
}
