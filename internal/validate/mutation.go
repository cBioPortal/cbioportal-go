package validate

import (
	"regexp"
	"strings"
)

// driverCols are the custom driver annotation columns and the check each
// one gets: validateData.py's CustomDriverAnnotationValidator.
var driverCols = map[string]bool{"cbp_driver": true, "cbp_driver_tiers": true, "cbp_driver_annotation": true, "cbp_driver_tiers_annotation": true}

// drivers checks the custom driver annotation columns of mutation and
// long-format CNA files.
type drivers struct {
	f       *base
	tiers   map[string]bool
	extra   string
	hasCols bool
}

func newDrivers(f *base) *drivers { return &drivers{f: f, tiers: map[string]bool{}} }

// header is CustomDriverAnnotationValidator.checkHeader after the base
// checks.
func (d *drivers) header(cols []string) int {
	n := 0
	pair := func(have, without, msg string) {
		if i := indexOf(cols, have); i >= 0 && indexOf(cols, without) < 0 {
			d.f.log().error(d.f.at.colAt(i), "%s", msg)
			n++
		}
	}
	pair("cbp_driver_annotation", "cbp_driver", "Column cbp_driver_annotation found without any cbp_driver column.")
	pair("cbp_driver_tiers_annotation", "cbp_driver_tiers", "Column cbp_driver_tiers_annotation found without any cbp_driver_tiers column.")
	pair("cbp_driver", "cbp_driver_annotation", "Column cbp_driver found without any cbp_driver_annotation column.")
	pair("cbp_driver_tiers", "cbp_driver_tiers_annotation", "Column cbp_driver_tiers found without any cbp_driver_tiers_annotation column.")
	for _, c := range cols {
		if driverCols[c] {
			d.hasCols = true
		}
	}
	return n
}

// value is a cell by the first column with that name; a short line has
// no value there.
func value(f *base, fields [][]byte, name string) (string, bool) {
	i := indexOf(f.cols, name)
	if i < 0 {
		return "", false
	}
	if i >= len(fields) {
		return "", true
	}
	return string(fields[i]), true
}

// line is CustomDriverAnnotationValidator.checkLine after the base checks.
func (d *drivers) line(fields [][]byte) {
	if !d.hasCols {
		return
	}
	tiers, hasTiers := value(d.f, fields, "cbp_driver_tiers")
	tiersAnn, hasTiersAnn := value(d.f, fields, "cbp_driver_tiers_annotation")
	if hasTiersAnn && strip(tiersAnn) != "" && (!hasTiers || strip(tiers) == "") {
		d.f.log().error(d.f.atLine().becauseNone(), "This line has no value for cbp_driver_tiers and a value for cbp_driver_tiers_annotation. Please, fill the cbp_driver_tiers column.")
	}
	for _, c := range d.f.cols {
		if !driverCols[c] {
			continue
		}
		i := indexOf(d.f.cols, c)
		v := ""
		if i < len(fields) {
			v = string(fields[i])
		}
		ok := true
		switch c {
		case "cbp_driver":
			switch v {
			case "Putative_Passenger", "Putative_Driver", "NA", "Unknown", "":
			default:
				d.extra = `Only "Putative_Passenger", "Putative_Driver", "NA", "Unknown" and "" (empty) are allowed.`
				ok = false
			}
		case "cbp_driver_tiers":
			ok = d.checkTiers(v, i)
		default:
			if pyLen(v) > 80 {
				d.extra = "cbp_driver_annotation and cbp_driver_tiers_annotation columns do not support annotations longer than 80 characters"
				ok = false
			}
		}
		if !ok {
			invalidValue(d.f, &d.extra, v, i)
		}
	}
}

func (d *drivers) checkTiers(v string, col int) bool {
	if v != "" && v != "NA" {
		d.f.log().info(d.f.atLine().colAt(col).because(v), `Values contained in the column cbp_driver_tiers that will appear in the "Mutation Color" menu of the Oncoprint`)
		d.tiers[v] = true
	}
	if len(d.tiers) > 10 {
		d.f.log().warning(d.f.atLine().colAt(col).because(v), "cbp_driver_tiers contains more than 10 different tiers.")
	}
	if pyLen(v) > 50 {
		d.extra = "cbp_driver_tiers column does not support values longer than 50 characters"
		return false
	}
	return true
}

// invalidValue is printDataInvalidStatement: the message a check set, or
// a generic one.
func invalidValue(f *base, extra *string, v string, col int) {
	msg := "Value in column '" + f.cols[col] + "' is invalid"
	if *extra != "" {
		msg, *extra = *extra, ""
	}
	f.log().error(f.atLine().colAt(col+1).because(v), "%s", msg)
}

// namespacesHeader is CustomNamespacesValidator.checkHeader: each
// namespace the meta file lists needs columns starting with its name.
func namespacesHeader(f *base, cols []string) int {
	ns, ok := f.meta.get("namespaces")
	if !ok {
		return 0
	}
	n := 0
	for name := range strings.SplitSeq(ns, ",") {
		name = strings.ToLower(strip(name))
		found := false
		for _, c := range cols {
			if strings.HasPrefix(strings.ToLower(c), name+".") {
				found = true
				break
			}
		}
		if !found {
			f.log().error(f.at, "%s namespace defined but the file does not have any matching columns", name)
			n++
		}
	}
	return n
}

var (
	skipVariantTypes = []string{"Silent", "Intron", "3'UTR", "3'Flank", "5'UTR", "5'Flank", "IGR", "RNA"}

	variantClassifications = append(append([]string{
		"Frame_Shift_Del", "Frame_Shift_Ins", "In_Frame_Del", "In_Frame_Ins", "Missense_Mutation",
		"Nonsense_Mutation", "Splice_Site", "Translation_Start_Site", "Nonstop_Mutation",
		"Targeted_Region", "De_novo_Start_InFrame", "De_novo_Start_OutOfFrame",
	}, skipVariantTypes...), "Splice_Region", "Fusion", "Unknown")

	requiredASCN = []string{
		"ASCN.ASCN_METHOD", "ASCN.ASCN_INTEGER_COPY_NUMBER", "ASCN.TOTAL_COPY_NUMBER", "ASCN.MINOR_COPY_NUMBER",
		"ASCN.CCF_EXPECTED_COPIES", "ASCN.CCF_EXPECTED_COPIES_UPPER", "ASCN.CLONAL", "ASCN.EXPECTED_ALT_COPIES",
	}

	duplicateKey = []string{"Entrez_Gene_Id", "Chromosome", "Start_Position", "End_Position",
		"Variant_Classification", "Tumor_Seq_Allele2", "HGVSp_Short", "Tumor_Sample_Barcode"}

	// mutationColumnChecks are the columns with a check of their own, in
	// no particular order: each line checks them in the file's column
	// order.
	mutationColumnChecks = map[string]bool{
		"Matched_Norm_Sample_Barcode": true, "NCBI_Build": true, "Verification_Status": true,
		"Validation_Status": true, "t_alt_count": true, "t_ref_count": true, "n_alt_count": true,
		"n_ref_count": true, "Tumor_Sample_Barcode": true, "Hugo_Symbol": true, "HGVSp_Short": true,
		"Amino_Acid_Change": true, "Variant_Classification": true, "SWISSPROT": true,
		"Start_Position": true, "End_Position": true, "Mutation_Status": true,
	}

	swissprotAccession = regexp.MustCompile(`^([OPQ][0-9][A-Z0-9]{3}[0-9]|[A-NR-Z][0-9]([A-Z][A-Z0-9]{2}[0-9]){1,2})$`)
	swissprotName      = regexp.MustCompile(`^[A-Z0-9]{1,5}_[A-Z0-9]{1,5}$`)
)

// mutations is MutationsExtendedValidator: MAF files.
type mutations struct {
	*base
	drivers *drivers
	extra   string
	skip    []string
	seen    map[string]bool
}

func newMutations(v *validator, m *meta) *mutations {
	f := newBase(v, m)
	f.required = []string{"Tumor_Sample_Barcode", "Hugo_Symbol", "Variant_Classification"}
	f.requireOrder = false
	f.allowBlanks = true
	mu := &mutations{base: f, drivers: newDrivers(f), skip: skipVariantTypes, seen: map[string]bool{}}
	if filter, ok := m.get("variant_classification_filter"); ok {
		mu.skip = nil
		for x := range strings.SplitSeq(filter, ",") {
			mu.skip = append(mu.skip, strip(x))
		}
	}
	return mu
}

func (mu *mutations) header(cols []string) int {
	n := mu.baseHeader(cols)
	n += namespacesHeader(mu.base, cols)
	n += mu.drivers.header(cols)
	if i := indexOf(cols, "SWISSPROT"); i < 0 {
		mu.log().warning(mu.atLine(), "Including the SWISSPROT column is recommended to make sure that the UniProt canonical isoform is used when drawing Pfam domains in the mutations view")
	} else if !mu.meta.has("swissprot_identifier") {
		mu.log().warning(mu.at.colAt(i+1), "A SWISSPROT column was found in datafile without specifying associated 'swissprot_identifier' in metafile, assuming 'swissprot_identifier: name'.")
	}
	if !contains(cols, "HGVSp_Short") && !contains(cols, "Amino_Acid_Change") {
		mu.log().error(mu.atLine(), "At least one of the columns HGVSp_Short or Amino_Acid_Change needs to be present.")
		n++
	}
	ascn := false
	if ns, ok := mu.meta.get("namespaces"); ok {
		for x := range strings.SplitSeq(ns, ",") {
			if strings.ToLower(strip(x)) == "ascn" {
				ascn = true
			}
		}
	}
	if ascn {
		var missing []string
		for _, c := range requiredASCN {
			if !contains(cols, c) {
				missing = append(missing, c)
			}
		}
		if len(missing) > 0 {
			mu.log().error(mu.at, "ASCN namespace defined but MAF missing required ASCN columns. Missing %s", strings.Join(missing, ","))
			n++
		}
	}
	return n
}

// get is a line's value in a column, "" when the line is too short.
func (mu *mutations) get(fields [][]byte, name string) string {
	v, _ := value(mu.base, fields, name)
	return v
}

func (mu *mutations) has(names ...string) bool {
	for _, n := range names {
		if !contains(mu.cols, n) {
			return false
		}
	}
	return true
}

// mafIssue is send_log_message: a warning, or an error in strict mode.
func (mu *mutations) mafIssue(a at, msg string) {
	if mu.v.strictMAF {
		mu.log().error(a, "%s", msg)
		return
	}
	mu.log().warning(a, "%s", msg)
}

func (mu *mutations) line(fields [][]byte) {
	mu.baseLine(fields)
	mu.drivers.line(fields)
	if mu.skipped(fields) {
		return
	}
	mu.alleles(fields)
	mu.alleleSpecialCases(fields)
	mu.validationColumns(fields)
	mu.record(fields)
	for _, c := range mu.cols {
		if !mutationColumnChecks[c] {
			continue
		}
		i := indexOf(mu.cols, c)
		v := ""
		if i < len(fields) {
			v = string(fields[i])
		}
		if !mu.checkColumn(c, v, i) {
			invalidValue(mu.base, &mu.extra, v, i)
		}
	}
}

// skipped is skipValidation: whether the variant is filtered out.
func (mu *mutations) skipped(fields [][]byte) bool {
	vc := mu.get(fields, "Variant_Classification")
	hugo := mu.get(fields, "Hugo_Symbol")
	entrez := "0"
	if contains(mu.cols, "Entrez_Gene_Id") {
		entrez = mu.get(fields, "Entrez_Gene_Id")
	}
	if hugo == "Unknown" && entrez == "0" {
		if vc == "IGR" || vc == "Targeted_Region" {
			mu.log().info(mu.atLine().because(vc), "This variant (Gene symbol 'Unknown', Entrez gene ID 0) will be filtered out")
		} else {
			mu.log().warning(mu.atLine().because(vc), "Gene specification (Gene symbol 'Unknown', Entrez gene ID 0) for this variant implies intergenic even though Variant_Classification is not 'IGR' or 'Targeted_Region'; this variant will be filtered out")
		}
		return true
	}
	if contains(mu.skip, vc) {
		mu.log().info(mu.atLine().because(vc), "Line will not be loaded due to the variant classification filter. Filtered types: [%s]", strings.Join(mu.skip, ", "))
		return true
	}
	return false
}

func onlyBases(s string) bool {
	for _, r := range s {
		switch r {
		case '-', 'A', 'C', 'T', 'G':
		default:
			return false
		}
	}
	return true
}

// position parses Start_Position or End_Position as checkAlleleMAFFormat
// does: quotes stripped, then float(). ok is false for a value
// validateData.py cannot read (it stops with an error there).
func position(s string) (float64, bool) {
	s = strings.Trim(s, "'")
	s = strings.Trim(s, `"`)
	return pyFloat(s)
}

// alleles is checkAlleleMAFFormat: MAF checks 6, 10 and 11.
func (mu *mutations) alleles(fields [][]byte) {
	at := mu.atLine()
	var ref, t1, t2 string
	if mu.has("Reference_Allele", "Tumor_Seq_Allele1", "Tumor_Seq_Allele2") {
		ref, t1, t2 = strip(mu.get(fields, "Reference_Allele")), strip(mu.get(fields, "Tumor_Seq_Allele1")), strip(mu.get(fields, "Tumor_Seq_Allele2"))
		badRef, bad1, bad2 := !onlyBases(ref), !onlyBases(t1), !onlyBases(t2)
		switch {
		case badRef && bad1 && bad2:
			mu.mafIssue(at.because("("+ref+", "+t1+", "+t2+")"), "All Allele Based columns contain invalid character.")
		case badRef:
			mu.mafIssue(at.because(ref), "Allele Based column Reference_Allele contains invalid character.")
		case bad1:
			mu.mafIssue(at.because(t1), "Allele Based column Tumor_Seq_Allele1 contains invalid character.")
		case bad2:
			mu.mafIssue(at.because(t2), "Allele Based column Tumor_Seq_Allele2 contains invalid character.")
		}
	}
	positions := false
	var start, end float64
	if mu.has("Start_Position", "End_Position") {
		s, e := mu.get(fields, "Start_Position"), mu.get(fields, "End_Position")
		if strip(s) != "" && s != "NA" && strip(e) != "" && e != "NA" {
			var okS, okE bool
			start, okS = position(s)
			end, okE = position(e)
			positions = okS && okE
		}
		if positions && !(start <= end) {
			mu.mafIssue(at.because("("+pyFloatStr(start)+", "+pyFloatStr(end)+")"), "Start_Position should be smaller than or equal to End_Position.")
		}
	}
	if !mu.has("Variant_Type", "Reference_Allele", "Tumor_Seq_Allele1", "Tumor_Seq_Allele2", "Start_Position", "End_Position") {
		return
	}
	vt := strip(mu.get(fields, "Variant_Type"))
	lr, l1, l2 := pyLen(ref), pyLen(t1), pyLen(t2)
	alleles := at.because("(" + ref + ", " + t1 + ", " + t2 + ")")
	posCause := at.because("(" + pyFloatStr(start) + ", " + pyFloatStr(end) + ", " + ref + ")")
	switch vt {
	case "INS":
		if positions && !(end-start+1 == float64(lr) || end-start == 1) {
			mu.mafIssue(posCause, "Variant_Type indicates insertion, but difference in Start_Position and End_Position does not equal to 1 or the length or the Reference_Allele.")
		}
		if !(lr <= l1 || lr <= l2) {
			mu.mafIssue(alleles, "Variant_Type indicates insertion, but length of Reference_Allele is bigger than the length of the Tumor_Seq_Allele1 and/or 2 and therefore indicates deletion.")
		}
	case "DEL":
		if positions && end-start+1 != float64(lr) {
			mu.mafIssue(posCause, "Variant_Type indicates deletion, but the difference between Start_Position and End_Position are not equal to the length of the Reference_Allele.")
		}
		if lr < l1 || lr < l2 {
			mu.mafIssue(alleles, "Variant_Type indicates deletion, but length of Reference_Allele is smaller than the length of Tumor_Seq_Allele1 and/or Tumor_Seq_Allele2, indicating an insertion.")
		}
	case "SNP":
		if !(lr == 1 && l1 == 1 && l2 == 1) {
			mu.mafIssue(alleles, "Variant_Type indicates a SNP, but length of Reference_Allele, Tumor_Seq_Allele1 and/or Tumor_Seq_Allele2 do not equal 1.")
		}
	case "DNP":
		if !(lr == 2 && l1 == 2 && l2 == 2) {
			mu.mafIssue(alleles, "Variant_Type indicates a DNP, but length of Reference_Allele, Tumor_Seq_Allele1 and/or Tumor_Seq_Allele2 do not equal 2.")
		}
	case "TNP":
		if !(lr == 3 && l1 == 3 && l2 == 3) {
			mu.mafIssue(alleles, "Variant_Type indicates a TNP, but length of Reference_Allele, Tumor_Seq_Allele1 and/or Tumor_Seq_Allele2 do not equal 3.")
		}
	case "ONP":
		if lr != l1 || l1 != l2 || (lr <= 3 && l1 <= 3 && l2 <= 3) {
			mu.mafIssue(alleles, "Variant_Type indicates a ONP, but length of Reference_Allele, Tumor_Seq_Allele1 and 2 are not bigger than 3 or are of unequal lengths.")
		}
	}
	switch vt {
	case "SNP", "DNP", "TNP", "ONP":
		if strings.Contains(ref, "-") || strings.Contains(t1, "-") || strings.Contains(t2, "-") {
			mu.mafIssue(alleles, "Variant_Type indicates a "+vt+", but Reference_Allele, Tumor_Seq_Allele1 and/or Tumor_Seq_Allele2 contain deletion (-).")
		}
	}
}

// alleleSpecialCases is checkAlleleSpecialCases: indels without alleles,
// or with more than one '-'.
func (mu *mutations) alleleSpecialCases(fields [][]byte) {
	if !mu.has("Reference_Allele", "Tumor_Seq_Allele1", "Tumor_Seq_Allele2", "Variant_Type") {
		return
	}
	ref, t1, t2 := strip(mu.get(fields, "Reference_Allele")), strip(mu.get(fields, "Tumor_Seq_Allele1")), strip(mu.get(fields, "Tumor_Seq_Allele2"))
	vt := strip(mu.get(fields, "Variant_Type"))
	if vt != "INS" && vt != "DEL" {
		return
	}
	cause := mu.atLine().because("(" + ref + ", " + t1 + ", " + t2 + ")")
	empty := func(s string) bool { return s == "NA" || s == "" }
	if empty(ref) || empty(t1) || empty(t2) {
		mu.mafIssue(cause, "Indel (INS/DEL) mutation has NA or missing values in allele columns.")
	}
	for _, a := range []string{ref, t1, t2} {
		if strings.Count(a, "-") > 1 {
			mu.mafIssue(cause, "Indel (INS/DEL) mutation contains multiple '-' in allele columns.")
			break
		}
	}
}

// validationColumns is checkValidationColumns: MAF checks 7, 8, 9 and 13.
func (mu *mutations) validationColumns(fields [][]byte) {
	at := mu.atLine()
	lower := func(name string) string { return strings.ToLower(strip(mu.get(fields, name))) }
	val := func(name string) string { return strip(mu.get(fields, name)) }
	check78 := mu.has("Validation_Status", "Tumor_Validation_Allele1", "Tumor_Validation_Allele2", "Match_Norm_Validation_Allele1", "Match_Norm_Validation_Allele2")
	status := lower("Validation_Status")
	t1, t2 := val("Tumor_Validation_Allele1"), val("Tumor_Validation_Allele2")
	n1, n2 := val("Match_Norm_Validation_Allele1"), val("Match_Norm_Validation_Allele2")
	four := at.because("(" + t1 + ", " + t2 + ", " + n1 + ", " + n2 + ")")
	if check78 && (status == "valid" || status == "invalid") {
		empty := func(s string) bool { return s == "" || s == "NA" }
		switch {
		case empty(t1) || empty(t2) || empty(n1) || empty(n2):
			mu.mafIssue(at, "Validation Status is "+status+", but Validation Allele columns are empty.")
		case !onlyBases(t1) || !onlyBases(t2) || !onlyBases(n1) || !onlyBases(n2):
			mu.mafIssue(four, "At least one of the Validation Allele Based columns (Tumor_Validation_Allele1, Tumor_Validation_Allele2, Match_Norm_Validation_Allele1, Match_Norm_Validation_Allele2) contains invalid character.")
		case status == "invalid" && (t1 != n1 || t2 != n2):
			mu.mafIssue(four, "When Validation_Status is invalid the Tumor_Validation_Allele and Match_Norm_Validation_Allele columns should be equal.")
		}
	}
	if mu.has("Validation_Status", "Validation_Method") && (status == "valid" || status == "invalid") {
		if m := lower("Validation_Method"); m == "none" || m == "na" {
			mu.mafIssue(at, "Validation Status is "+status+", but Validation_Method is not defined.")
		}
	}
	if check78 && mu.has("Mutation_Status", "Reference_Allele") {
		ms, ref := lower("Mutation_Status"), val("Reference_Allele")
		switch {
		case ms == "germline" && status == "valid":
			if t1 != n1 || t2 != n2 {
				mu.mafIssue(four, "When Validation_Status is valid and Mutation_Status is Germline, the Tumor_Validation_Allele should be equal to the Match_Norm_Validation_Allele.")
			}
		case ms == "somatic" && status == "valid":
			if (n1 != n2 || n2 != ref) && (t1 != ref || t2 != ref) {
				mu.mafIssue(four, "When Validation_Status is valid and Mutation_Status is Somatic, the Match_Norm_Validation_Allele columns should be equal to the Reference Allele and one of the Tumor_Validation_Allele columns should not be.")
			}
		}
	}
}

// record is checkDuplicateMutation: duplicates, the sample, the gene,
// off-panel variants and the amino acid change.
func (mu *mutations) record(fields [][]byte) {
	at := mu.atLine()
	if mu.has(duplicateKey...) {
		key := make([]string, len(duplicateKey))
		for i, c := range duplicateKey {
			key[i] = strip(mu.get(fields, c))
		}
		k := strings.Join(key, "\t")
		if mu.seen[k] {
			mu.log().error(at, "Duplicate mutation found: %s", pyTuple(key))
		} else {
			mu.seen[k] = true
		}
	}
	si := indexOf(mu.cols, "Tumor_Sample_Barcode")
	sample := mu.get(fields, "Tumor_Sample_Barcode")
	mu.v.checkSampleID(at, sample, si+1)

	var symbol, entrez *string
	if contains(mu.cols, "Hugo_Symbol") {
		s := strip(mu.get(fields, "Hugo_Symbol"))
		if s != "NA" && s != "" && s != "Unknown" {
			symbol = &s
		}
	}
	if contains(mu.cols, "Entrez_Gene_Id") {
		e := strip(mu.get(fields, "Entrez_Gene_Id"))
		if e != "NA" && e != "" && e != "0" {
			entrez = &e
		}
	}
	gene, ok := mu.v.checkGene(at, symbol, entrez)
	p := mu.v.portal
	if ok && gene != "" && len(p.panelGenes) > 0 {
		if panel, inMatrix := mu.v.samplePanels[sample]; inMatrix {
			if genes, known := p.panelGenes[panel]; known && panel != "NA" {
				onPanel := false
				if neg, digits, isInt := pyInt(gene); isInt {
					if id, big := intValue(neg, digits); !big {
						onPanel = genes[id]
					}
				}
				if !onPanel {
					if symbol != nil {
						mu.log().warning(at.because(*symbol), "Off panel variant. Gene symbol not known to the targeted panel.")
					} else {
						mu.log().warning(at.because(*entrez), "Off panel variant. Gene symbol is not provided and Entrez gene id not known to the targeted panel.")
					}
				}
			}
		}
	}

	if vc, ok := value(mu.base, fields, "Variant_Classification"); !ok || vc != "Splice_Site" {
		found := false
		for _, c := range []string{"HGVSp_Short", "Amino_Acid_Change"} {
			if v, ok := value(mu.base, fields, c); ok && v != "" && v != "NULL" && v != "NA" {
				found = true
			}
		}
		if !found {
			mu.log().warning(at, `No Amino_Acid_Change or HGVSp_Short value. This mutation record will get a generic "MUTATED" flag`)
		}
	}
	if v, ok := value(mu.base, fields, "HGVSp_Short"); ok && pyLen(v) > 255 {
		mu.log().error(at, `cBioPortal does not support values longer than 255 characters in "HGVSp_Short"`)
	}
}

// checkColumn runs a column's own check. A false result is reported as an
// invalid value, with the message the check left in mu.extra.
func (mu *mutations) checkColumn(col, v string, i int) bool {
	at := mu.atLine()
	notBlank := strip(v) != ""
	switch col {
	case "Matched_Norm_Sample_Barcode":
		if list, ok := mu.meta.get("normal_samples_list"); v != "" && ok && list != "" {
			found := false
			for x := range strings.SplitSeq(list, ",") {
				if strip(x) == v {
					found = true
				}
			}
			if !found {
				mu.extra = "Normal sample id not in list of sample ids configured in corresponding metafile. Please check your metafile field 'normal_samples_list'."
				return false
			}
		}
	case "NCBI_Build":
		p := mu.v.portal
		if v != "" && p.ncbiBuild != "" {
			if v == "37" || v == "38" {
				if p.species == "mouse" {
					v = "GRCm" + v
				} else {
					v = "GRCh" + v
				}
			}
			if v != p.ncbiBuild {
				mu.extra = "The reference genome in column NCBI_Build does not correspond with the reference genome specified for this study (" + p.ncbiBuild + ")"
				return false
			}
		}
	case "Verification_Status":
		switch strings.ToLower(v) {
		case "verified", "unknown", "na":
		default:
			if notBlank {
				mu.log().warning(at.because(v), "Value in 'Verification_Status' not in MAF format")
			}
		}
	case "Validation_Status":
		switch strings.ToLower(v) {
		case "untested", "inconclusive", "valid", "invalid", "na", "redacted", "unknown":
		default:
			if notBlank {
				mu.log().warning(at.because(v), "Value in 'Validation_Status' not in MAF format")
			}
		}
	case "t_alt_count", "t_ref_count", "n_alt_count", "n_ref_count":
		if _, _, ok := pyInt(v); !ok && v != "" && v != "." {
			return false
		}
	case "Tumor_Sample_Barcode", "Hugo_Symbol":
		return notBlank
	case "HGVSp_Short", "Amino_Acid_Change":
		return mu.aminoAcidChange(v)
	case "Variant_Classification":
		if !notBlank {
			return false
		}
		if !contains(variantClassifications, v) {
			mu.log().warning(at.because(v), "Given value for Variant_Classification column is not one of the expected values. This can result in mapping issues and subsequent missing features in the mutation view UI, such as missing COSMIC information.")
		}
	case "SWISSPROT":
		mu.swissprot(v)
	case "Start_Position", "End_Position":
		what := "start"
		if col == "End_Position" {
			what = "end"
		}
		a := at.colAt(i).because(v)
		switch {
		case strip(v) == "" || v == "NA":
			mu.log().warning(a, "The %s position of this variant is not defined. The chromosome plot in the patient view will not be displayed correctly for this variant.", what)
		case !digitsOnly(v):
			mu.log().error(a, "The %s position of this variant is not an integer", what)
		}
	case "Mutation_Status":
		l := strings.ToLower(v)
		if l == "loh" || l == "none" || l == "wildtype" {
			mu.log().info(at.because(v), "Mutation will not be loaded due to value in Mutation_Status")
		}
		switch l {
		case "none", "germline", "somatic", "loh", "post-transcriptional modification", "unknown", "wildtype":
		default:
			if v != "" {
				mu.log().warning(at.because(v), "Mutation_Status value is not in MAF format")
			}
		}
		if l == "germline" {
			mu.log().warning(at.because(v), "GERMLINE variant identified from the Mutation_Status value. If this variant is not meant for public release, please remove it.")
		}
	}
	return true
}

func (mu *mutations) aminoAcidChange(v string) bool {
	if v == "" || v == "NULL" || v == "NA" {
		return true
	}
	v = strip(v)
	if r := []rune(v); len(r) > 1 && strings.Contains(string(r[1:]), "p.") {
		mu.extra = "Unexpected 'p.' within amino acid change, only one variant can be listed on each line"
		return false
	}
	if strings.Contains(v, ";") {
		mu.extra = "Unexpected ';' in amino acid change, multi-variant allele notation is not supported"
		return false
	}
	if strings.Contains(v, ",") {
		mu.extra = "Comma in amino acid change"
		return false
	}
	return true
}

func (mu *mutations) swissprot(v string) {
	at := mu.atLine().because(v)
	switch strip(v) {
	case "", "NA", "[Not Available]":
		mu.log().warning(at, "Missing value in SWISSPROT column; this column is recommended to make sure that the UniProt canonical isoform is used when drawing Pfam domains in the mutations view.")
		return
	}
	if id, ok := mu.meta.get("swissprot_identifier"); ok && id == "accession" {
		if !swissprotAccession.MatchString(v) {
			mu.log().warning(at, "SWISSPROT value is not a (single) UniProtKB accession. Loader will try to find UniProtKB accession using Entrez gene id or gene symbol.")
		}
		return
	}
	if swissprotName.MatchString(v) {
		return
	}
	if strings.Contains(v, ",") {
		mu.log().warning(at, "SWISSPROT value is not a single UniProtKB/Swiss-Prot name. Found multiple separated by a `,`. Loader will try to find UniProtKB accession using Entrez gene id or gene symbol.")
		return
	}
	mu.log().warning(at, "SWISSPROT value is not a (single) UniProtKB/Swiss-Prot name. Loader will try to find UniProtKB accession using Entrez gene id or gene symbol.")
}
