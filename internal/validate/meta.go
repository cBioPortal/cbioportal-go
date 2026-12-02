package validate

import (
	"os"
	"strings"
)

// Meta file types, named as validateData.py names them.
const (
	typeStudy                  = "meta_study"
	typeCancerType             = "meta_cancer_type"
	typeSampleAttributes       = "meta_clinical_sample"
	typePatientAttributes      = "meta_clinical_patient"
	typeCNADiscrete            = "meta_CNA"
	typeCNADiscreteLong        = "meta_CNA_long"
	typeCNALog2                = "meta_log2CNA"
	typeCNAContinuous          = "meta_contCNA"
	typeSeg                    = "meta_segment"
	typeExpression             = "meta_expression"
	typeMutation               = "meta_mutations_extended"
	typeMutationUncalled       = "meta_mutations_uncalled"
	typeMethylation            = "meta_methylation"
	typeProtein                = "meta_protein"
	typeGisticGenes            = "meta_gistic_genes"
	typeTimeline               = "meta_timeline"
	typeCaseList               = "case_list"
	typeMutSig                 = "meta_mutsig"
	typeGenePanelMatrix        = "meta_gene_panel_matrix"
	typeGSVAScores             = "meta_gsva_scores"
	typeGSVAPvalues            = "meta_gsva_pvalues"
	typeGenericAssayContinuous = "meta_generic_assay_continuous"
	typeGenericAssayBinary     = "meta_generic_assay_binary"
	typeGenericAssayCategory   = "meta_generic_assay_categorical"
	typeStructuralVariant      = "meta_structural_variants"
	typeSampleResources        = "meta_resource_sample"
	typePatientResources       = "meta_resource_patient"
	typeStudyResources         = "meta_resource_study"
	typeResourcesDefinition    = "meta_resource_definition"
)

type metaField struct {
	name     string
	required bool
}

func fields(spec ...string) []metaField {
	out := make([]metaField, len(spec))
	for i, s := range spec {
		out[i] = metaField{strings.TrimSuffix(s, "?"), !strings.HasSuffix(s, "?")}
	}
	return out
}

// metaFieldMap lists each meta file type's fields in validateData.py's
// order; a trailing "?" marks an optional one.
var metaFieldMap = map[string][]metaField{
	typeCancerType:        fields("genetic_alteration_type", "datatype", "data_filename"),
	typeStudy:             fields("cancer_study_identifier", "type_of_cancer", "name", "description", "citation?", "pmid?", "groups?", "add_global_case_list?", "tags_file?", "reference_genome?"),
	typeSampleAttributes:  fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "data_filename"),
	typePatientAttributes: fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "data_filename"),
	typeCNADiscrete:       fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?", "pd_annotations_filename?"),
	typeCNADiscreteLong:   fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?", "namespaces?"),
	typeCNALog2:           fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?"),
	typeCNAContinuous:     fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?"),
	typeSeg:               fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "reference_genome_id", "data_filename", "description"),
	typeMutation:          fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "normal_samples_list?", "swissprot_identifier?", "gene_panel?", "variant_classification_filter?", "namespaces?"),
	typeMutationUncalled:  fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab?", "profile_name", "profile_description", "data_filename", "normal_samples_list?", "swissprot_identifier?", "gene_panel?", "variant_classification_filter?", "namespaces?"),
	typeExpression:        fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "source_stable_id?", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?"),
	typeMethylation:       fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?"),
	typeProtein:           fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?"),
	typeGisticGenes:       fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "reference_genome_id", "data_filename"),
	typeTimeline:          fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "data_filename"),
	typeCaseList:          fields("cancer_study_identifier", "stable_id", "case_list_name", "case_list_description", "case_list_ids", "case_list_category?"),
	typeMutSig:            fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "data_filename"),
	typeGenePanelMatrix:   fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "data_filename"),
	typeGSVAPvalues:       fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "source_stable_id", "profile_name", "profile_description", "data_filename", "geneset_def_version"),
	typeGSVAScores:        fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "source_stable_id", "profile_name", "profile_description", "data_filename", "show_profile_in_analysis_tab", "geneset_def_version"),
	typeGenericAssayContinuous: fields("cancer_study_identifier", "genetic_alteration_type", "generic_assay_type", "datatype", "stable_id", "profile_name", "profile_description", "data_filename", "show_profile_in_analysis_tab",
		"generic_entity_meta_properties?", "pivot_threshold_value?", "value_sort_order?", "patient_level?"),
	typeGenericAssayBinary: fields("cancer_study_identifier", "genetic_alteration_type", "generic_assay_type", "datatype", "stable_id", "profile_name", "profile_description", "data_filename", "show_profile_in_analysis_tab",
		"generic_entity_meta_properties?", "patient_level?"),
	typeGenericAssayCategory: fields("cancer_study_identifier", "genetic_alteration_type", "generic_assay_type", "datatype", "stable_id", "profile_name", "profile_description", "data_filename", "show_profile_in_analysis_tab",
		"generic_entity_meta_properties?", "patient_level?"),
	typeStructuralVariant:   fields("cancer_study_identifier", "genetic_alteration_type", "datatype", "stable_id", "show_profile_in_analysis_tab", "profile_name", "profile_description", "data_filename", "gene_panel?", "namespaces?"),
	typeSampleResources:     fields("cancer_study_identifier", "resource_type", "data_filename"),
	typePatientResources:    fields("cancer_study_identifier", "resource_type", "data_filename"),
	typeStudyResources:      fields("cancer_study_identifier", "resource_type", "data_filename"),
	typeResourcesDefinition: fields("cancer_study_identifier", "resource_type", "data_filename"),
}

func hasField(t, name string) (known, required bool) {
	for _, f := range metaFieldMap[t] {
		if f.name == name {
			return true, f.required
		}
	}
	return false, false
}

// altTypeToMeta maps (genetic_alteration_type, datatype) to a meta file type.
var altTypeToMeta = map[[2]string]string{
	{"CANCER_TYPE", "CANCER_TYPE"}:              typeCancerType,
	{"CLINICAL", "PATIENT_ATTRIBUTES"}:          typePatientAttributes,
	{"CLINICAL", "SAMPLE_ATTRIBUTES"}:           typeSampleAttributes,
	{"CLINICAL", "TIMELINE"}:                    typeTimeline,
	{"PROTEIN_LEVEL", "LOG2-VALUE"}:             typeProtein,
	{"PROTEIN_LEVEL", "Z-SCORE"}:                typeProtein,
	{"PROTEIN_LEVEL", "CONTINUOUS"}:             typeProtein,
	{"COPY_NUMBER_ALTERATION", "DISCRETE"}:      typeCNADiscrete,
	{"COPY_NUMBER_ALTERATION", "DISCRETE_LONG"}: typeCNADiscreteLong,
	{"COPY_NUMBER_ALTERATION", "CONTINUOUS"}:    typeCNAContinuous,
	{"COPY_NUMBER_ALTERATION", "LOG2-VALUE"}:    typeCNALog2,
	{"COPY_NUMBER_ALTERATION", "SEG"}:           typeSeg,
	{"MRNA_EXPRESSION", "CONTINUOUS"}:           typeExpression,
	{"MRNA_EXPRESSION", "Z-SCORE"}:              typeExpression,
	{"MRNA_EXPRESSION", "DISCRETE"}:             typeExpression,
	{"MUTATION_EXTENDED", "MAF"}:                typeMutation,
	{"MUTATION_UNCALLED", "MAF"}:                typeMutationUncalled,
	{"METHYLATION", "CONTINUOUS"}:               typeMethylation,
	{"GENE_PANEL_MATRIX", "GENE_PANEL_MATRIX"}:  typeGenePanelMatrix,
	{"STRUCTURAL_VARIANT", "SV"}:                typeStructuralVariant,
	{"GISTIC_GENES_AMP", "Q-VALUE"}:             typeGisticGenes,
	{"GISTIC_GENES_DEL", "Q-VALUE"}:             typeGisticGenes,
	{"MUTSIG", "Q-VALUE"}:                       typeMutSig,
	{"GENESET_SCORE", "GSVA-SCORE"}:             typeGSVAScores,
	{"GENESET_SCORE", "P-VALUE"}:                typeGSVAPvalues,
	{"GENERIC_ASSAY", "LIMIT-VALUE"}:            typeGenericAssayContinuous,
	{"GENERIC_ASSAY", "BINARY"}:                 typeGenericAssayBinary,
	{"GENERIC_ASSAY", "CATEGORICAL"}:            typeGenericAssayCategory,
}

// allowedProfiles lists the valid (genetic_alteration_type, datatype,
// stable_id) combinations; "*" allows any stable_id.
var allowedProfiles = func() map[[3]string]bool {
	m := map[[3]string]bool{}
	add := func(alt, dt string, ids ...string) {
		for _, id := range ids {
			m[[3]string{alt, dt, id}] = true
		}
	}
	add("COPY_NUMBER_ALTERATION", "DISCRETE", "cna", "cna_rae", "cna_consensus", "gistic")
	add("COPY_NUMBER_ALTERATION", "DISCRETE_LONG", "cna", "gistic")
	add("COPY_NUMBER_ALTERATION", "CONTINUOUS", "linear_CNA")
	add("COPY_NUMBER_ALTERATION", "LOG2-VALUE", "log2CNA")
	add("MUTATION_EXTENDED", "MAF", "mutations")
	add("MUTATION_UNCALLED", "MAF", "mutations_uncalled")
	add("MRNA_EXPRESSION", "CONTINUOUS", "mrna_U133", "rna_seq_mrna", "rna_seq_v2_mrna", "rna_seq_v2_mrna_median_normals",
		"mirna", "mrna", "mrna_seq_fpkm_capture", "rna_seq_mrna_capture", "mrna_seq_fpkm_polya", "mrna_seq_cpm", "mrna_seq_tpm", "mrna_seq_fpkm")
	add("MRNA_EXPRESSION", "Z-SCORE", "mrna_U133_Zscores", "mrna_U133_all_sample_Zscores", "rna_seq_mrna_median_Zscores",
		"rna_seq_mrna_median_all_sample_Zscores", "mrna_median_Zscores", "rna_seq_v2_mrna_median_Zscores",
		"rna_seq_v2_mrna_median_all_sample_Zscores", "rna_seq_v2_mrna_median_normals_Zscores",
		"rna_seq_v2_mrna_median_all_sample_ref_normal_Zscores", "mirna_median_Zscores", "mrna_merged_median_Zscores",
		"mrna_seq_fpkm_Zscores", "mrna_seq_fpkm_all_sample_Zscores", "mrna_median_all_sample_Zscores",
		"mrna_seq_fpkm_capture_Zscores", "mrna_seq_fpkm_capture_all_sample_Zscores", "rna_seq_mrna_capture_Zscores",
		"rna_seq_mrna_capture_all_sample_Zscores", "mrna_seq_fpkm_polya_all_sample_Zscores", "mrna_seq_fpkm_polya_Zscores",
		"mrna_seq_cpm_all_sample_Zscores", "mrna_seq_cpm_Zscores", "mrna_seq_tpm_all_sample_Zscores", "mrna_seq_tpm_Zscores",
		"mrna_zbynorm", "mrna_all_sample_Zscores", "mrna_seq_read_counts_Zscores")
	add("MRNA_EXPRESSION", "DISCRETE", "mrna_outliers")
	add("METHYLATION", "CONTINUOUS", "methylation_hm27", "methylation_hm450", "methylation_epic", "methylation_promoters_rrbs")
	add("PROTEIN_LEVEL", "LOG2-VALUE", "rppa", "protein_quantification")
	add("PROTEIN_LEVEL", "Z-SCORE", "rppa_Zscores", "protein_quantification_zscores")
	add("PROTEIN_LEVEL", "CONTINUOUS", "protein_quantification")
	add("GENESET_SCORE", "GSVA-SCORE", "gsva_scores")
	add("GENESET_SCORE", "P-VALUE", "gsva_pvalues")
	add("GENERIC_ASSAY", "LIMIT-VALUE", "*")
	add("GENERIC_ASSAY", "BINARY", "*")
	add("GENERIC_ASSAY", "CATEGORICAL", "*")
	add("STRUCTURAL_VARIANT", "SV", "structural_variants")
	return m
}()

// meta is a parsed meta file or case list: its fields in file order and
// its type ("" when the file is not valid).
type meta struct {
	path   string
	keys   []string
	values map[string]string
	typ    string
}

func (m *meta) get(k string) (string, bool) {
	v, ok := m.values[k]
	return v, ok
}

func (m *meta) has(k string) bool { _, ok := m.values[k]; return ok }

// readMeta reads a meta file's "key: value" lines. Keys are kept as
// written; values lose their surrounding spaces. A line without ":" makes
// the file invalid; ok is false and errLine is its number.
func readMeta(path string) (m *meta, errLine int, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, false, err
	}
	defer f.Close()
	m = &meta{path: path, values: map[string]string{}}
	lr := newLineReader(f)
	n := 0
	for {
		line, _, more := lr.next()
		if !more {
			break
		}
		n++
		s := string(line)
		if strip(s) == "" {
			continue
		}
		i := strings.IndexByte(s, ':')
		if i < 0 {
			return m, n, false, nil
		}
		k := s[:i]
		if _, seen := m.values[k]; !seen {
			m.keys = append(m.keys, k)
		}
		m.values[k] = strip(s[i+1:])
	}
	return m, 0, true, lr.err
}

// metaFileType is get_meta_file_type: the type from the alteration type
// and datatype, or from the fields present.
func (v *validator) metaFileType(m *meta) string {
	file := inFile(m.path)
	alt, hasAlt := m.get("genetic_alteration_type")
	dt, hasDT := m.get("datatype")
	switch {
	case hasAlt && hasDT:
		if t, ok := altTypeToMeta[[2]string{alt, dt}]; ok {
			return t
		}
		cause := "genetic_alteration_type: " + alt + ", datatype: " + dt
		if dt == "FUSION" {
			v.log.error(file.because(cause), "The Fusion file format is deprecated. Consider adding the data in Structural Variant format.")
		} else {
			v.log.error(file.because(cause), "Could not determine the file type. Please check your meta files for correct configuration.")
		}
		return ""
	case m.has("cancer_study_identifier") && m.has("type_of_cancer"):
		return typeStudy
	case m.has("type_of_cancer"):
		return typeCancerType
	case m.has("cancer_study_identifier") && m.has("resource_type"):
		switch m.values["resource_type"] {
		case "PATIENT":
			return typePatientResources
		case "SAMPLE":
			return typeSampleResources
		case "STUDY":
			return typeStudyResources
		case "DEFINITION":
			return typeResourcesDefinition
		}
		return ""
	}
	v.log.error(file, "Could not determine the file type. Did not find expected meta file fields. Please check your meta files for correct configuration.")
	return ""
}

var studyFieldMax = []struct {
	name string
	max  int
}{
	{"cancer_study_identifier", 255}, {"type_of_cancer", 63}, {"name", 255}, {"description", 1024},
	{"citation", 200}, {"pmid", 1024}, {"groups", 200}, {"short_name", 64},
}

// parseMeta is parse_metadata_file: it reads and checks a meta file (or a
// case list) and returns it with its type, "" when it is not valid.
func (v *validator) parseMeta(path, studyID string, caseList bool) *meta {
	file := inFile(path)
	kind := "meta"
	if caseList {
		kind = "case list"
	}
	v.log.debug(file, "Starting validation of meta file")
	m, errLine, ok, err := readMeta(path)
	if err != nil {
		v.log.error(file, "File could not be opened")
		return &meta{path: path, values: map[string]string{}}
	}
	if !ok {
		v.log.error(file.ln(errLine), "Invalid %s file entry, no ':' found", kind)
		return m
	}
	if caseList {
		m.typ = typeCaseList
	} else {
		m.typ = v.metaFileType(m)
		if m.typ == "" {
			return m
		}
	}
	typ := m.typ
	missing := false
	for _, f := range metaFieldMap[typ] {
		if f.required && !m.has(f.name) {
			v.log.error(file, "Missing field '%s' in %s file", f.name, kind)
			missing = true
		}
	}
	if missing {
		m.typ = ""
		return m
	}
	if _, required := hasField(typ, "stable_id"); required {
		alt, a := m.get("genetic_alteration_type")
		dt, d := m.get("datatype")
		id, s := m.get("stable_id")
		if a && d && s && !allowedProfiles[[3]string{alt, dt, id}] && !allowedProfiles[[3]string{alt, dt, "*"}] {
			v.log.error(file.because(id), "Invalid genetic_alteration_type, datatype, and stable_id combination: (%s, %s, %s). Please check your meta files.", alt, dt, id)
			m.typ = ""
			return m
		}
	}
	for _, k := range m.keys {
		if known, _ := hasField(typ, k); !known && k != "meta_file_type" {
			v.log.warning(file.because(k), "Unrecognized field in %s file", kind)
		}
	}
	if id, ok := m.get("cancer_study_identifier"); studyID != "" && ok && id != studyID {
		v.log.error(file.because(id), "Cancer study identifier is not consistent across files, expected '%s'", studyID)
		m.typ = ""
		return m
	}
	if typ == typeStudy {
		for _, f := range studyFieldMax {
			if val, ok := m.get(f.name); ok {
				if n := len([]rune(val)); n > f.max {
					v.log.error(file.because(val+" ("+itoa(n)+")"), "The maximum length of the '%s' value is %d", f.name, f.max)
				}
			}
		}
	}
	if typ == typeCNAContinuous || typ == typeCNALog2 {
		if s := m.values["show_profile_in_analysis_tab"]; s != "false" {
			v.log.error(file.because("show_profile_in_analysis_tab: "+s), "The 'show_profile_in_analysis_tab' setting must be 'false', as this is only applicable for CNA data of the DISCRETE type.")
		}
	}
	if typ == typeSeg || typ == typeGisticGenes {
		if g := m.values["reference_genome_id"]; g != "hg19" && g != "hg38" {
			v.log.error(file.because(g), "Reference_genome_id is not %s", "hg19 or hg38")
			m.typ = ""
		}
	}
	if typ == typeMutation || typ == typeMutationUncalled {
		if s, ok := m.get("swissprot_identifier"); ok && s != "name" && s != "accession" {
			v.log.error(file.because(s), "Invalid swissprot_identifier specification, must be either 'name' or 'accession'")
			m.typ = ""
		}
		if p, ok := m.get("gene_panel"); ok {
			v.log.warning(file.because("gene_panel: "+p), "Including the stable ID for gene panels in meta file might lead to incorrect results for samples that are profiled but nu mutations are called. Consider adding a column for mutation profile to gene panel matrix file")
		}
	}
	if !caseList && len(v.portal.genePanels) > 0 {
		if p, ok := m.get("gene_panel"); ok && p != "NA" {
			if _, known := v.portal.genePanels[p]; !known {
				v.log.error(file.because(p), "Gene panel ID is not in database. Please import this gene panel before loading study data.")
			}
		}
	}
	if typ == typeExpression {
		if id, ok := m.get("stable_id"); ok {
			v.rel.addExpression(id, path)
			if m.values["datatype"] == "Z-SCORE" {
				if src, ok := m.get("source_stable_id"); ok {
					v.rel.addZscoreSource(src, path)
				}
			}
		}
	}
	if typ == typeGSVAScores {
		v.rel.gsvaScoresFile = path
		if s, ok := m.get("source_stable_id"); ok {
			v.rel.gsvaScoresSource = s
		}
		if s, ok := m.get("stable_id"); ok {
			v.rel.gsvaScoresID = s
		}
	}
	if typ == typeGSVAPvalues {
		v.rel.gsvaPvaluesFile = path
		if s, ok := m.get("source_stable_id"); ok {
			v.rel.gsvaPvaluesSource = s
		}
	}
	v.log.info(file, "Validation of meta file complete")
	return m
}
