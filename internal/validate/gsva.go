package validate

import "slices"

// gsva is GsvaScoreValidator and GsvaPvalueValidator: a score file and a
// p-value file per gene set and sample, which must list the same gene
// sets and samples.
type gsva struct {
	*featurewise
	ids []string
}

func newGSVA(v *validator, m *meta, pvalues bool) *gsva {
	f := newFeaturewise(v, m)
	f.required = []string{"geneset_id"}
	f.checkID = f.samplesInClinical
	g := &gsva{featurewise: f}
	f.parseFeature = func(vals [][]byte) (string, bool) {
		id := ""
		if len(vals) > 0 {
			id = strip(string(vals[0]))
		}
		switch {
		case id == "":
		case invalidIDChars.MatchString(id):
			f.log().error(f.atLine().because("id was`"+id+"` and only alpha-numeric, _, . and - are allowed."), "Feature id contains one or more illegal characters")
		default:
			if prior := f.v.gsvaFeatures; prior != nil && !contains(prior, id) {
				f.log().error(f.atLine().because(id), "Feature id cannot be found in other data file")
			}
			g.ids = append(g.ids, id)
		}
		return id, true
	}
	f.checkValue = func(value []byte, col int) {
		s, ok := pyFloat(strip(string(value)))
		a := f.atLine().colAt(col + 1).because(string(value))
		switch {
		case !ok:
			// validateData.py stops with an error on such a value.
			f.log().error(a, "Value is not a real number")
		case pvalues && (s <= 0 || s > 1):
			f.log().error(a, "Value is not between 0 and 1, and therefore not a valid p-value")
		case !pvalues && (s < -1 || s > 1):
			f.log().error(a, "Value is not between -1 and 1, and therefore not a valid GSVA score")
		}
	}
	return g
}

func (g *gsva) header(cols []string) int {
	n := g.featurewise.header(cols)
	if prior := g.v.gsvaHeader; prior != nil {
		if !slices.Equal(g.cols, prior) {
			g.log().error(g.atLine(), "Headers from data files are different")
			n++
		}
	} else {
		g.v.gsvaHeader = g.cols
	}
	return n
}

func (g *gsva) complete() {
	if g.v.gsvaFeatures == nil {
		g.v.gsvaFeatures = g.ids
		if g.v.gsvaFeatures == nil {
			g.v.gsvaFeatures = []string{}
		}
	} else if !slices.Equal(g.v.gsvaFeatures, g.ids) {
		g.log().error(g.at, "Gene sets column in score and p-value file are not equal. The same set of gene sets should be used in the score and p-value files for this study. Please ensure that all gene set id's of one file are present in the other gene set data file.")
	}
	g.baseComplete()
}
