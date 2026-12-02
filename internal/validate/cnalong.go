package validate

import (
	"fmt"
	"sort"
	"strings"
)

// geneOf reads a line's Hugo_Symbol and Entrez_Gene_Id (unstripped, nil
// when absent or empty) and identifies the gene, as the long-format CNA
// and driver annotation files do.
func geneOf(f *base, fields [][]byte) (gene string, ok bool, hugo *string) {
	var entrez *string
	if v, has := value(f, fields, "Entrez_Gene_Id"); has && v != "" {
		entrez = &v
	}
	if v, has := value(f, fields, "Hugo_Symbol"); has && v != "" {
		hugo = &v
	}
	gene, ok = f.v.checkGene(f.atLine(), hugo, entrez)
	return gene, ok, hugo
}

func needGeneColumn(f *base, cols []string) int {
	if !contains(cols, "Hugo_Symbol") && !contains(cols, "Entrez_Gene_Id") {
		f.log().error(f.atLine(), "Hugo_Symbol or Entrez_Gene_Id column needs to be present in the file.")
		return 1
	}
	return 0
}

type cnaEntry struct {
	hugo *string
	line int
}

// cnaLong is CNADiscreteLongValidator: discrete CNA in long format, one
// gene and sample per line.
type cnaLong struct {
	*base
	drivers *drivers
	entries map[string]map[string]cnaEntry
}

func newCNALong(v *validator, m *meta) *cnaLong {
	f := newBase(v, m)
	f.required = []string{"Sample_Id", "Value"}
	f.requireOrder = false
	f.allowBlanks = true
	return &cnaLong{base: f, drivers: newDrivers(f), entries: map[string]map[string]cnaEntry{}}
}

func (c *cnaLong) header(cols []string) int {
	n := c.baseHeader(cols)
	n += namespacesHeader(c.base, cols)
	n += c.drivers.header(cols)
	return n + needGeneColumn(c.base, cols)
}

func (c *cnaLong) line(fields [][]byte) {
	c.baseLine(fields)
	c.drivers.line(fields)
	at := c.atLine()
	si := indexOf(c.cols, "Sample_Id")
	sample, _ := value(c.base, fields, "Sample_Id")
	c.v.checkSampleID(at, sample, si+1)

	gene, ok, hugo := geneOf(c.base, fields)
	if ok {
		bySample := c.entries[sample]
		if bySample == nil {
			bySample = map[string]cnaEntry{}
			c.entries[sample] = bySample
		}
		prev, dup := bySample[gene]
		switch {
		case !dup:
			bySample[gene] = cnaEntry{hugo: hugo, line: c.lineNo}
		case hugo != nil && prev.hugo != nil && *prev.hugo == *hugo:
			c.log().error(at.because(fmt.Sprintf("Sample Id: %s, Hugo Symbol: %s, Entrez Gene Id: %s (already defined on line %d)", sample, *hugo, gene, prev.line)), "Duplicated gene found within the same sample.")
		case hugo != nil && prev.hugo != nil:
			c.log().error(at.because(fmt.Sprintf("Sample Id: %s, Entrez Gene Id: %s, Hugo Symbol: %s (already defined on line %d, with Hugo Symbol: %s)", sample, gene, *hugo, prev.line, *prev.hugo)), "Two different Hugo Symbols that map to the same Entrez Gene Id found within the same sample.")
		case hugo != nil || prev.hugo != nil:
			h := prev.hugo
			if hugo != nil {
				h = hugo
			}
			c.log().error(at.because(fmt.Sprintf("Sample Id: %s, Hugo Symbol: %s, Entrez Gene Id: %s (already defined on line %d)", sample, *h, gene, prev.line)), "A Hugo Symbol that maps to an already existing Entrez Gene Id found within the same sample.")
		default:
			c.log().error(at.because(fmt.Sprintf("Sample Id: %s, Entrez Gene Id: %s (already defined on line %d)", sample, gene, prev.line)), "Duplicated Entrez Gene Id found within the same sample.")
		}
	}

	v, _ := value(c.base, fields, "Value")
	switch strip(v) {
	case "-2", "-1.5", "-1", "0", "1", "2", "NA":
	default:
		c.log().error(at.colAt(indexOf(c.cols, "Value")).because(v), "Invalid CNA value: possible values are [%s]", strings.Join(discreteCNAValues, ", "))
	}
}

// pdAnnotations is CNADiscretePDAAnnotationsValidator: the driver
// annotations of a discrete CNA file, checked after it.
type pdAnnotations struct {
	*base
	drivers  *drivers
	cnaGenes map[string]int // the genes of the CNA file
	genes    map[string]bool
}

func newPDAnnotations(v *validator, m *meta, cnaGenes map[string]int) *pdAnnotations {
	pm := &meta{path: m.path, keys: m.keys, values: map[string]string{}, typ: m.typ}
	for k, x := range m.values {
		pm.values[k] = x
	}
	pm.values["data_filename"] = m.values["pd_annotations_filename"]
	f := newBase(v, pm)
	f.required = []string{"SAMPLE_ID"}
	f.requireOrder = false
	f.allowBlanks = true
	return &pdAnnotations{base: f, drivers: newDrivers(f), cnaGenes: cnaGenes, genes: map[string]bool{}}
}

func (p *pdAnnotations) header(cols []string) int {
	n := p.baseHeader(cols)
	n += p.drivers.header(cols)
	return n + needGeneColumn(p.base, cols)
}

func (p *pdAnnotations) line(fields [][]byte) {
	p.baseLine(fields)
	p.drivers.line(fields)
	sample, _ := value(p.base, fields, "SAMPLE_ID")
	p.v.checkSampleID(p.atLine(), sample, indexOf(p.cols, "SAMPLE_ID")+1)
	if gene, ok, _ := geneOf(p.base, fields); ok {
		p.genes[gene] = true
	}
}

func (p *pdAnnotations) complete() {
	var extra []string
	for g := range p.genes {
		if _, ok := p.cnaGenes[g]; !ok {
			extra = append(extra, g)
		}
	}
	if len(extra) > 0 {
		// validateData.py lists them in its set's order, which varies
		// from run to run; they are sorted here.
		sort.Strings(extra)
		p.log().error(p.at, "Following Entrez_Gene_Id are present in pd annotation file, but not in CNA data [%s]", strings.Join(extra, ", "))
	}
	p.baseComplete()
}
