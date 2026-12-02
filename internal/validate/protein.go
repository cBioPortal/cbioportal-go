package validate

import "strings"

// newProtein is ProteinLevelValidator: RPPA and mass spectrometry files,
// rows identified by "genes|antibody" in Composite.Element.REF.
func newProtein(v *validator, m *meta) *featurewise {
	f := newFeaturewise(v, m)
	f.required = []string{"Composite.Element.REF"}
	f.allowBlanks = true
	f.checkID = f.samplesInClinical
	f.parseFeature = func(vals [][]byte) (string, bool) {
		raw := ""
		if len(vals) > 0 {
			raw = string(vals[0])
		}
		id := strip(raw)
		a := f.atLine()
		symbols, antibody, ok := strings.Cut(id, "|")
		if !ok {
			f.log().error(a.colAt(1).because(raw), "No pipe symbol in Composite.Element.REF column")
			return "", false
		}
		for s := range strings.SplitSeq(symbols, " ") {
			switch {
			case strip(s) == "NA":
				f.log().warning(a.colAt(1).because(raw), "Gene symbol NA will be ignored, assuming Not Available")
			default:
				s := s
				if _, _, isInt := pyInt(s); isInt {
					f.v.checkGene(a, nil, &s)
				} else {
					f.v.checkGene(a, &s, nil)
				}
			}
		}
		return antibody, true
	}
	f.checkValue = func(value []byte, col int) {
		s := strip(string(value))
		if s == "NA" || isFloat([]byte(s)) {
			return
		}
		f.log().error(f.atLine().colAt(col+1).because(string(value)), "Value is neither a real number nor NA")
	}
	return f
}
