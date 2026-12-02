package validate

import (
	"fmt"
	"sort"
	"strings"
)

var (
	svUniqueColumns = []string{"Sample_Id", "Site1_Hugo_Symbol", "Site1_Entrez_Gene_Id", "Site1_Chromosome",
		"Site1_Position", "Site1_Region_Number", "Site1_Ensembl_Transcript_Id", "Site2_Hugo_Symbol",
		"Site2_Entrez_Gene_Id", "Site2_Chromosome", "Site2_Position", "Site2_Region_Number",
		"Site2_Ensembl_Transcript_Id", "Event_Info"}
	svOtherGenomicColumns = []string{"Site1_Region", "Site2_Region", "Site1_Contig", "Site2_Contig"}
)

// structuralVariants is StructuralVariantValidator.
type structuralVariants struct {
	*base
	unique    []string
	entries   map[string]int
	ncbiBuild *string
}

func newStructuralVariants(v *validator, m *meta) *structuralVariants {
	f := newBase(v, m)
	f.required = []string{"Sample_Id", "SV_Status"}
	f.requireOrder = false
	f.allowBlanks = true
	return &structuralVariants{base: f, entries: map[string]int{}}
}

func (s *structuralVariants) header(cols []string) int {
	n := s.baseHeader(cols)
	n += namespacesHeader(s.base, cols)
	if !contains(cols, "Site1_Hugo_Symbol") && !contains(cols, "Site1_Entrez_Gene_Id") {
		s.log().error(s.atLine(), "Structural variant event requires Site1_Entrez_Gene_Id and/or Site1_Hugo_Symbol column")
		n++
	}
	if !contains(cols, "Site2_Hugo_Symbol") && !contains(cols, "Site2_Entrez_Gene_Id") {
		s.log().error(s.atLine(), "Structural variant event requires Site2_Entrez_Gene_Id and/or Site2_Hugo_Symbol column")
		n++
	}
	var missing []string
	for _, c := range svUniqueColumns {
		if contains(cols, c) {
			s.unique = append(s.unique, c)
		} else {
			missing = append(missing, c)
		}
	}
	for _, c := range svOtherGenomicColumns {
		if !contains(cols, c) {
			missing = append(missing, c)
		}
	}
	if len(missing) > 1 {
		sort.Strings(missing)
		s.log().warning(s.atLine(), "Missing genomic information. Consider adding the fields: [%s]", strings.Join(missing, ", "))
	}
	return n
}

// present is checkPresenceValue: the stripped value, nil when the column
// is absent or the value is empty, NA, Unknown or 0.
func (s *structuralVariants) present(fields [][]byte, col string) *string {
	v, ok := value(s.base, fields, col)
	if !ok {
		return nil
	}
	v = strip(v)
	switch v {
	case "", "NA", "Unknown", "0":
		return nil
	}
	return &v
}

func (s *structuralVariants) line(fields [][]byte) {
	s.baseLine(fields)
	at := s.atLine()

	status := s.present(fields, "SV_Status")
	switch {
	case status == nil:
		s.log().warning(at, "No value in SV_Status, assuming the variant is SOMATIC")
	case strings.ToLower(*status) == "germline":
		s.log().warning(at.because(*status), "GERMLINE variant identified from the SV_Status value. If this variant is not meant for public release, please remove it.")
	case strings.ToLower(*status) != "somatic":
		s.log().error(at.because(*status), "Invalid SV_Status value: possible values are [SOMATIC, GERMLINE]")
	}

	if contains(s.cols, "NCBI_Build") {
		build := s.present(fields, "NCBI_Build")
		if build == nil {
			s.log().warning(at, "No value in NCBI_Build")
		} else {
			if l := strings.ToLower(*build); l != "grch37" && l != "grch38" {
				s.log().error(at.because(*build), "Only GRCh37 and GRCh38 are supported")
			}
			if s.ncbiBuild == nil {
				s.ncbiBuild = build
			} else if *s.ncbiBuild != *build {
				s.log().error(at.because(*s.ncbiBuild+" and "+*build), "Multiple values in NCBI_Build found, this is not supported")
			}
		}
	} else {
		s.log().warning(at, "No column NCBI_Build, assuming GRCh37 is the assembly")
	}

	col := indexOf(s.cols, "Sample_Id") + 1
	if sample := s.present(fields, "Sample_Id"); sample != nil {
		s.v.checkSampleID(at, *sample, col)
	} else if s.v.definedSampleIDs != nil {
		s.log().error(at.colAt(col).becauseNone(), "Sample ID not defined in clinical file")
	}

	h1, e1 := s.present(fields, "Site1_Hugo_Symbol"), s.present(fields, "Site1_Entrez_Gene_Id")
	_, ok1 := s.v.checkGeneAs(at, h1, e1, true)
	h2, e2 := s.present(fields, "Site2_Hugo_Symbol"), s.present(fields, "Site2_Entrez_Gene_Id")
	_, ok2 := s.v.checkGeneAs(at, h2, e2, true)
	switch {
	case !ok1 && !ok2:
		var unknown *string
		for _, x := range []*string{h1, e1, h2, e2} {
			if x != nil {
				unknown = x
				break
			}
		}
		if unknown != nil {
			s.log().warning(at.because(*unknown), "All Entrez Gene Ids and Gene Symbols provided for site 1 and site 2 are not known to the cBioPortal instance. This record will not be loaded.;")
		} else {
			s.log().error(at, "No Entrez gene id or gene symbol provided for site 1 and site 2")
		}
	case !ok1:
		s.log().info(at, "No Entrez gene id or gene symbol provided for site 1. Assuming either the intragenic, deletion, duplication, translocation or inversion variant")
	case !ok2:
		s.log().info(at, "No Entrez gene id or gene symbol provided for site 2. Assuming either the intragenic, deletion, duplication, translocation or inversion variant")
	}

	vals := make([]string, len(s.unique))
	for i, c := range s.unique {
		vals[i], _ = value(s.base, fields, c)
	}
	entry := strings.Join(vals, "\t")
	if prev, dup := s.entries[entry]; dup {
		s.log().error(at.because(fmt.Sprintf("%s (already defined on line %d)", entry, prev)), "Duplicate entry in structural variant data")
	} else {
		s.entries[entry] = s.lineNo
	}
}
