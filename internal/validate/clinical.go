package validate

import (
	"regexp"
	"sort"
	"strings"
)

// The clinical files: validateData.py's ClinicalValidator and its sample
// and patient subclasses, plus the timeline files.

var clinicalNullValues = []string{"[not applicable]", "[not available]", "[pending]", "[discrepancy]", "[completed]", "[null]", "", "na"}

func isClinicalNull(s string) bool {
	return contains(clinicalNullValues, strings.ToLower(strip(s)))
}

var clinicalMetadataLines = []string{"display_name", "description", "datatype", "priority"}

type predefined struct {
	level    string // "0" sample, "1" patient, "" either
	datatype string // "" any
}

// predefinedAttributes are the attributes whose level and datatype
// cBioPortal fixes.
var predefinedAttributes = map[string]predefined{
	"AGE": {"1", "NUMBER"}, "CANCER_TYPE": {"", "STRING"}, "CANCER_TYPE_DETAILED": {"", "STRING"},
	"DFS_STATUS": {"1", "STRING"}, "DFS_MONTHS": {"1", "NUMBER"}, "DRIVER_MUTATIONS": {}, "ERG_FUSION_ACGH": {},
	"ETS_RAF_SPINK1_STATUS": {}, "GENDER": {"1", "STRING"}, "GLEASON_SCORE": {}, "HISTOLOGY": {"", "STRING"},
	"KNOWN_MOLECULAR_CLASSIFIER": {"", "STRING"}, "METASTATIC_SITE": {"0", "STRING"}, "MOUSE_STRAIN": {},
	"OS_STATUS": {"1", "STRING"}, "OS_MONTHS": {"1", "NUMBER"}, "OTHER_SAMPLE_ID": {"0", "STRING"},
	"PATIENT_DISPLAY_NAME": {"1", "STRING"}, "PRIMARY_SITE": {"0", "STRING"}, "SAMPLE_CLASS": {"0", "STRING"},
	"SAMPLE_DISPLAY_NAME": {"0", "STRING"}, "SAMPLE_TYPE": {"0", "STRING"}, "SERUM_PSA": {}, "SEX": {"1", "STRING"},
	"TMPRSS2_ERG_FUSION_STATUS": {}, "TUMOR_GRADE": {}, "TUMOR_SITE": {"1", "STRING"}, "TUMOR_STAGE_2009": {},
	"TUMOR_TISSUE_SITE": {"0", "STRING"}, "TUMOR_TYPE": {"0", "STRING"},
}

const bannedAttributeMessage = "%s is not allowed in data. MUTATION_COUNT and FRACTION_GENOME_ALTERED are calculated in cBioPortal"

var excelMonths = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

type clinical struct {
	*base
	patientLevel string // "0" for the sample file, "1" for the patient file
	attrDefs     []map[string]string
	defined      map[string]bool

	// sample file
	sampleLines map[string]int
	sampleOrder []string
	patientIDs  map[string]bool

	// patient file
	patientLines map[string]int
}

func newClinical(v *validator, m *meta, patient bool) *clinical {
	c := &clinical{base: newBase(v, m), defined: map[string]bool{}}
	c.requireOrder = false
	c.allowBlanks = true
	if patient {
		c.patientLevel = "1"
		c.required = []string{"PATIENT_ID"}
		c.patientLines = map[string]int{}
	} else {
		c.patientLevel = "0"
		c.required = []string{"SAMPLE_ID", "PATIENT_ID"}
		c.sampleLines = map[string]int{}
		c.patientIDs = map[string]bool{}
	}
	return c
}

func (c *clinical) patient() bool { return c.patientLevel == "1" }

func (c *clinical) topLines(lines []string) bool {
	log := c.log()
	if len(lines) == 0 {
		log.warning(c.atLine(), "No data type definition headers found in clinical data file")
		return false
	}
	if len(lines) != len(clinicalMetadataLines) {
		log.error(c.at, "%d comment lines at start of clinical data file, expected %d", len(lines), len(clinicalMetadataLines))
		return false
	}
	var defs []map[string]string
	invalid := false
	for li, line := range lines {
		row := fieldStrings(splitTabs([]byte(strings.TrimSuffix(line[1:], "\n")), nil))
		if defs == nil {
			defs = make([]map[string]string, len(row))
			for i := range defs {
				defs[i] = map[string]string{}
			}
		} else if len(row) != len(defs) {
			log.error(c.at.ln(li+1), "Varying numbers of columns in clinical header (%d, %d)", len(defs), len(row))
			return false
		}
		name := clinicalMetadataLines[li]
		for col, value := range row {
			a := c.at.ln(li + 1)
			if isClinicalNull(value) {
				log.error(a.colAt(col+1).because(value), "Empty %s field in clinical attribute definition", name)
				invalid = true
			}
			switch name {
			case "datatype":
				if value != "STRING" && value != "NUMBER" && value != "BOOLEAN" {
					// validateData.py misspells this message's column field,
					// so the column is not printed.
					log.error(a.because(value), "Invalid data type definition, must be one of [%s]", "STRING, NUMBER, BOOLEAN")
					invalid = true
				}
			case "priority":
				neg, digits, ok := pyInt(value)
				if ok {
					if n, big := intValue(neg, digits); !big && n < -1 || big && neg {
						ok = false
					}
				}
				if !ok {
					log.error(a.colAt(col+1).because(value), "Priority definition should be an integer, and should be greater than or equal to -1")
					invalid = true
				}
			}
			defs[col][name] = value
		}
	}
	c.attrDefs = defs
	return !invalid
}

func (c *clinical) header(cols []string) int {
	log := c.log()
	n := c.baseHeader(cols)
	if c.numCols != len(c.attrDefs) {
		log.error(c.atLine(), "Varying numbers of columns in clinical header (%d, %d)", len(c.attrDefs), len(c.cols))
		n++
	}
	for i, name := range c.cols {
		a := c.atLine().colAt(i + 1).because(name)
		if !isUpper(name) {
			log.error(a, "Attribute name not in upper case.")
		}
		if name == "PATIENT_ID" || name == "SAMPLE_ID" {
			if i < len(c.attrDefs) {
				c.attrDefs[i] = map[string]string{"datatype": "STRING"}
			}
			continue
		}
		if p, ok := predefinedAttributes[name]; ok {
			if p.level != "" && c.patientLevel != p.level {
				level := map[string]string{"0": "sample", "1": "patient"}[p.level]
				log.error(a, "Attribute must to be a %s-level attribute", level)
			}
			if p.datatype != "" && i < len(c.attrDefs) {
				if got := c.attrDefs[i]["datatype"]; got != p.datatype {
					log.error(c.at.ln(3).colAt(i+1).because(got), "%s definition for attribute '%s' must be %s", "datatype", name, p.datatype)
				}
			}
		}
		if name == "MUTATION_COUNT" || name == "FRACTION_GENOME_ALTERED" {
			// validateData.py logs this message without filling in its %s.
			log.error(a, "%s", bannedAttributeMessage)
		}
		c.defined[name] = true
	}
	if c.patient() {
		if i := indexOf(c.cols, "SAMPLE_ID"); i >= 0 {
			log.error(c.atLine().colAt(i).because("SAMPLE_ID"), "SAMPLE_ID column found in a patient attribute file")
		}
		if c.v.definedSampleAttrs != nil {
			for _, attr := range sortedKeys(c.defined) {
				if c.v.definedSampleAttrs[attr] {
					log.error(at{}.because(attr), "Clinical attribute is defined both as sample-level and as patient-level")
				}
			}
		}
		if !contains(c.cols, "OS_MONTHS") || !contains(c.cols, "OS_STATUS") {
			log.warning(c.at, "Columns OS_MONTHS and/or OS_STATUS not found. Overall survival analysis feature will not be available for this study.")
		}
		if !contains(c.cols, "DFS_MONTHS") || !contains(c.cols, "DFS_STATUS") {
			log.warning(c.at, "Columns DFS_MONTHS and/or DFS_STATUS not found. Disease free analysis feature will not be available for this study.")
		}
	}
	return n
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (c *clinical) line(fields [][]byte) {
	log := c.log()
	c.baseLine(fields)
	values := make([]string, len(c.cols))
	for i := range c.cols {
		if i < len(fields) {
			values[i] = strip(string(fields[i]))
		}
	}
	for i, name := range c.cols {
		value := values[i]
		a := c.atLine().colAt(i + 1).because(value)
		datatype := ""
		if i < len(c.attrDefs) {
			datatype = c.attrDefs[i]["datatype"]
		}
		switch {
		case isClinicalNull(value):
		case datatype == "NUMBER":
			if _, ok := pyFloat(value); !ok {
				ok2 := false
				if value[0] == '>' || value[0] == '<' {
					_, ok2 = pyFloat(value[1:])
				}
				if !ok2 {
					log.error(a.inColumn(name), "Value of numeric attribute is not a real number")
				}
			}
		case datatype == "BOOLEAN":
			if value != "TRUE" && value != "FALSE" {
				log.error(a.inColumn(name), "Value of boolean attribute must be one of [%s]", "TRUE, FALSE")
			}
		}
		if name == "PATIENT_ID" && isClinicalNull(value) {
			log.error(a, "Missing PATIENT_ID")
		}
		if (name == "PATIENT_ID" || name == "SAMPLE_ID") && invalidIDChars.MatchString(value) {
			log.error(a, "PATIENT_ID and SAMPLE_ID can only contain letters, numbers, points, underscores and/or hyphens")
		}
		if !strings.Contains(strings.ToLower(name), "date") && strings.Contains(value, "-") {
			parts := strings.Split(value, "-")
			if len(parts) == 2 && !strings.ContainsAny(value, ",.:;") &&
				(contains(excelMonths, strings.ToLower(parts[0])) || contains(excelMonths, strings.ToLower(parts[1]))) {
				log.error(a, "Date found when no date was expected. Please check if values are accidentally converted to dates by Excel. If this data is correct, add \"DATE\" to column name")
			}
		}
	}
	if c.patient() {
		c.patientLine(values)
	} else {
		c.sampleLine(values)
	}
}

const maxSampleIDLength = 63

func (c *clinical) sampleLine(values []string) {
	log := c.log()
	for i, name := range c.cols {
		value := values[i]
		a := c.atLine().colAt(i + 1)
		switch name {
		case "SAMPLE_ID":
			if isClinicalNull(value) {
				log.error(a.because(value), "Missing SAMPLE_ID")
				continue
			}
			if len([]rune(value)) > maxSampleIDLength {
				log.error(a.because(value), "SAMPLE_ID too long (%d character maximum)", maxSampleIDLength)
				continue
			}
			if prev, dup := c.sampleLines[value]; dup {
				cause := value + " (already defined on line " + itoa(prev) + ")"
				if strings.HasPrefix(value, "TCGA-") {
					log.warning(a.because(cause), "TCGA sample defined twice in clinical file, this line will be ignored assuming truncated barcodes")
				} else {
					log.error(a.because(cause), "Sample defined twice in clinical file")
				}
			} else {
				c.sampleLines[value] = c.lineNo
				c.sampleOrder = append(c.sampleOrder, value)
			}
		case "PATIENT_ID":
			c.patientIDs[value] = true
		}
	}
}

var survivalPrefix = map[string]bool{"0": true, "1": true}

func (c *clinical) patientLine(values []string) {
	log := c.log()
	deceased := false
	var osMonths *string
	for i, name := range c.cols {
		value := values[i]
		a := c.atLine().colAt(i + 1).because(value)
		lower := strings.ToLower(value)
		switch {
		case name == "PATIENT_ID":
			if prev, dup := c.patientLines[value]; dup {
				col := indexOf(c.cols, "PATIENT_ID") + 1
				log.error(c.atLine().colAt(col).because(value+" (already defined on line "+itoa(prev)+")"), "Patient defined multiple times in file")
			} else {
				c.patientLines[value] = c.lineNo
				if c.v.patientsWithSamples != nil && !c.v.patientsWithSamples[value] {
					log.warning(a, "Clinical data defined for a patient with no samples")
				}
			}
		case name == "OS_STATUS":
			if value == "1:DECEASED" {
				deceased = true
			} else if !contains(clinicalNullValues, lower) && !contains([]string{"LIVING", "DECEASED", "0:LIVING", "1:DECEASED"}, value) {
				log.error(a, "Value in OS_STATUS column is not LIVING, 0:LIVING, DECEASED or1:DECEASED")
			}
		case name == "DFS_STATUS":
			if !contains(clinicalNullValues, lower) && !contains([]string{"0:DiseaseFree", "1:Recurred/Progressed", "1:Recurred", "1:Progressed", "DiseaseFree", "Recurred/Progressed", "Recurred", "Progressed"}, value) {
				log.error(a, "Value in DFS_STATUS column is not 0:DiseaseFree, 1:Recurred/Progressed, 1:Recurred, 1:Progressed")
			}
		case name == "OS_MONTHS":
			v := value
			osMonths = &v
		case strings.HasSuffix(name, "_STATUS"):
			prefix := name[:len(name)-7]
			if contains(c.cols, prefix+"_MONTHS") {
				parts := strings.Split(lower, ":")
				if (len(parts) <= 1 || !survivalPrefix[parts[0]]) && !contains(clinicalNullValues, lower) {
					log.error(a, "Value in %s column should be formated like \"0:LIVING\" (status:lable) ", name)
				}
			}
		}
	}
	if deceased && (osMonths == nil || contains(clinicalNullValues, strings.ToLower(*osMonths))) {
		cause := "<none>"
		if osMonths != nil && *osMonths != "" {
			cause = *osMonths
		}
		log.warning(c.atLine().because(cause), "OS_MONTHS is not specified for deceased patient. Patient will be excluded from survival curve and month of death will not be shown on patient view timeline.")
	}
}

func (c *clinical) complete() {
	if c.patient() && len(c.v.patientsWithSamples) > 0 {
		for _, p := range sortedKeys(c.v.patientsWithSamples) {
			if _, ok := c.patientLines[p]; !ok {
				c.log().warning(c.at.because(p), "Missing clinical data for a patient associated with samples")
			}
		}
	}
	c.baseComplete()
}

// timeline is TimelineValidator.
type timeline struct{ *base }

var colorRegex = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

func newTimeline(v *validator, m *meta) *timeline {
	t := &timeline{newBase(v, m)}
	t.required = []string{"PATIENT_ID", "START_DATE", "STOP_DATE", "EVENT_TYPE"}
	t.allowBlanks = true
	return t
}

func (t *timeline) line(fields [][]byte) {
	t.baseLine(fields)
	for i, name := range t.cols {
		value := ""
		if i < len(fields) {
			value = strip(string(fields[i]))
		}
		a := t.atLine().colAt(i + 1).because(value)
		switch name {
		case "START_DATE":
			if !digitsOnly(strings.TrimLeft(value, "-")) {
				t.log().error(a, "Invalid START_DATE")
			}
		case "STYLE_COLOR":
			if !colorRegex.MatchString(value) {
				t.log().error(a, "Invalid STYLE_COLOR")
			}
		case "STYLE_SHAPE":
			if !contains([]string{"circle", "square", "triangle", "diamond", "star", "camera"}, strings.ToLower(value)) {
				t.log().error(a, "Invalid STYLE_SHAPE")
			}
		}
	}
}
