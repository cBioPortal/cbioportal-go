package validate

import (
	"encoding/json"
	"strings"
)

// resourceNulls are the values a resource file treats as empty (compared
// in lower case).
var resourceNulls = []string{"[not applicable]", "[not available]", "[pending]", "[discrepancy]", "[completed]", "[null]", "", "na"}

func resourceNull(v string) bool { return contains(resourceNulls, strings.ToLower(strip(v))) }

// cells calls fn for each column of a line, with the stripped value ("" past
// the end of the line).
func cells(f *base, fields [][]byte, fn func(i int, col, v string)) {
	for i, col := range f.cols {
		v := ""
		if i < len(fields) {
			v = strip(string(fields[i]))
		}
		fn(i, col, v)
	}
}

// resourceDefinitions is ResourceDefinitionValidator.
type resourceDefinitions struct {
	*base
	types map[string][]string // resource id → its types, one per line
}

func newResourceDefinitions(v *validator, m *meta) *resourceDefinitions {
	f := newBase(v, m)
	f.required = []string{"RESOURCE_ID", "RESOURCE_TYPE", "DISPLAY_NAME"}
	f.requireOrder = false
	f.allowBlanks = true
	return &resourceDefinitions{base: f, types: map[string][]string{}}
}

func (r *resourceDefinitions) line(fields [][]byte) {
	r.baseLine(fields)
	id, typ := "", ""
	cells(r.base, fields, func(i int, col, v string) {
		a := r.atLine().colAt(i + 1).because(v)
		switch col {
		case "RESOURCE_ID":
			if resourceNull(v) {
				r.log().error(a, "Missing RESOURCE_ID")
			} else {
				id = v
			}
		case "RESOURCE_TYPE":
			switch {
			case resourceNull(v):
				r.log().error(a, "Missing RESOURCE_TYPE")
			case v != "SAMPLE" && v != "PATIENT" && v != "STUDY":
				r.log().error(a, "RESOURCE_TYPE is not one of the following : SAMPLE, PATIENT or STUDY")
			default:
				typ = v
			}
		case "DISPLAY_NAME":
			if resourceNull(v) {
				r.log().error(a, "Missing DISPLAY_NAME")
			}
		case "OPEN_BY_DEFAULT":
			if l := strings.ToLower(v); l != "true" && l != "false" {
				r.log().error(a, "wrong value of OPEN_BY_DEFAULT, should be true or false")
			}
		case "PRIORITY":
			if _, _, ok := pyInt(v); !ok {
				r.log().error(a, "wrong value of PRIORITY, the value should be integer")
			}
		case "CUSTOM_METADATA":
			if v != "" && !resourceNull(v) && !json.Valid([]byte(v)) {
				r.log().error(a, "Invalid JSON in CUSTOM_METADATA column.")
			}
		}
	})
	r.types[id] = append(r.types[id], typ)
}

// pyURLOK is ResourceValidator.url_validator: Python's urlparse finds a
// scheme and a network location.
func pyURLOK(u string) bool {
	u = strings.TrimLeft(u, "\x00\x01\x02\x03\x04\x05\x06\x07\x08\t\n\x0b\x0c\r\x0e\x0f\x10\x11\x12\x13\x14\x15\x16\x17\x18\x19\x1a\x1b\x1c\x1d\x1e\x1f ")
	u = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(u)
	i := strings.IndexByte(u, ':')
	if i <= 0 {
		return false
	}
	c := u[0]
	if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
		return false
	}
	for j := 0; j < i; j++ {
		c := u[j]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	rest := u[i+1:]
	if !strings.HasPrefix(rest, "//") {
		return false
	}
	netloc := rest[2:]
	if k := strings.IndexAny(netloc, "/?#"); k >= 0 {
		netloc = netloc[:k]
	}
	if strings.Contains(netloc, "[") != strings.Contains(netloc, "]") {
		return false
	}
	return netloc != ""
}

// resources is ResourceValidator with its sample, patient and study
// variants.
type resources struct {
	*base
	level   string // SAMPLE, PATIENT or STUDY
	seen    map[string]bool
	samples map[string]bool
}

func newResources(v *validator, m *meta, level string) *resources {
	f := newBase(v, m)
	switch level {
	case "SAMPLE":
		f.required = []string{"SAMPLE_ID", "PATIENT_ID", "RESOURCE_ID", "URL"}
	case "PATIENT":
		f.required = []string{"PATIENT_ID", "RESOURCE_ID", "URL"}
	default:
		f.required = []string{"RESOURCE_ID", "URL"}
	}
	f.requireOrder = false
	f.allowBlanks = true
	return &resources{base: f, level: level, seen: map[string]bool{}, samples: map[string]bool{}}
}

func (r *resources) line(fields [][]byte) {
	r.baseLine(fields)
	cells(r.base, fields, func(i int, col, v string) {
		a := r.atLine().colAt(i + 1).because(v)
		switch col {
		case "RESOURCE_ID":
			if resourceNull(v) {
				r.log().error(a, "Missing RESOURCE_ID")
			}
			if _, ok := r.v.resourceDefs[v]; !ok {
				r.log().error(a, "RESOURCE_ID is not defined in resource definition file")
			}
		case "URL":
			if !pyURLOK(v) {
				r.log().error(a.inColumn(col), "Value of resource is not an url, url should start with http or https")
			}
		case "PATIENT_ID":
			if resourceNull(v) {
				r.log().error(a, "Missing PATIENT_ID")
			}
		}
		if (col == "PATIENT_ID" || col == "SAMPLE_ID") && invalidIDChars.MatchString(v) {
			r.log().error(a, "PATIENT_ID and SAMPLE_ID can only contain letters, numbers, points, underscores and/or hyphens")
		}
	})

	level := strings.ToLower(r.level)
	var id, who, url string
	cells(r.base, fields, func(i int, col, v string) {
		a := r.atLine().colAt(i + 1)
		if col == "RESOURCE_ID" {
			if types, ok := r.v.resourceDefs[v]; !ok || !contains(types, r.level) {
				r.log().error(a.because(v), "RESOURCE_ID for %s resource is not defined correctly in resource definition file", level)
			}
			if types := r.v.resourceDefs[v]; len(types) > 1 {
				r.log().warning(a.because(pyList(types)), "RESOURCE_ID for %s resource has been used by more than one RESOURCE_TYPE", level)
			}
			id = v
		}
		switch {
		case r.level == "SAMPLE" && col == "SAMPLE_ID":
			if resourceNull(v) {
				r.log().error(a.because(v), "Missing SAMPLE_ID")
				return
			}
			r.samples[v] = true
			who = v
		case r.level == "PATIENT" && col == "PATIENT_ID":
			who = v
		case r.level == "STUDY":
			// validateData.py sets the study resource's id from every
			// column, so the last one is what it compares.
			id = v
		}
		if col == "URL" {
			url = v
		}
	})
	key := id + "\x00" + who + "\x00" + url
	if r.seen[key] {
		r.log().error(r.atLine(), "Duplicated resources found")
	} else {
		r.seen[key] = true
	}
}

// pyList is Python's str() of a list of strings.
func pyList(vals []string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = pyRepr(v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
