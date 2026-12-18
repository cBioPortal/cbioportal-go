package studyview

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// TestViolinEmptyCategoryJSON pins the row of a category without numbers:
// Jackson writes the infinite whiskers as the strings "Infinity" and
// "-Infinity", and the empty lists as [].
func TestViolinEmptyCategoryJSON(t *testing.T) {
	row := ClinicalViolinPlotRowData{
		Category:         "26-30",
		CurveData:        []float64{},
		IndividualPoints: []ClinicalViolinPlotIndividualPoint{},
		BoxData: clampWhiskers(ClinicalViolinPlotBoxData{
			WhiskerLower: jacksonDouble(math.Inf(1)), WhiskerUpper: jacksonDouble(math.Inf(-1)),
		}, math.Inf(1), math.Inf(-1)),
	}
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"category":"26-30","numSamples":0,"curveData":[],"boxData":{"whiskerLower":"Infinity","whiskerUpper":"-Infinity","median":0,"q1":0,"q3":0},"individualPoints":[]}`
	if string(b) != want {
		t.Errorf("got %s\nwant %s", b, want)
	}
	b, err = json.Marshal(ClinicalViolinPlotData{Rows: []ClinicalViolinPlotRowData{row}, AxisStart: jacksonDouble(math.Inf(1)), AxisEnd: jacksonDouble(math.Inf(-1))})
	if err != nil || !strings.Contains(string(b), `"axisStart":"Infinity","axisEnd":"-Infinity"`) {
		t.Errorf("axis: %s, %v", b, err)
	}
}

// TestJavaNumber checks the numbers the violin service accepts.
func TestJavaNumber(t *testing.T) {
	for s, want := range map[string]bool{
		"12": true, "1e5": true, "1.": true, ".5": true, "-3.5": true, "017": true, "2d": true, "1.5f": true,
		"Inf": false, "NaN": false, "Infinity": false, "0x1A": false, "5L": false, "26-30": false, "": false, " 1": false, "1_0": false,
	} {
		if _, ok := javaNumber(s); ok != want {
			t.Errorf("javaNumber(%q) = %v, want %v", s, ok, want)
		}
	}
}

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
