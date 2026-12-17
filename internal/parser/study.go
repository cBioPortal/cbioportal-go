package parser

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// metaFileName matches meta file names as cbioportal-core's importer
// (get_meta_filenames) does: "meta" after a word start or "_", followed by a
// word end, "_" or a digit, in any case.
var metaFileName = regexp.MustCompile(`(?i)(\b|_)meta(\b|[_0-9])`)

// IsMetaFile reports whether a study directory entry name is a meta file.
func IsMetaFile(name string) bool {
	return metaFileName.MatchString(name) && !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, "~")
}

// Layout is how a data file's rows are physically laid out.
type Layout int

const (
	// Record: one record per row (MAF, SV, SEG, clinical, timeline, panel matrix).
	Record Layout = iota
	// Headerless: one record per row, no header line (cancer type).
	Headerless
	// Matrix: gene/entity rows × one column per sample (CNA DISCRETE, expression…).
	Matrix
	// Other: not a genomic profile with tabular rows.
	Other
)

func (l Layout) String() string {
	switch l {
	case Record:
		return "Record"
	case Headerless:
		return "Headerless"
	case Matrix:
		return "Matrix"
	default:
		return "Other"
	}
}

// DataFile is a meta+data pair discovered in a study directory.
type DataFile struct {
	MetaPath           string
	DataPath           string
	AlterationType     string
	Datatype           string
	StableID           string
	ProfileName        string
	ProfileDescription string
	ShowInAnalysis     string
	GenericAssayType   string
	Namespaces         string
	GenePanel          string
	PatientLevel       string
	PivotThreshold     string
	SortOrder          string
	// SourceStableID is the profile a Z-score or gene set profile is
	// computed from (source_stable_id).
	SourceStableID string
	// Description and ReferenceGenomeID are a segment file's description
	// and reference_genome_id.
	Description       string
	ReferenceGenomeID string
	// VariantClassificationFilter is the MAF meta file's
	// variant_classification_filter (the Variant_Classification values the
	// importer leaves out) as a JSON array, or empty when the file has no
	// such key and the default filter applies.
	VariantClassificationFilter string
	// EntityMetaProperties are the meta file's generic_entity_meta_properties:
	// the generic assay property columns, named as listed.
	EntityMetaProperties []string
	Layout               Layout
	StageSlug            string
	// ClinicalLevel is "PATIENT" or "SAMPLE" for a file standing for one
	// level of a MIXED_ATTRIBUTES clinical file (see splitMixedClinical),
	// and empty otherwise.
	ClinicalLevel string
	// ImportSeq is the meta file's position in directory order, the order in
	// which cbioportal-core's importer takes files of the same kind.
	ImportSeq int
}

// MatrixShape splits the file's header into identifier and sample columns;
// a generic assay file's listed property columns are identifiers too.
func (d *DataFile) MatrixShape(columns []string) MatrixShape {
	return ShapeWithFeatures(columns, d.EntityMetaProperties)
}

// IsPatientLevel reports whether a generic assay file's columns are patient
// ids (patient_level: true in its meta file).
func (d *DataFile) IsPatientLevel() bool {
	return strings.EqualFold(strings.TrimSpace(d.PatientLevel), "true")
}

// IsMolecularProfile reports whether this is a molecular genetic profile (has a
// stable id and a genomic alteration type) vs clinical/cancer-type/panel data.
// Segment files are not, even with a stable_id in their meta file:
// ImportCopyNumberSegmentData stores no genetic profile.
func (d *DataFile) IsMolecularProfile() bool {
	if d.StableID == "" || strings.EqualFold(d.Datatype, "SEG") {
		return false
	}
	switch strings.ToUpper(d.AlterationType) {
	case "CLINICAL", "CANCER_TYPE", "GENE_PANEL_MATRIX", "GISTIC_GENES_AMP", "GISTIC_GENES_DEL", "MUTSIG", "RESOURCE":
		return false
	}
	return true
}

// Study is a discovered study: its identifier, meta_study fields, and files.
type Study struct {
	Dir     string
	StudyID string
	Meta    map[string]string
	Files   []DataFile
	// Warnings are problems with the study's files that left a file out,
	// such as a meta file naming a data file that does not exist.
	Warnings []string
	// ProductionRules is set by UseProductionRules.
	ProductionRules bool
}

// UseProductionRules makes the study load as cBioPortal's production import
// (knowledgesystems/pipelines) loads it, which takes steps cbioportal-core
// does not: every data_mutations* file loads into the mutation profile (see
// extraMutationFiles), and the transform adds CANCER_TYPE and
// CANCER_TYPE_DETAILED from each sample's ONCOTREE_CODE when the study's
// files lack them.
func (s *Study) UseProductionRules() error {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return err
	}
	s.Files = append(s.Files, extraMutationFiles(s.Dir, entries, s.Files)...)
	s.ProductionRules = true
	return nil
}

// missingDataFile is the warning for a meta file whose data file is
// missing; the meta file is left out.
func missingDataFile(metaPath, dataName string) string {
	return fmt.Sprintf("%s names the data file %s, which does not exist; it was left out", filepath.Base(metaPath), dataName)
}

// lfsPointer starts a Git LFS pointer file: what a datahub checkout holds
// in place of a data file until git lfs pull fetches it.
const lfsPointer = "version https://git-lfs.github.com/spec/"

// ConfinedPath joins a file name that study files give to the study
// directory dir. It fails when the name is absolute, climbs out of dir with
// "..", or reaches a file outside dir through a symbolic link.
func ConfinedPath(dir, name string) (string, error) {
	outside := func() (string, error) {
		return "", fmt.Errorf("%q is outside the study directory", name)
	}
	if name == "" || filepath.IsAbs(name) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) {
		return outside()
	}
	path := filepath.Join(dir, name)
	if !within(dir, path) {
		return outside()
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		// A file that does not exist cannot be read, so it leaks nothing.
		return path, nil
	}
	if !within(realDir, realPath) {
		return outside()
	}
	return path, nil
}

// within reports whether path is dir or lies under it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// studyDataFile is the path of the data file a meta file names, or the
// warning for a file that is outside the study, missing or not fetched.
func studyDataFile(dir, metaPath, dataName string) (string, string) {
	path, err := ConfinedPath(dir, dataName)
	if err != nil {
		return "", fmt.Sprintf("%s names the data file %s, which is outside the study directory; it was left out", filepath.Base(metaPath), dataName)
	}
	return path, unreadableDataFile(metaPath, path, dataName)
}

// unreadableDataFile is the warning for a data file that is missing, or
// is only a Git LFS pointer; "" when the file can be imported.
func unreadableDataFile(metaPath, dataPath, dataName string) string {
	f, err := os.Open(dataPath)
	if err != nil {
		return missingDataFile(metaPath, dataName)
	}
	defer f.Close()
	head := make([]byte, len(lfsPointer))
	if n, _ := io.ReadFull(f, head); n == len(head) && string(head) == lfsPointer {
		return fmt.Sprintf("%s is a Git LFS pointer, not the data (run git lfs pull in the checkout); it was left out", dataName)
	}
	return ""
}

func classify(at, dt string) (Layout, string) {
	up := strings.ToUpper(at)
	udt := strings.ToUpper(dt)
	switch {
	case up == "CANCER_TYPE":
		return Headerless, "type_of_cancer"
	case up == "MUTATION_EXTENDED":
		return Record, "mutation_extended"
	case up == "MUTATION_UNCALLED":
		return Record, "mutation_uncalled"
	case up == "STRUCTURAL_VARIANT":
		return Record, "structural_variant"
	case up == "COPY_NUMBER_ALTERATION" && udt == "SEG":
		return Record, "cna_seg"
	case up == "COPY_NUMBER_ALTERATION" && udt == "DISCRETE_LONG":
		return Record, "cna_discrete_long"
	case up == "COPY_NUMBER_ALTERATION":
		return Matrix, "cna_matrix"
	case up == "CLINICAL" && udt == "PATIENT_ATTRIBUTES":
		return Record, "clinical_patient"
	case up == "CLINICAL" && udt == "SAMPLE_ATTRIBUTES":
		return Record, "clinical_sample"
	case up == "CLINICAL" && udt == "MIXED_ATTRIBUTES":
		return Record, "clinical_mixed"
	case up == "CLINICAL" && udt == "TIMELINE":
		return Record, "timeline"
	case up == "GENE_PANEL_MATRIX":
		return Record, "gene_panel_matrix"
	case up == "GISTIC_GENES_AMP" || up == "GISTIC_GENES_DEL":
		return Record, "gistic"
	case up == "MUTSIG":
		// Header names collide case-insensitively (N vs n), so MutSig is
		// staged by a dedicated reader rather than schema-on-read.
		return Other, "mutsig"
	}
	switch up {
	case "MRNA_EXPRESSION", "MICRO_RNA_EXPRESSION", "METHYLATION", "PROTEIN_LEVEL",
		"PROTEIN_ARRAY_PROTEIN_LEVEL", "GENESET_SCORE", "GENERIC_ASSAY",
		"RNA_EXPRESSION", "PHOSPHORYLATION":
		return Matrix, strings.ToLower(up) + "_matrix"
	}
	return Other, strings.ToLower(up) + "_" + strings.ToLower(udt)
}

// Scan discovers a study directory: pairs meta files with data files, reads
// meta_study.txt, and classifies each data file.
func Scan(dir string) (*Study, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var metas []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && IsMetaFile(n) {
			metas = append(metas, filepath.Join(dir, n))
		}
	}
	sort.Strings(metas)
	seq := DirOrder(dir)

	s := &Study{Dir: dir, Meta: map[string]string{}}
	for _, mp := range metas {
		meta, err := ReadMeta(mp)
		if err != nil {
			return nil, err
		}
		if s.StudyID == "" {
			if id := meta.Get("cancer_study_identifier"); id != "" {
				s.StudyID = id
			}
		}
		if filepath.Base(mp) == "meta_study.txt" {
			s.Meta = meta.Fields
		}
		at, dt, dataName := meta.Get("genetic_alteration_type"), meta.Get("datatype"), meta.Get("data_filename")
		if rt := meta.Get("resource_type"); at == "" && rt != "" && dataName != "" {
			// Resource files (meta_resource_*) carry resource_type instead of
			// genetic_alteration_type/datatype.
			dataPath, w := studyDataFile(dir, mp, dataName)
			if w != "" {
				s.Warnings = append(s.Warnings, w)
			} else {
				s.Files = append(s.Files, DataFile{
					MetaPath: mp, DataPath: dataPath, AlterationType: "RESOURCE", Datatype: strings.ToUpper(rt),
					Layout: Record, StageSlug: "resource_" + strings.ToLower(rt), ImportSeq: seq[filepath.Base(mp)],
				})
			}
			continue
		}
		if at == "" || dt == "" || dataName == "" {
			continue
		}
		dataPath, w := studyDataFile(dir, mp, dataName)
		if w != "" {
			s.Warnings = append(s.Warnings, w)
			continue
		}
		layout, slug := classify(at, dt)
		s.Files = append(s.Files, DataFile{
			MetaPath:                    mp,
			DataPath:                    dataPath,
			AlterationType:              at,
			Datatype:                    dt,
			StableID:                    meta.Get("stable_id"),
			ProfileName:                 meta.Get("profile_name"),
			ProfileDescription:          strings.ReplaceAll(meta.Get("profile_description"), "\t", " "),
			ShowInAnalysis:              meta.Get("show_profile_in_analysis_tab"),
			GenericAssayType:            meta.Get("generic_assay_type"),
			Namespaces:                  meta.Get("namespaces"),
			GenePanel:                   meta.Get("gene_panel"),
			PatientLevel:                meta.Get("patient_level"),
			PivotThreshold:              meta.Get("pivot_threshold_value"),
			SortOrder:                   meta.Get("value_sort_order"),
			SourceStableID:              meta.Get("source_stable_id"),
			Description:                 meta.Get("description"),
			ReferenceGenomeID:           meta.Get("reference_genome_id"),
			VariantClassificationFilter: variantClassificationFilter(meta),
			EntityMetaProperties:        splitList(meta.Get("generic_entity_meta_properties")),
			Layout:                      layout,
			StageSlug:                   slug,
			ImportSeq:                   seq[filepath.Base(mp)],
		})
	}
	if s.StudyID == "" {
		s.StudyID = filepath.Base(dir)
	}
	s.Files = splitMixedClinical(s.Files)
	return s, nil
}

// splitMixedClinical replaces each MIXED_ATTRIBUTES clinical file with two
// entries for the same file, one staged as sample data and one as patient
// data, each reading only the columns of its level: ImportClinicalData
// stores a mixed file's sample attributes with its samples and its
// patient attributes with its patients.
func splitMixedClinical(files []DataFile) []DataFile {
	out := make([]DataFile, 0, len(files))
	for _, f := range files {
		if f.StageSlug != "clinical_mixed" {
			out = append(out, f)
			continue
		}
		sample, patient := f, f
		sample.StageSlug, sample.ClinicalLevel = "clinical_sample", "SAMPLE"
		patient.StageSlug, patient.ClinicalLevel = "clinical_patient", "PATIENT"
		out = append(out, sample, patient)
	}
	return out
}

// extraMutationFiles returns the study's other mutation files, loaded into
// the profile of its mutation meta file. cBioPortal's production import
// loads every file whose name starts with data_mutations with the study's
// one mutation meta file, whatever that file's data_filename says, so a
// MAF split into data_mutations.txt, data_mutations_1.txt and so on loads
// whole. cbioportal-core loads only the file the meta file names. Uncalled mutations (data_mutations_uncalled*) have a profile of
// their own, and *_normals.txt files are not loaded.
func extraMutationFiles(dir string, entries []os.DirEntry, files []DataFile) []DataFile {
	var mutations *DataFile
	named := map[string]bool{}
	for i := range files {
		named[filepath.Base(files[i].DataPath)] = true
		if mutations == nil && files[i].StageSlug == "mutation_extended" {
			mutations = &files[i]
		}
	}
	if mutations == nil {
		return nil
	}
	var out []DataFile
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || named[n] || !strings.HasPrefix(n, "data_mutations") ||
			strings.HasPrefix(n, "data_mutations_uncalled") || strings.HasSuffix(n, "_normals.txt") {
			continue
		}
		f := *mutations
		f.DataPath = filepath.Join(dir, n)
		out = append(out, f)
	}
	return out
}

// DirOrder maps the entries of a directory to their position in directory
// order, unsorted, as Python's os.listdir returns them: cbioportal-core's
// importer takes a study's meta files and case lists in that order.
func DirOrder(dir string) map[string]int {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	out := make(map[string]int, len(names))
	for i, n := range names {
		out[n] = i
	}
	return out
}

// splitList splits a comma-separated meta value, dropping empty items.
func splitList(v string) []string {
	var out []string
	for _, x := range strings.Split(strings.TrimSpace(v), ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// variantClassificationFilter reads a meta file's
// variant_classification_filter as GeneticProfileReader does: the value
// split on commas (Java's String.split, which drops trailing empty parts),
// each part trimmed. The result is a JSON array, or empty without the key.
func variantClassificationFilter(meta *MetaFile) string {
	v, ok := meta.Fields["variant_classification_filter"]
	if !ok {
		return ""
	}
	parts := strings.Split(v, ",")
	for len(parts) > 1 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if v != "" && len(parts) == 1 && parts[0] == "" {
		parts = nil
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	b, _ := json.Marshal(append([]string{}, parts...))
	return string(b)
}
