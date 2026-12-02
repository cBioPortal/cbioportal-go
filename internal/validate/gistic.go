package validate

import (
	"fmt"
	"strings"
)

var gisticRequired = []string{"chromosome", "peak_start", "peak_end", "genes_in_region", "amp", "cytoband", "q_value"}

// gisticGenes is GisticGenesValidator: the amplified or deleted regions
// GISTIC found.
type gisticGenes struct {
	*base
	chrom *chromosomes
}

func newGisticGenes(v *validator, m *meta) *gisticGenes {
	f := newBase(v, m)
	f.required = gisticRequired
	f.requireOrder = false
	f.allowBlanks = true
	return &gisticGenes{base: f, chrom: genome(m.values["reference_genome_id"])}
}

func (g *gisticGenes) line(fields [][]byte) {
	g.baseLine(fields)
	at := g.atLine()
	var chrom, cytoChrom, cytoband string
	var start, end int64
	hasStart, hasEnd := false, false
	for i, col := range g.cols {
		v := ""
		if i < len(fields) {
			v = string(fields[i])
		}
		a := at.colAt(i + 1).because(v)
		if contains(gisticRequired, col) && col != "genes_in_region" && strip(v) == "" {
			g.log().error(a, "Empty cell in column '%s'", col)
			continue
		}
		switch col {
		case "chromosome":
			if g.chrom != nil {
				if _, ok := g.chrom.length[v]; ok {
					chrom = v
				} else {
					g.log().error(at.because(v), "Chromosome not found in the genome.")
				}
			}
		case "peak_start", "peak_end":
			neg, digits, ok := pyInt(v)
			if !ok {
				g.log().error(a, "Genomic position is not an integer")
				continue
			}
			n, _ := intValue(neg, digits)
			if col == "peak_start" {
				start, hasStart = n, true
			} else {
				end, hasEnd = n, true
			}
		case "genes_in_region":
			list := strip(v)
			list = strings.TrimSuffix(list, ",")
			if strip(list) == "" {
				g.log().warning(a, "No genes listed in GISTIC copy-number altered region")
				continue
			}
			for s := range strings.SplitSeq(list, ",") {
				s = strip(s)
				s, _, _ = strings.Cut(s, "|")
				g.v.checkGene(at, &s, nil)
			}
		case "amp":
			want, typ := "0", g.meta.values["genetic_alteration_type"]
			if typ == "GISTIC_GENES_AMP" {
				want = "1"
			}
			if v != want {
				g.log().error(a, "'amp' column must be '%s' in files of genetic alteration type '%s'", want, typ)
			}
		case "cytoband":
			k := strings.IndexByte(v, 'p')
			if k < 0 {
				k = strings.IndexByte(v, 'q')
			}
			if k < 0 {
				g.log().error(a, "Cytoband specification contains no 'p' or 'q'")
				continue
			}
			if k == 0 {
				g.log().error(a, "Cytoband specification does not include the chromosome")
				continue
			}
			cytoChrom, cytoband = v[:k], v[k:]
		case "q_value":
			q, ok := pyFloat(v)
			switch {
			case !ok:
				g.log().error(a, "q-value is not a real number")
			case !(0 <= q && q <= 1):
				g.log().error(a, "q-value is not between 0 and 1")
			}
		}
	}
	if hasStart && hasEnd {
		switch {
		case start > end:
			g.log().error(at.because(fmt.Sprintf("%d/%d", start, end)), "Start position of peak is not lower than end position")
		case start == end:
			g.log().warning(at.because(fmt.Sprintf("%d-%d", start, end)), "Peak is 0 bases wide and will not be shown in cBioPortal")
		}
	}
	if cytoChrom != "" && cytoband != "" && chrom != "" && cytoChrom != chrom {
		g.log().error(at.because("("+cytoChrom+cytoband+", "+chrom+")"), "Cytoband and chromosome specifications do not match")
	}
}
