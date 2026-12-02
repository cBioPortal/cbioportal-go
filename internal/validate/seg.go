package validate

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// chromosomeSizesJSON is cbioportal-core's chromosome_sizes.json: the
// length of each chromosome per reference genome, in the order
// validateData.py lists them.
//
//go:embed chromosome_sizes.json
var chromosomeSizesJSON []byte

type chromosomes struct {
	names  []string
	length map[string]int64
}

var chromosomeSizes = sync.OnceValue(func() map[string]*chromosomes {
	out := map[string]*chromosomes{}
	dec := json.NewDecoder(bytes.NewReader(chromosomeSizesJSON))
	dec.UseNumber()
	tok := func() json.Token {
		t, err := dec.Token()
		if err != nil {
			panic(err)
		}
		return t
	}
	tok() // {
	for dec.More() {
		genome := tok().(string)
		c := &chromosomes{length: map[string]int64{}}
		tok() // {
		for dec.More() {
			name := tok().(string)
			n, err := tok().(json.Number).Int64()
			if err != nil {
				panic(err)
			}
			c.names = append(c.names, name)
			c.length[name] = n
		}
		tok() // }
		out[genome] = c
	}
	return out
})

// genome returns the chromosomes of a reference genome, nil when it is not
// known.
func genome(name string) *chromosomes { return chromosomeSizes()[name] }

// seg is SegValidator: segmented copy number files.
type seg struct {
	*base
	chrom *chromosomes
}

func newSeg(v *validator, m *meta) *seg {
	f := newBase(v, m)
	f.required = []string{"ID", "chrom", "loc.start", "loc.end", "num.mark", "seg.mean"}
	s := &seg{base: f}
	if g := genome(m.values["reference_genome_id"]); g != nil {
		c := &chromosomes{names: append([]string(nil), g.names...), length: map[string]int64{}}
		for k, n := range g.length {
			c.length[k] = n
		}
		c.names = append(c.names, "23", "24")
		c.length["23"], c.length["24"] = g.length["X"], g.length["Y"]
		s.chrom = c
	}
	return s
}

// segPosition parses loc.start or loc.end: an integer, or one written in
// scientific notation with "e+". The text is the value as
// validateData.py reports it.
func segPosition(v string) (n int64, text string, ok bool) {
	if strings.Contains(v, "e+") {
		f, ok := pyFloat(strings.ReplaceAll(v, "e+", "e"))
		if !ok {
			return 0, v, false
		}
		if !isInteger(f) {
			return 0, pyFloatStr(f), false
		}
		return int64(f), pyFloatStr(f), true
	}
	neg, digits, ok := pyInt(v)
	if !ok {
		return 0, v, false
	}
	n, big := intValue(neg, digits)
	if big {
		if neg {
			return -1 << 63, v, true
		}
		return 1<<63 - 1, v, true
	}
	return n, v, true
}

func (s *seg) line(fields [][]byte) {
	s.baseLine(fields)
	at := s.atLine()
	chrom := ""
	var start, end int64
	hasStart, hasEnd := false, false
	for i, col := range s.cols {
		if i >= len(fields) {
			break
		}
		v := strip(string(fields[i]))
		a := at.colAt(i + 1)
		switch col {
		case "ID":
			s.v.checkSampleID(at, v, i+1)
		case "chrom":
			if s.chrom == nil {
				continue
			}
			if _, ok := s.chrom.length[v]; ok {
				chrom = v
			} else {
				s.log().error(a.because(v), "Unknown chromosome, must be one of (%s)", strings.Join(s.chrom.names, "|"))
			}
		case "loc.start", "loc.end":
			n, text, ok := segPosition(v)
			if !ok {
				s.log().error(a.because(text), "Genomic position is not an integer")
				continue
			}
			if n < 0 || (chrom != "" && n > s.chrom.length[chrom]) {
				if chrom != "" {
					s.log().error(a.because(text), "Genomic position beyond end of chromosome (chr%s:0-%d)", chrom, s.chrom.length[chrom])
				}
				continue
			}
			if col == "loc.start" {
				start, hasStart = n, true
			} else {
				end, hasEnd = n, true
			}
		case "num.mark":
			if _, _, ok := pyInt(v); !ok {
				if _, isF := pyFloat(v); !(strings.Contains(v, "e+") && isF) {
					s.log().error(a.because(v), "Number of probes is not an integer")
				}
			}
		case "seg.mean":
			if _, ok := pyFloat(v); !ok {
				s.log().error(a.because(v), "Mean segment copy number is not a number")
			}
		}
	}
	if hasStart && hasEnd {
		cause := at.because(fmt.Sprintf("%d-%d", start, end))
		switch {
		case start == end:
			s.log().warning(cause, "Segment is zero bases wide and will not be loaded")
		case start > end:
			s.log().error(cause, "Start position of segment is greater than end position")
		}
	}
}
