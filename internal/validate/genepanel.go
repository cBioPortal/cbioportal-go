package validate

import "fmt"

// genePanelMatrix is GenePanelMatrixValidator: the gene panel each sample
// was profiled with, per profile.
type genePanelMatrix struct {
	*base
	mutationCol int // the mutation profile's column, -1 when there is none
	lineOf      map[string]int
}

func newGenePanelMatrix(v *validator, m *meta) *genePanelMatrix {
	f := newBase(v, m)
	f.required = []string{"SAMPLE_ID"}
	return &genePanelMatrix{base: f, mutationCol: -1, lineOf: map[string]int{}}
}

func (g *genePanelMatrix) header(cols []string) int {
	n := g.baseHeader(cols)
	mutationID := ""
	var withPanel []string
	for _, m := range g.v.profiles {
		id := m.values["stable_id"]
		if m.values["genetic_alteration_type"] == "MUTATION_EXTENDED" && m.values["datatype"] == "MAF" && contains(cols, id) {
			mutationID = id
			g.mutationCol = indexOf(cols, id)
		}
		if m.has("gene_panel") {
			withPanel = append(withPanel, id)
		}
	}
	for _, c := range cols {
		if c == "SAMPLE_ID" {
			continue
		}
		if _, ok := g.v.profileByID[c]; !ok {
			g.log().error(g.at.because(c), "Stable ID not found in study meta files")
			n++
		}
		if c == mutationID {
			continue
		}
		if contains(withPanel, c) {
			g.log().error(g.atLine().because(c), "The meta file for this genetic profile contains a property for gene panel. This functionality is mutually exclusive with including a column for this genetic profile in the gene panel matrix. Please remove either the property in the meta file or the column in gene the panel matrix file")
		} else {
			g.log().info(g.atLine().because(c), "This column can be replaced by a 'gene_panel' property in the respective meta file")
		}
	}
	return n
}

func (g *genePanelMatrix) line(fields [][]byte) {
	g.baseLine(fields)
	si := indexOf(g.cols, "SAMPLE_ID")
	if si >= len(fields) {
		return
	}
	data := fieldStrings(fields)
	sample := data[si]
	data = append(data[:si:si], data[si+1:]...)
	if prev, dup := g.lineOf[sample]; dup {
		g.log().error(g.atLine().because(fmt.Sprintf("%s (already defined on line %d)", sample, prev)), "Duplicated Sample ID.")
	} else {
		g.lineOf[sample] = g.lineNo
		g.v.checkSampleID(g.atLine(), sample, si)
		if g.mutationCol >= 0 && g.mutationCol-1 < len(data) && g.mutationCol-1 >= 0 {
			panel := data[g.mutationCol-1]
			if g.v.samplePanels == nil {
				g.v.samplePanels = map[string]string{}
			}
			g.v.samplePanels[sample] = panel
			if panel != "NA" && g.v.sequenced != nil && !g.v.sequenced[sample] {
				g.log().error(g.atLine().because(sample), "Sample ID has mutation gene panel, but is not in the sequenced case list")
			}
		}
	}
	if g.v.portal.genePanels != nil {
		for _, id := range data {
			switch id {
			case "NA", "WGS", "WXS", "WXS/WGS":
				continue
			}
			if !g.v.portal.genePanels[id] {
				g.log().error(g.atLine().because(id), "Gene panel ID is not in database. Please import this gene panel before loading study data.")
			}
		}
	}
}

// newMutSig is MutationSignificanceValidator: only the checks every data
// file gets, with blank cells allowed.
func newMutSig(v *validator, m *meta) *base {
	f := newBase(v, m)
	f.allowBlanks = true
	return f
}
