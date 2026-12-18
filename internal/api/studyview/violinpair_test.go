package studyview

import "testing"

func violinStr(s string) *string { return &s }

// TestViolinNonNumericPair pins how ViolinPlotServiceImpl pairs a sample whose
// numerical attribute has no number: a sample-level category with a
// patient-level age range such as "26-30" yields a category named by the range.
func TestViolinNonNumericPair(t *testing.T) {
	cases := []struct {
		name    string
		row     scopedAttrRow
		cat     string
		numeric bool
		ok      bool
	}{
		{"patient-level range, sample-level category",
			scopedAttrRow{PatientA: violinStr("26-30"), SampleB: violinStr("Breast")}, "26-30", false, true},
		{"sample-level range, patient-level category",
			scopedAttrRow{SampleA: violinStr("26-30"), PatientB: violinStr("Breast")}, "Breast", false, true},
		{"same level is left out",
			scopedAttrRow{SampleA: violinStr("26-30"), SampleB: violinStr("Breast")}, "", false, false},
		{"both levels of one attribute is left out",
			scopedAttrRow{SampleA: violinStr("x"), PatientA: violinStr("y"), SampleB: violinStr("Breast")}, "", false, false},
		{"numeric category takes the number's place",
			scopedAttrRow{SampleA: violinStr("26-30"), PatientB: violinStr("7")}, "26-30", true, true},
	}
	for _, c := range cases {
		cat, _, numeric, ok := violinNonNumericPair(c.row)
		if ok != c.ok || (ok && (cat != c.cat || numeric != c.numeric)) {
			t.Errorf("%s: got (%q, %v, %v), want (%q, %v, %v)", c.name, cat, numeric, ok, c.cat, c.numeric, c.ok)
		}
	}
}
