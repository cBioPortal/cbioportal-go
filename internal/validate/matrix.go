package validate

import (
	"math"
	"regexp"
	"strings"
)

// The matrix files: one row per gene (or generic assay entity), one column
// per sample. validateData.py's FeaturewiseFileValidator and its
// subclasses.

var invalidIDChars = regexp.MustCompile(`[^A-Za-z0-9._()\[\]',+\-:;]`)

type featurewise struct {
	*base
	optional     []string
	nonsample    []string
	sampleIDs    []string
	featureLines map[string]int

	parseFeature func(vals [][]byte) (string, bool)
	checkValue   func(value []byte, col int)
	checkID      func() int
	extraHeader  func() int
}

func newFeaturewise(v *validator, m *meta) *featurewise {
	f := &featurewise{base: newBase(v, m), featureLines: map[string]int{}}
	f.requireOrder = false
	return f
}

func (f *featurewise) header(cols []string) int {
	n := f.baseHeader(cols)
	known := append(append([]string{}, f.required...), f.optional...)
	for _, c := range f.cols {
		if !contains(known, c) {
			break
		}
		f.nonsample = append(f.nonsample, c)
	}
	if len(f.cols[len(f.nonsample):]) == 0 {
		f.log().error(f.atLine(), "No sample columns found")
		n++
	}
	f.sampleIDs = f.cols[len(f.nonsample):]
	if f.checkID != nil {
		n += f.checkID()
	}
	if f.extraHeader != nil {
		n += f.extraHeader()
	}
	return n
}

func (f *featurewise) line(fields [][]byte) {
	f.baseLine(fields)
	k := min(len(f.nonsample), len(fields))
	id, ok := f.parseFeature(fields[:k])
	if !ok {
		return
	}
	if prev, dup := f.featureLines[id]; dup {
		f.log().warning(f.atLine().because(id+" (already defined on line "+itoa(prev)+")"),
			"Duplicate line for a previously listed feature/gene, this line will be ignored.")
		return
	}
	f.featureLines[id] = f.lineNo
	for i := len(f.nonsample); i < len(fields); i++ {
		f.checkValue(fields[i], i)
	}
}

// samplesInClinical is checkIdInSamples: every sample column must be a
// sample of the clinical file, without spaces.
func (f *featurewise) samplesInClinical() int {
	n := 0
	for i, id := range f.sampleIDs {
		if !f.v.checkSampleID(f.atLine(), id, len(f.nonsample)+i+1) {
			n++
		}
		if strings.Contains(id, " ") {
			f.log().error(f.atLine().because(id), "White space in SAMPLE_ID is not supported")
			n++
		}
	}
	return n
}

func (v *validator) checkSampleID(a at, id string, col int) bool {
	if v.definedSampleIDs != nil && !v.definedSampleIDs[id] {
		v.log.error(a.colAt(col).because(id), "Sample ID not defined in clinical file")
		return false
	}
	return true
}

func (v *validator) checkPatientID(a at, id string, col int) bool {
	if v.patientsWithSamples != nil && !v.patientsWithSamples[id] {
		v.log.error(a.colAt(col).because(id), "Patient ID not defined in clinical file")
		return false
	}
	return true
}

// newGenewise is GenewiseFileValidator: rows identified by Hugo_Symbol
// and/or Entrez_Gene_Id. cna adds the Cytoband column and reads only the
// part of a symbol before "|".
func newGenewise(v *validator, m *meta, cna bool) *featurewise {
	f := newFeaturewise(v, m)
	f.optional = []string{"Hugo_Symbol", "Entrez_Gene_Id"}
	if cna {
		f.optional = []string{"Cytoband", "Hugo_Symbol", "Entrez_Gene_Id"}
	}
	f.allowBlanks = true
	f.checkID = f.samplesInClinical
	f.extraHeader = func() int {
		switch {
		case contains(f.sampleIDs, "Hugo_Symbol") || contains(f.sampleIDs, "Entrez_Gene_Id"):
			f.log().error(f.atLine(), "Hugo_Symbol or Entrez_Gene_Id need to be placed before the sample ID columns of the file.")
			return 1
		case !contains(f.nonsample, "Hugo_Symbol") && !contains(f.nonsample, "Entrez_Gene_Id"):
			f.log().error(f.atLine(), "At least one of the columns Hugo_Symbol or Entrez_Gene_Id needs to be present.")
			return 1
		case !contains(f.nonsample, "Entrez_Gene_Id"):
			f.log().warning(f.atLine(), "The recommended column Entrez_Gene_Id was not found. Using Hugo_Symbol for all gene parsing.")
		}
		return 0
	}
	f.parseFeature = func(vals [][]byte) (string, bool) {
		var symbol, entrez *string
		get := func(name string) *string {
			i := indexOf(f.nonsample, name)
			if i < 0 {
				return nil
			}
			s := ""
			if i < len(vals) {
				s = strip(string(vals[i]))
			}
			if s == "" {
				return nil
			}
			return &s
		}
		symbol, entrez = get("Hugo_Symbol"), get("Entrez_Gene_Id")
		if cna && symbol != nil {
			if i := strings.IndexByte(*symbol, '|'); i >= 0 {
				s := (*symbol)[:i]
				symbol = &s
			}
		}
		return f.v.checkGene(f.atLine(), symbol, entrez)
	}
	return f
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

// newContinuous is ContinuousValuesValidator (expression, methylation)
// and, with cna, CNAContinuousValuesValidator (log2 and linear CNA).
func newContinuous(v *validator, m *meta, cna bool) *featurewise {
	f := newGenewise(v, m, cna)
	f.checkValue = func(value []byte, col int) {
		s := value
		if isASCII(s) {
			s = stripASCII(s)
		} else {
			s = []byte(strip(string(s)))
		}
		if string(s) == "NA" || isFloat(s) {
			return
		}
		f.log().error(f.atLine().colAt(col+1).because(string(value)), "Value is neither a real number nor NA")
	}
	return f
}

var discreteCNAValues = []string{"-2", "-1.5", "-1", "0", "1", "2", "NA"}

// newDiscreteCNA is CNADiscreteValidator.
func newDiscreteCNA(v *validator, m *meta) *featurewise {
	f := newGenewise(v, m, true)
	f.checkValue = func(value []byte, col int) {
		s := value
		if isASCII(s) {
			s = stripASCII(s)
		} else {
			s = []byte(strip(string(s)))
		}
		switch string(s) {
		case "-2", "-1.5", "-1", "0", "1", "2", "NA":
			return
		}
		f.log().error(f.atLine().colAt(col+1).because(string(value)), "Invalid CNA value: possible values are [%s]", strings.Join(discreteCNAValues, ", "))
	}
	return f
}

// newGenericAssay is GenericAssayWiseFileValidator: rows identified by
// ENTITY_STABLE_ID, followed by the columns the meta file lists in
// generic_entity_meta_properties.
func newGenericAssay(v *validator, m *meta) *featurewise {
	f := newFeaturewise(v, m)
	f.required = []string{"ENTITY_STABLE_ID"}
	for p := range strings.SplitSeq(m.values["generic_entity_meta_properties"], ",") {
		f.required = append(f.required, strip(p))
	}
	f.uniqueCols = []string{"ENTITY_STABLE_ID"}
	f.allowBlanks = true
	patientLevel := strings.ToLower(strip(m.values["patient_level"])) == "true"
	f.checkID = func() int {
		n := 0
		for i, id := range f.sampleIDs {
			col := len(f.nonsample) + i + 1
			switch {
			case strings.Contains(id, " "):
				f.log().error(f.atLine().colAt(col).because(id), "White space in id is not supported")
				n++
			case patientLevel:
				if !f.v.checkPatientID(f.atLine(), id, col) {
					n++
				}
			default:
				if !f.v.checkSampleID(f.atLine(), id, col) {
					n++
				}
			}
		}
		return n
	}
	f.parseFeature = func(vals [][]byte) (string, bool) {
		value := ""
		if len(vals) > 0 {
			value = strip(string(vals[0]))
		}
		if invalidIDChars.MatchString(value) {
			f.log().error(f.atLine().because("id was`"+value+"` and only alpha-numeric, _, . and - are allowed."), "Feature id contains one or more illegal characters")
		}
		return value, true
	}
	return f
}

func newGenericAssayContinuous(v *validator, m *meta) *featurewise {
	f := newGenericAssay(v, m)
	f.checkValue = func(value []byte, col int) {
		if plainDecimal(value) {
			return
		}
		raw := string(value)
		s := strip(raw)
		trunc := strings.HasPrefix(s, ">") || strings.HasPrefix(s, "<")
		if trunc {
			s = s[1:]
			s = strings.TrimLeftFunc(s, isSpace)
		}
		if s == "NA" || s == "" {
			return
		}
		a := f.atLine().colAt(col + 1).because(raw)
		x, ok := pyFloat(s)
		switch {
		case !ok:
			f.log().error(a, "Value cannot be interpreted as a floating point number and is not valid value.")
		case math.IsNaN(x):
			f.log().error(a, "Value is NaN, therefore, not a valid value.")
		case math.IsInf(x, 0):
			f.log().error(a, "Value is infinite and, therefore, not a valid value.")
		case isInteger(x) && !trunc:
			f.log().warning(a, "Value has no decimals and may represent an invalid value.")
		}
	}
	return f
}

// plainDecimal reports whether a value is "NA", empty, or an ASCII
// decimal number with a non-zero digit after its point: the values that
// pass the generic assay check without a message. Others take the full
// check.
func plainDecimal(b []byte) bool {
	b = stripASCII(b)
	if len(b) == 0 {
		return isASCII(b)
	}
	if len(b) == 2 && b[0] == 'N' && b[1] == 'A' {
		return true
	}
	i := 0
	if b[0] == '+' || b[0] == '-' || b[0] == '>' || b[0] == '<' {
		i++
	}
	if i < len(b) && (b[i] == '+' || b[i] == '-') {
		return false // leave signs after a truncation symbol to the full check
	}
	digits := 0
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
		digits++
	}
	if i == len(b) || b[i] != '.' {
		return false
	}
	i++
	nonZero := false
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		nonZero = nonZero || b[i] != '0'
		i++
		digits++
	}
	return i == len(b) && digits > 0 && nonZero
}

var genericAssayBinaryValues = []string{"yes", "no", "true", "false", "NA"}

func newGenericAssayBinary(v *validator, m *meta) *featurewise {
	f := newGenericAssay(v, m)
	f.checkValue = func(value []byte, col int) {
		s := strip(string(value))
		if s == "NA" || s == "" || contains(genericAssayBinaryValues, s) {
			return
		}
		f.log().error(f.atLine().colAt(col+1).because(string(value)), "Invalid generic assay binary value: possible values are [%s]", strings.Join(genericAssayBinaryValues, ", "))
	}
	return f
}

var categoricalValuesByType = map[string][]string{"ARMLEVEL_CNA": {"Gain", "Loss", "Unchanged"}}

func newGenericAssayCategorical(v *validator, m *meta) *featurewise {
	f := newGenericAssay(v, m)
	allowed := categoricalValuesByType[strings.ToUpper(strip(m.values["generic_assay_type"]))]
	f.checkValue = func(value []byte, col int) {
		if allowed == nil {
			return
		}
		s := strip(string(value))
		if s == "NA" || s == "" || contains(allowed, s) {
			return
		}
		f.log().error(f.atLine().colAt(col+1).because(string(value)), "Invalid generic assay categorical value: possible values are [%s]", strings.Join(allowed, ", "))
	}
	return f
}

// checkGene is checkGeneIdentification: it resolves a gene symbol and/or
// Entrez id to an Entrez id (or, without the portal's genes, to the id or
// symbol given), logging what cannot be resolved. ok is false when no gene
// could be identified.
func (v *validator) checkGene(a at, symbol, entrez *string) (string, bool) {
	return v.checkGeneAs(a, symbol, entrez, false)
}

// checkGeneAs is checkGene; sv leaves out the error for a gene with
// neither id, as structural variant sites may have none.
func (v *validator) checkGeneAs(a at, symbol, entrez *string, sv bool) (string, bool) {
	p := v.portal
	if symbol != nil {
		up := strings.ToUpper(*symbol)
		symbol = &up
		if p.species == "human" && up != "" && up[0] >= '0' && up[0] <= '9' {
			if p.genesKnown() {
				if _, h := p.HugoEntrez[up]; !h {
					if _, al := p.AliasEntrez[up]; !al {
						v.log.warning(a.because(up), "Hugo Symbol is not in gene or alias table and starts with a number. This can be caused by unintentional gene conversion in Excel.")
					}
				}
			} else {
				v.log.warning(a.because(up), "Hugo Symbol should not start with a number.")
			}
		}
	}
	var entrezInt int64
	var entrezBig bool
	if entrez != nil {
		neg, digits, ok := pyInt(*entrez)
		if !ok {
			v.log.warning(a.because(*entrez), "Entrez gene id is not an integer. This record will not be loaded.")
			return "", false
		}
		if neg || digits == "0" {
			v.log.error(a.because(*entrez), "Entrez gene id is non-positive.")
			return "", false
		}
		entrezInt, entrezBig = intValue(false, digits)
	}
	if entrez == nil && symbol == nil {
		if !sv {
			v.log.error(a, "No Entrez gene id or gene symbol provided for gene.")
		}
		return "", false
	}
	if !p.genesKnown() {
		if entrez != nil {
			return *entrez, true
		}
		return *symbol, true
	}
	if entrez != nil {
		if entrezBig || !p.entrez[entrezInt] {
			v.log.warning(a.because(*entrez), "Entrez gene id not known to the cBioPortal instance. This record will not be loaded. Might be new or deprecated Entrez gene id.")
			return "", false
		}
		if symbol != nil {
			h, inHugo := p.HugoEntrez[*symbol]
			al, inAlias := p.AliasEntrez[*symbol]
			switch {
			case !inHugo && !inAlias:
				v.log.warning(a.because(*symbol), "Entrez gene id exists, but gene symbol specified is not known to the cBioPortal instance. The gene symbol will be ignored. Might be wrong mapping, new or deprecated gene symbol.")
			case !containsInt(h, entrezInt) && !containsInt(al, entrezInt):
				v.log.warning(a.because("("+*symbol+", "+*entrez+")"), "Entrez gene id and gene symbol do not match. The gene symbol will be ignored. Might be wrong mapping or recycled gene symbol.")
			}
		}
		return *entrez, true
	}
	hugo := p.HugoEntrez[*symbol]
	alias := p.AliasEntrez[*symbol]
	switch {
	case len(hugo) == 1:
		// validateData.py compares the alias ids with the id found as
		// text, so an alias id given as a number always counts as another
		// gene; one given as text counts when it differs.
		other := false
		found := itoa64(hugo[0])
		for i := range alias {
			if t := p.aliasText[*symbol]; i >= len(t) || t[i] == "" || t[i] != found {
				other = true
			}
		}
		if other {
			v.log.warning(a.because(*symbol), "Gene symbol maps to a single Entrez gene id, but is also associated to other genes as an alias. The system will assume the official gene symbol to be the intended one.")
		}
		return itoa64(hugo[0]), true
	case len(hugo) > 1:
		ids := make([]string, len(hugo))
		for i, id := range hugo {
			ids[i] = itoa64(id)
		}
		v.log.error(a.because(*symbol), "Gene symbol maps to multiple Entrez gene ids (%s), please specify which one you mean.", strings.Join(ids, "/"))
		return "", false
	case len(alias) == 1:
		return itoa64(alias[0]), true
	case len(alias) > 1:
		ids := make([]string, len(alias))
		for i, id := range alias {
			ids[i] = itoa64(id)
		}
		v.log.warning(a.because(*symbol), "Gene alias maps to multiple Entrez gene ids (%s), please specify which one you mean or choose a non-ambiguous symbol.", strings.Join(ids, "/"))
		return "", false
	}
	v.log.warning(a.because(*symbol), "Gene symbol not known to the cBioPortal instance. This record will not be loaded.")
	return "", false
}

func containsInt(list []int64, x int64) bool {
	for _, v := range list {
		if v == x {
			return true
		}
	}
	return false
}

func itoa64(n int64) string { return itoa(int(n)) }
