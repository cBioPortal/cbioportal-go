package parser

import (
	"bufio"
	"bytes"
	"strings"
)

// ClinicalAttrMeta is one clinical attribute's metadata from a clinical file's
// `#`-prefixed header rows.
type ClinicalAttrMeta struct {
	AttrID           string
	Index            int    // the attribute's column in the file's header
	Column           string // the staging column holding the attribute's values
	DisplayName      string
	Description      string
	Datatype         string
	Priority         string
	PatientAttribute bool
}

// ParseAttributeMeta parses the metadata header of a clinical file. The rows,
// in order, are: `#`display-names, `#`descriptions, `#`datatypes, `#`priorities,
// (`#`attribute-types for MIXED), then the attribute-id header row.
// patientDefault is the attribute type for non-MIXED files. PATIENT_ID/SAMPLE_ID
// are relational keys and excluded.
func ParseAttributeMeta(path string, patientDefault bool) ([]ClinicalAttrMeta, error) {
	f, err := OpenText(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)

	var metaRows [][]string
	var header []string
	for {
		line, err := r.ReadString('\n')
		if len(line) == 0 && err != nil {
			break
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(trimmed, "#") {
			metaRows = append(metaRows, strings.Split(trimmed[1:], "\t"))
		} else {
			header = strings.Split(trimmed, "\t")
			break
		}
		if err != nil {
			break
		}
	}

	// Display names and descriptions are kept as written, surrounding
	// spaces included, as ImportClinicalData stores them.
	raw := func(row, col int) string {
		if row < len(metaRows) && col < len(metaRows[row]) {
			return metaRows[row][col]
		}
		return ""
	}
	get := func(row, col int) string { return strings.TrimSpace(raw(row, col)) }
	hasTypes := len(metaRows) >= 5

	trimmed := make([]string, len(header))
	for i, h := range header {
		trimmed[i] = strings.TrimSpace(h)
	}
	columns := SanitizeColumns(trimmed)
	var out []ClinicalAttrMeta
	for i, rawID := range header {
		attrID := strings.ToUpper(strings.TrimSpace(rawID))
		if attrID == "" || attrID == "PATIENT_ID" || attrID == "SAMPLE_ID" {
			continue
		}
		patientAttr := patientDefault
		if hasTypes {
			patientAttr = strings.EqualFold(get(4, i), "PATIENT")
		}
		out = append(out, ClinicalAttrMeta{
			AttrID:           attrID,
			Index:            i,
			Column:           columns[i],
			DisplayName:      displayName(raw(0, i), attrID),
			Description:      raw(1, i),
			Datatype:         firstNonEmpty(get(2, i), "STRING"),
			Priority:         firstNonEmpty(get(3, i), "1"),
			PatientAttribute: patientAttr,
		})
	}
	return out, nil
}

// displayName is the display name as written, or the attribute id when it
// is blank.
func displayName(name, attrID string) string {
	if strings.TrimSpace(name) == "" {
		return attrID
	}
	return name
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// MixedLevelColumns returns the header columns of a MIXED_ATTRIBUTES
// clinical file that belong to one level, in header order: PATIENT_ID and
// the patient attributes for the patient level; SAMPLE_ID, PATIENT_ID and
// the sample attributes for the sample level. ImportClinicalData reads the
// attribute type row to decide each attribute's level.
func MixedLevelColumns(path string, patient bool) ([]int, error) {
	attrs, err := ParseAttributeMeta(path, false)
	if err != nil {
		return nil, err
	}
	h, err := ReadHeader(path)
	if err != nil {
		return nil, err
	}
	keep := map[int]bool{}
	for i, col := range h.Columns {
		switch strings.ToUpper(col) {
		case "PATIENT_ID":
			keep[i] = true
		case "SAMPLE_ID":
			keep[i] = !patient
		}
	}
	for _, a := range attrs {
		if a.PatientAttribute == patient {
			keep[a.Index] = true
		}
	}
	out := make([]int, 0, len(keep))
	for i := range h.Columns {
		if keep[i] {
			out = append(out, i)
		}
	}
	return out, nil
}

// SelectColumns returns an Edit function for a BodyReader that keeps only
// the given columns of each data line, padding short lines with empty
// values.
func SelectColumns(keep []int) func(line []byte) []byte {
	return func(line []byte) []byte {
		end := len(line)
		for end > 0 && (line[end-1] == '\n' || line[end-1] == '\r') {
			end--
		}
		fields := bytes.Split(line[:end], []byte{'\t'})
		out := make([]byte, 0, len(line))
		for n, i := range keep {
			if n > 0 {
				out = append(out, '\t')
			}
			if i < len(fields) {
				out = append(out, fields[i]...)
			}
		}
		return append(out, line[end:]...)
	}
}
