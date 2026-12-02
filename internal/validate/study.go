// Package validate checks a study directory before import, as
// cbioportal-core's validateData.py does, and prints the same messages in
// the same format with the same exit status. It covers part of what
// validateData.py checks; see docs/validator.md.
package validate

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Options says what to validate and against which portal.
type Options struct {
	StudyDir string
	// Portal is the portal information; nil skips the checks that need it
	// (validateData.py's -n).
	Portal *Portal
	// StrictMAF reports the mutation file's allele and validation column
	// checks as errors instead of warnings (validateData.py's -m).
	StrictMAF bool
	// HTML, when set, receives the HTML report validateData.py's
	// --html_table writes.
	HTML io.Writer
}

// validator holds the state of one study's validation.
type validator struct {
	log    *Log
	portal *Portal
	dir    string
	rel    relations

	definedSampleIDs    map[string]bool // nil: unknown
	definedSampleAttrs  map[string]bool
	patientsWithSamples map[string]bool

	// profiles are the meta files with a stable_id, in file order:
	// validateData.py's study_meta_dictionary.
	profiles    []*meta
	profileByID map[string]*meta
	strictMAF   bool
	// sequenced holds the samples of the _sequenced case list; nil when
	// there is none.
	sequenced map[string]bool
	// samplePanels maps a sample to its mutation gene panel, from the
	// gene panel matrix.
	samplePanels map[string]string
	// resourceDefs maps a resource id to the type of each definition of
	// it, from the resource definition file.
	resourceDefs map[string][]string
	// The header and gene sets of the first GSVA file, which the other
	// must match.
	gsvaHeader   []string
	gsvaFeatures []string
}

// relations collects the meta file fields that link profiles to each
// other, for checks across meta files.
type relations struct {
	expressionIDs     []string
	expressionFile    map[string]string
	zscoreSources     []string
	zscoreSourceFile  map[string]string
	gsvaScoresFile    string
	gsvaScoresSource  string
	gsvaScoresID      string
	gsvaPvaluesFile   string
	gsvaPvaluesSource string
}

func (r *relations) addExpression(id, file string) {
	if r.expressionFile == nil {
		r.expressionFile = map[string]string{}
	}
	if _, ok := r.expressionFile[id]; !ok {
		r.expressionIDs = append(r.expressionIDs, id)
	}
	r.expressionFile[id] = file
}

func (r *relations) addZscoreSource(id, file string) {
	if r.zscoreSourceFile == nil {
		r.zscoreSourceFile = map[string]string{}
	}
	if _, ok := r.zscoreSourceFile[id]; !ok {
		r.zscoreSources = append(r.zscoreSources, id)
	}
	r.zscoreSourceFile[id] = file
}

// Covered lists the meta file types whose data files this package checks.
// Data files of other types are listed as not checked.
var Covered = map[string]bool{
	typeSampleAttributes: true, typePatientAttributes: true, typeTimeline: true,
	typeCNADiscrete: true, typeCNALog2: true, typeCNAContinuous: true,
	typeExpression: true, typeMethylation: true,
	typeGenericAssayContinuous: true, typeGenericAssayBinary: true, typeGenericAssayCategory: true,
	typeMutation: true, typeMutationUncalled: true, typeGenePanelMatrix: true, typeMutSig: true,
	typeSeg: true, typeStructuralVariant: true, typeCNADiscreteLong: true,
	typeProtein: true, typeCancerType: true,
	typeResourcesDefinition: true, typeSampleResources: true, typePatientResources: true, typeStudyResources: true,
	typeGisticGenes: true, typeGSVAScores: true, typeGSVAPvalues: true,
}

// Study validates a study directory and writes the messages to w. It
// returns validateData.py's exit status: 0 valid, 1 errors, 2 not
// validated, 3 warnings.
func Study(opts Options, w io.Writer) (int, error) {
	if _, err := os.Stat(opts.StudyDir); err != nil {
		return 2, fmt.Errorf("directory cannot be found: %s", opts.StudyDir)
	}
	p := opts.Portal
	if p == nil {
		p = &Portal{version: "unknown -- skipped checks"}
		p.index()
		p.entrez = nil
	}
	v := &validator{log: newLog(opts.StudyDir), portal: p, dir: opts.StudyDir, strictMAF: opts.StrictMAF}
	v.log.keepAll = opts.HTML != nil
	if err := v.study(); err != nil {
		return 2, err
	}
	if err := v.log.Write(w); err != nil {
		return 2, err
	}
	if opts.HTML != nil {
		if err := v.log.WriteHTML(opts.HTML, opts.StudyDir, p.version); err != nil {
			return 2, err
		}
	}
	return v.log.ExitStatus(), nil
}

var metaName = regexp.MustCompile(`(?i)(\b|_)meta(\b|[_0-9])`)
var validStudyID = regexp.MustCompile(`^[a-z0-9_]+$`)

var referenceGenomes = map[string][3]string{
	"hg19": {"human", "GRCh37", "hg19"},
	"hg38": {"human", "GRCh38", "hg38"},
	"mm10": {"mouse", "GRCm38", "mm10"},
}

// dataFile is a meta file of the study with its data file check (nil when
// the meta file names no data file, or this package does not check it).
type dataFile struct {
	meta  *meta
	check checker
}

// metaFiles is process_metadata_files.
func (v *validator) metaFiles() (byType map[string][]dataFile, caseLists map[string]string, cancerType, studyID string, tags string, err error) {
	names, err := listDir(v.dir)
	if err != nil {
		return nil, nil, "", "", "", err
	}
	sort.Strings(names)
	var files []string
	for _, n := range names {
		if metaName.MatchString(n) && !strings.HasPrefix(n, "ONCOKB_IMPORT_BACKUP") && !strings.HasPrefix(n, ".") && !strings.HasSuffix(n, "~") {
			files = append(files, joinPath(v.dir, n))
		}
	}
	if len(files) == 0 {
		v.log.add(Critical, at{}, "No meta files found in %s. Please make sure the directory is the path to the folder containing the files.", v.dir)
	}
	byType = map[string][]dataFile{}
	caseLists = map[string]string{}
	var stableIDs []string
	var dataTypes []string
	globalCaseList := ""
	for _, path := range files {
		m := v.parseMeta(path, studyID, false)
		if m.typ == "" {
			continue
		}
		a := inFile(path)
		if gv, ok := m.get("geneset_def_version"); ok && v.portal.GenesetVersion != nil {
			if gv = strip(gv); gv != *v.portal.GenesetVersion {
				v.log.error(a.because(gv), "`geneset_def_version` is different from the geneset_version in the database")
			}
		}
		if id, ok := m.get("stable_id"); ok {
			id = strip(id)
			if id == "" || invalidIDChars.MatchString(id) {
				v.log.error(a.because(id), "`stable_id` is not valid (empty string or contains one or more illegal characters)")
			}
			if contains(stableIDs, id) {
				v.log.error(a.because(id), "stable_id repeated. It should be unique across all files in a directory")
			} else {
				stableIDs = append(stableIDs, id)
			}
			if v.profileByID == nil {
				v.profileByID = map[string]*meta{}
			}
			if prev, seen := v.profileByID[id]; seen {
				for i, pm := range v.profiles {
					if pm == prev {
						v.profiles[i] = m
					}
				}
			} else {
				v.profiles = append(v.profiles, m)
			}
			v.profileByID[id] = m
		}
		if dt, ok := m.get("datatype"); ok {
			dt = strings.ToLower(dt)
			if contains(dataTypes, dt) {
				if dt == "seg" {
					v.log.error(at{}, "datatype SEG is repeated. Only one segmentation file can be loaded.")
				}
			} else {
				dataTypes = append(dataTypes, dt)
			}
		}
		if id, ok := m.get("cancer_study_identifier"); ok && studyID == "" {
			studyID = id
			if id != "" && !validStudyID.MatchString(id) {
				v.log.error(a.because(id), "cancer_study_identifier is not valid. It should only contain lowercase letters, numbers, and underscores")
			}
		}
		if m.typ == typeStudy {
			if cancerType != "" {
				v.log.error(a, "Encountered a second meta_study file")
			} else {
				cancerType = m.values["type_of_cancer"]
				if strings.ToLower(m.values["add_global_case_list"]) == "true" {
					globalCaseList = path
				}
			}
			if g, ok := m.get("reference_genome"); ok {
				info, known := referenceGenomes[g]
				if !known {
					v.log.error(a.because(strip(g)), "Unknown reference genome defined. Should be one of ['hg19', 'hg38', 'mm10']")
				} else {
					v.log.info(a, "Setting reference genome to %s (%s, %s)", info[0], info[1], info[2])
					v.portal.species, v.portal.ncbiBuild = info[0], info[1]
				}
			} else {
				v.log.info(a, "No reference genome specified -- using default (hg19)")
			}
			if pmid, ok := m.get("pmid"); ok {
				if !m.has("citation") {
					v.log.warning(at{}, "Citation is required when providing a PubMed ID (pmid)")
				}
				if len([]rune(strip(pmid))) != len([]rune(strings.Join(strings.Fields(pmid), ""))) {
					v.log.error(at{}.because(strip(pmid)), "The PMID field in meta_study should not contain any embedded whitespace")
				}
				for e := range strings.SplitSeq(pmid, ",") {
					e = strip(e)
					if _, _, ok := pyInt(e); !ok {
						v.log.error(at{}.because(e), "The PMID field in meta_study should be a comma separated list of integers")
					}
				}
			}
			if t, ok := m.get("tags_file"); ok {
				tags = joinPath(v.dir, t)
			}
		}
		df := dataFile{meta: m}
		if known, _ := hasField(m.typ, "data_filename"); known && m.has("data_filename") {
			df.check = v.newCheck(m)
		}
		byType[m.typ] = append(byType[m.typ], df)
	}
	if studyID != "" && globalCaseList != "" {
		caseLists[studyID+"_all"] = globalCaseList
	}
	return byType, caseLists, cancerType, studyID, tags, nil
}

// newCheck returns the check for a meta file's data file, or a stand-in
// that reports the file as not checked.
func (v *validator) newCheck(m *meta) checker {
	switch m.typ {
	case typeSampleAttributes:
		return newClinical(v, m, false)
	case typePatientAttributes:
		return newClinical(v, m, true)
	case typeTimeline:
		return newTimeline(v, m)
	case typeCNADiscrete:
		return newDiscreteCNA(v, m)
	case typeCNALog2, typeCNAContinuous:
		return newContinuous(v, m, true)
	case typeExpression, typeMethylation:
		return newContinuous(v, m, false)
	case typeGenericAssayContinuous:
		return newGenericAssayContinuous(v, m)
	case typeGenericAssayBinary:
		return newGenericAssayBinary(v, m)
	case typeGenericAssayCategory:
		return newGenericAssayCategorical(v, m)
	case typeMutation, typeMutationUncalled:
		return newMutations(v, m)
	case typeGenePanelMatrix:
		return newGenePanelMatrix(v, m)
	case typeMutSig:
		return newMutSig(v, m)
	case typeSeg:
		return newSeg(v, m)
	case typeCNADiscreteLong:
		return newCNALong(v, m)
	case typeProtein:
		return newProtein(v, m)
	case typeGisticGenes:
		return newGisticGenes(v, m)
	case typeGSVAScores:
		return newGSVA(v, m, false)
	case typeGSVAPvalues:
		return newGSVA(v, m, true)
	case typeResourcesDefinition:
		return newResourceDefinitions(v, m)
	case typeSampleResources:
		return newResources(v, m, "SAMPLE")
	case typePatientResources:
		return newResources(v, m, "PATIENT")
	case typeStudyResources:
		return newResources(v, m, "STUDY")
	case typeCancerType:
		return newCancerTypes(v, m)
	case typeStructuralVariant:
		return newStructuralVariants(v, m)
	}
	return &notChecked{newBase(v, m)}
}

// notChecked stands in for the data file checks this package does not
// have yet.
type notChecked struct{ *base }

// validate checks one data file.
func (v *validator) validate(c checker) {
	if n, ok := c.(*notChecked); ok {
		v.log.info(n.at, "Not checked: the Go validator does not check %s files yet", n.meta.typ)
		return
	}
	v.run(c)
	if d, ok := c.(*featurewise); ok && d.meta.typ == typeCNADiscrete && d.meta.has("pd_annotations_filename") {
		v.run(newPDAnnotations(v, d.meta, d.featureLines))
	}
}

func shortNames(files []dataFile) string {
	var names []string
	for _, f := range files {
		if f.check != nil {
			names = append(names, f.check.b().short)
		}
	}
	return strings.Join(names, ", ")
}

// study is validate_study.
func (v *validator) study() error {
	p := v.portal
	if p.CancerTypes == nil {
		v.log.warning(at{}, "Skipping validations relating to cancer types defined in the portal")
	}
	if !p.genesKnown() {
		v.log.warning(at{}, "Skipping validations relating to gene identifiers and aliases defined in the portal")
	}
	if p.GeneSets == nil || p.GenesetVersion == nil {
		v.log.warning(at{}, "Skipping validations relating to gene set identifiers")
	}
	if p.genePanels == nil {
		v.log.warning(at{}, "Skipping validations relating to gene panel identifiers")
	}
	byType, caseLists, cancerType, studyID, tags, err := v.metaFiles()
	if err != nil {
		return err
	}
	if cancerType == "" {
		v.log.error(at{}, "Cancer type needs to be defined for a study. Verify that you have a study file and have defined the cancer type correctly.")
	}
	var studyTypes []string
	if cts, ok := byType[typeCancerType]; ok {
		if len(cts) > 1 {
			v.log.error(at{}.because(shortNames(cts)), "Multiple cancer type files detected")
		} else if c, ok := cts[0].check.(*cancerTypes); ok {
			v.validate(c)
			studyTypes = c.defined
		}
	}
	if _, ok := byType[typeStudy]; !ok {
		v.log.error(at{}, "No valid study file detected")
		return nil
	}
	if p.CancerTypes != nil && !p.CancerTypes[cancerType] && !contains(studyTypes, cancerType) {
		v.log.error(at{}.because(cancerType), "Cancer type of study is neither known to the portal nor defined in a cancer_type file")
	}

	samples, ok := byType[typeSampleAttributes]
	if !ok {
		v.log.error(at{}, "No sample attribute file detected")
		return nil
	}
	if len(samples) > 1 {
		v.log.error(at{}.because(shortNames(samples)), "Multiple sample attribute files detected")
	}
	var defined map[string]bool
	var last *clinical
	for _, s := range samples {
		c := s.check.(*clinical)
		v.validate(c)
		last = c
		if c.parsed {
			if defined == nil {
				defined = map[string]bool{}
			}
			for id := range c.sampleLines {
				defined[id] = true
			}
		}
	}
	if defined == nil {
		v.log.error(at{}, "Sample file could not be parsed. Please fix the problems found there first before continuing.")
		return nil
	}
	v.definedSampleIDs = defined
	v.definedSampleAttrs = last.defined
	v.patientsWithSamples = last.patientIDs

	if len(byType[typePatientAttributes]) > 1 {
		v.log.error(at{}.because(shortNames(byType[typePatientAttributes])), "Multiple patient attribute files detected")
	}
	if defs, ok := byType[typeResourcesDefinition]; ok {
		if len(defs) > 1 {
			v.log.error(at{}.because(shortNames(defs)), "Multiple resource definition files detected")
		}
		for _, f := range defs {
			if f.check != nil {
				v.validate(f.check)
				if d, ok := f.check.(*resourceDefinitions); ok {
					v.resourceDefs = d.types
				}
			}
		}
	}
	if res, ok := byType[typeSampleResources]; ok {
		if len(res) > 1 {
			v.log.error(at{}.because(shortNames(res)), "Multiple sample resources files detected")
		}
		parsed := false
		for _, f := range res {
			if f.check != nil {
				v.validate(f.check)
				parsed = parsed || f.check.b().parsed
			}
		}
		if !parsed {
			v.log.error(at{}, "Sample file could not be parsed. Please fix the problems found there first before continuing.")
			return nil
		}
	}
	if len(byType[typePatientResources]) > 1 {
		v.log.error(at{}.because(shortNames(byType[typePatientResources])), "Multiple patient resources files detected")
	}
	if tags != "" {
		v.studyTags(tags)
	}
	caseDir := joinPath(v.dir, "case_lists")
	if st, err := os.Stat(caseDir); err != nil || !st.IsDir() {
		v.log.info(at{}, "No directory named 'case_lists' found, so assuming no custom case lists.")
	} else {
		v.caseLists(caseDir, studyID, caseLists)
	}
	var types []string
	for t := range byType {
		types = append(types, t)
	}
	v.definedCaseLists(studyID, caseLists, types)

	if gp := byType[typeGenePanelMatrix]; len(gp) > 1 {
		v.log.error(at{}, "Multiple gene panel matrix files detected")
	} else if len(gp) == 1 && gp[0].check != nil {
		v.validate(gp[0].check)
	}
	sort.Strings(types)
	for _, t := range types {
		switch t {
		case typeCancerType, typeSampleAttributes, typeResourcesDefinition, typeSampleResources, typeGenePanelMatrix:
			continue
		}
		files := append([]dataFile(nil), byType[t]...)
		sort.SliceStable(files, func(i, j int) bool {
			return checkPath(files[i]) < checkPath(files[j])
		})
		for _, f := range files {
			if f.check != nil {
				v.validate(f.check)
			}
		}
	}
	v.dataRelations(byType)
	v.log.info(at{}, "Validation complete")
	return nil
}

func checkPath(f dataFile) string {
	if f.check == nil {
		return ""
	}
	return f.check.b().path
}

// listDir lists a directory's entries in the order the file system
// returns them, as Python's os.listdir does.
func listDir(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

var caseListCategories = []string{"all_cases_in_study", "all_cases_with_mutation_data", "all_cases_with_cna_data",
	"all_cases_with_log2_cna_data", "all_cases_with_methylation_data", "all_cases_with_mrna_array_data",
	"all_cases_with_mrna_rnaseq_data", "all_cases_with_rppa_data", "all_cases_with_microrna_data",
	"all_cases_with_mutation_and_cna_data", "all_cases_with_mutation_and_cna_and_mrna_data",
	"all_cases_with_gsva_data", "all_cases_with_sv_data", "other"}

// caseLists is processCaseListDirectory: it checks each case list and adds
// its stable id to ids.
func (v *validator) caseLists(dir, studyID string, ids map[string]string) {
	v.log.debug(at{}, "Validating case lists")
	names, err := listDir(dir)
	if err != nil {
		v.log.error(at{}, "Could not read the case list directory")
		return
	}
	var categories []string
	for _, n := range names {
		if strings.HasPrefix(n, ".") || strings.HasSuffix(n, "~") {
			continue
		}
		path := joinPath(dir, n)
		m := v.parseMeta(path, studyID, true)
		if m.typ == "" {
			continue
		}
		a := inFile(path)
		id := m.values["stable_id"]
		if !strings.HasPrefix(id, studyID+"_") {
			v.log.error(a.because(id), "Stable_id of case list does not start with the study id (%s) followed by an underscore", studyID)
		} else if prev, dup := ids[id]; dup {
			v.log.error(a.because(id+" (already defined in "+v.relTo(prev, parentDir(dir))+")"), "Multiple case lists with this stable_id defined in the study")
		} else {
			ids[id] = path
		}
		if cat, ok := m.get("case_list_category"); ok {
			if !contains(caseListCategories, cat) {
				v.log.error(a.because(cat), "Invalid case list category")
			}
			if contains(categories, cat) && cat != "other" {
				v.log.warning(a.because(cat), "Case list category already used in other case list. Both will be loaded")
			} else {
				categories = append(categories, cat)
			}
		}
		var unique, dups []string
		seen, dupSeen := map[string]bool{}, map[string]bool{}
		for s := range strings.SplitSeq(m.values["case_list_ids"], "\t") {
			s = strip(s)
			if !seen[s] {
				seen[s] = true
				unique = append(unique, s)
			} else if !dupSeen[s] {
				dupSeen[s] = true
				dups = append(dups, s)
			}
		}
		if len(dups) > 0 {
			v.log.warning(a.because(strings.Join(dups, ", ")), "Duplicate Sample ID in case list")
		}
		for _, s := range unique {
			if v.definedSampleIDs != nil && !v.definedSampleIDs[s] {
				v.log.error(a.because(s), "Sample ID not defined in clinical file")
			}
			if strings.Contains(s, " ") {
				v.log.error(a.because(s), "White space in sample id is not supported")
			}
		}
		if parts := strings.Split(id, "_"); parts[len(parts)-1] == "sequenced" {
			v.sequenced = map[string]bool{}
			for _, s := range unique {
				v.sequenced[s] = true
			}
		}
	}
	v.log.info(at{}, "Validation of case list folder complete")
}

func parentDir(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return "."
}

func (v *validator) relTo(path, base string) string {
	l := &Log{studyDir: base}
	return l.relPath(path)
}

// definedCaseLists is validate_defined_caselists.
func (v *validator) definedCaseLists(studyID string, ids map[string]string, types []string) {
	has := func(id string) bool { _, ok := ids[id]; return ok }
	if !has(studyID + "_all") {
		v.log.error(at{}, "No case list found with stable_id '%s', consider adding 'add_global_case_list: true' to the meta_study.txt file", studyID+"_all")
	}
	if contains(types, typeMutation) && !has(studyID+"_sequenced") {
		v.log.error(at{}, "No case list found with stable_id '%s', please add this case list to specify which samples are profiled for mutations. This is required for calculation of samples with mutations in OncoPrint and Study Summary.", studyID+"_sequenced")
	}
	if contains(types, typeCNADiscrete) && !has(studyID+"_cna") {
		v.log.error(at{}, "No case list found with stable_id '%s', please add this case list to specify which samples are profiled for mutations. This is required for calculation of samples with CNA in OncoPrint and Study Summary.", studyID+"_cna")
	}
	if contains(types, typeMutation) && contains(types, typeCNADiscrete) && !has(studyID+"_cnaseq") {
		v.log.warning(at{}, "No case list found with stable_id '%s', please add this case list to specify which samples are profiled for this data type. On the query page, this case list will be selected by default when both mutation and CNA data are available.", studyID+"_cnaseq")
	}
}

// studyTags is validateStudyTags: the tags file must be YAML or JSON.
func (v *validator) studyTags(path string) {
	a := inFile(path)
	v.log.debug(a, "Starting validation of study tags file")
	b, err := os.ReadFile(path)
	if err != nil {
		v.log.error(a, "File could not be opened")
		return
	}
	var x any
	if err := yaml.Unmarshal(b, &x); err != nil {
		v.log.error(a, "The file provided is not in YAML or JSON format")
		return
	}
	v.log.info(a, "Validation of study tags file complete.")
}

// dataRelations is validate_data_relations: profiles that name another
// profile as their source must find it in the study.
func (v *validator) dataRelations(byType map[string][]dataFile) {
	r := &v.rel
	quoted := func(ids []string) string { return "['" + strings.Join(ids, "', '") + "']" }
	for _, src := range r.zscoreSources {
		file := r.zscoreSourceFile[src]
		if _, ok := r.expressionFile[src]; !ok {
			v.log.error(inFile(file).because(src), "Invalid source_stable_id. Expected one of %s, which are stable ids of expression files in this study", quoted(r.expressionIDs))
		}
		for _, id := range r.expressionIDs {
			if file == r.expressionFile[id] && src == id {
				v.log.error(inFile(file).because(src), "Both source_stable_id and stable_id refers to the same profile")
			}
		}
	}
	_, pv := byType[typeGSVAPvalues]
	_, sc := byType[typeGSVAScores]
	if !pv && !sc {
		return
	}
	missing := false
	if !pv {
		v.log.error(at{}, "Required meta GSVA p-value file is missing")
		missing = true
	}
	if !sc {
		v.log.error(at{}, "Required meta GSVA score file is missing")
		missing = true
	}
	if _, ok := byType[typeExpression]; !ok {
		v.log.error(at{}, "Required meta expression file is missing.")
		missing = true
	}
	if missing {
		return
	}
	if _, ok := r.expressionFile[r.gsvaScoresSource]; !ok {
		v.log.error(inFile(r.gsvaScoresFile).because(r.gsvaScoresSource), "Invalid source_stable_id. Expected one of %s, which are stable ids of expression files in this study", quoted(r.expressionIDs))
	}
	if r.gsvaPvaluesSource != r.gsvaScoresID {
		v.log.error(inFile(r.gsvaPvaluesFile).because(r.gsvaPvaluesSource), "Invalid source_stable_id. Expected '%s', which is the stable id of the gsva score file in this study", r.gsvaScoresID)
	}
	if len(r.zscoreSources) == 0 {
		v.log.error(at{}, "Study contains GSVA data and is missing Z-Score expression file. Please add a Z-Score expression file calculated from the same expression file used to calculate GSVA scores")
	} else if _, ok := r.zscoreSourceFile[r.gsvaScoresSource]; !ok {
		v.log.error(inFile(r.gsvaScoresFile).because(r.gsvaScoresSource), "source_stable_id does not match source_stable_id from Z-Score expression files. Please make sure sure that Z-Score expression file is added for '%s'. Current Z-Score source stable ids found are %s.", r.gsvaScoresSource, quoted(r.zscoreSources))
	}
}
