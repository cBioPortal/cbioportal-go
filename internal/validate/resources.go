package validate

import (
	"sort"
	"strconv"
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
	// contracts maps a resource id to the metadata keys its
	// CUSTOM_METADATA contract declares. A resource without a usable
	// contract is not in it.
	contracts map[string]map[string]bool
}

func newResourceDefinitions(v *validator, m *meta) *resourceDefinitions {
	f := newBase(v, m)
	f.required = []string{"RESOURCE_ID", "RESOURCE_TYPE", "DISPLAY_NAME"}
	f.requireOrder = false
	f.allowBlanks = true
	return &resourceDefinitions{base: f, types: map[string][]string{}, contracts: map[string]map[string]bool{}}
}

func (r *resourceDefinitions) line(fields [][]byte) {
	r.baseLine(fields)
	id, typ := "", ""
	var declared map[string]bool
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
			if v == "" || resourceNull(v) {
				return
			}
			contract, err := pyJSONLoads(v)
			if err != nil {
				r.log().error(a, "Invalid JSON in CUSTOM_METADATA column.")
				return
			}
			ok := r.checkContract(contract, r.atLine().colAt(i+1))
			if ok {
				declared, ok = contractKeys(contract)
			}
			if !ok {
				// validateData.py stops checking the contract with a
				// Python error, which it reports as this.
				r.log().error(a, "Error processing CUSTOM_METADATA column.")
			}
		}
	})
	if declared != nil && id != "" {
		r.contracts[id] = declared
	}
	r.types[id] = append(r.types[id], typ)
}

// The keys a CUSTOM_METADATA field entry may have, sorted as Python sorts
// them for the message, and the types a field may declare.
var (
	contractFieldKeys  = []string{"description", "filterable", "key", "label", "type", "visibleByDefault"}
	contractFieldTypes = []string{"number", "string"}
)

// checkContract is checkCustomMetadataContract: it checks the shape of a
// parsed CUSTOM_METADATA contract. It returns false where validateData.py
// stops with a Python error: a field type that is a list or an object.
func (r *resourceDefinitions) checkContract(contract any, a at) bool {
	d, isDict := contract.(*pyDict)
	if !isDict {
		r.log().error(a.because(pyPrefix(pyValueStr(contract), 80)), "CUSTOM_METADATA must be a JSON object.")
		return true
	}
	fields, ok := d.get("fields")
	if !ok {
		keys := append([]string(nil), d.keys...)
		sort.Strings(keys)
		cause := strings.Join(keys, ", ")
		if cause == "" {
			cause = "(empty object)"
		}
		r.log().error(a.because(cause), "CUSTOM_METADATA has no 'fields' key, so the portal will ignore it.")
		return true
	}
	list, isList := fields.([]any)
	if !isList {
		r.log().error(a.because(pyTypeName(fields)), "CUSTOM_METADATA 'fields' must be a list.")
		return true
	}
	for n, e := range list {
		entry := "entry " + strconv.Itoa(n+1)
		field, isDict := e.(*pyDict)
		if !isDict {
			r.log().error(a.because(entry+": "+pyPrefix(pyValueStr(e), 60)), "CUSTOM_METADATA field entry must be a JSON object.")
			continue
		}
		key, hasKey := field.get("key")
		if !pyTruthy(key) {
			r.log().error(a.because(entry), "CUSTOM_METADATA field entry has no 'key', so it cannot be matched to any metadata column.")
		}
		// field.get('key', 'entry N'): the key's value when the entry has one.
		name := entry
		if hasKey {
			name = pyValueStr(key)
		}
		if t, has := field.get("type"); has && t != nil {
			if !pyHashable(t) {
				return false
			}
			if s, isStr := t.(string); !isStr || !contains(contractFieldTypes, s) {
				r.log().error(a.because(name+": '"+pyValueStr(t)+"'"), "CUSTOM_METADATA field 'type' must be one of %s.", strings.Join(contractFieldTypes, ", "))
			}
		}
		for _, flag := range []string{"filterable", "visibleByDefault"} {
			if v, has := field.get(flag); has {
				if _, isBool := v.(bool); !isBool {
					r.log().error(a.because(name+": '"+pyValueStr(v)+"'"), "CUSTOM_METADATA field '%s' must be true or false.", flag)
				}
			}
		}
		var unknown []string
		for _, k := range field.keys {
			if !contains(contractFieldKeys, k) {
				unknown = append(unknown, k)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			r.log().error(a.because(name+": "+strings.Join(unknown, ", ")), "CUSTOM_METADATA field has keys that are not part of the contract format: %s. Remove them.", strings.Join(contractFieldKeys, ", "))
		}
	}
	return true
}

// contractKeys is declaredKeys: the metadata keys a contract declares, or
// nil when the contract is not an object with a 'fields' list. It returns
// false where validateData.py stops with a Python error: a key that is a
// list or an object. Keys that are not text never match a metadata key,
// so they are left out.
func contractKeys(contract any) (map[string]bool, bool) {
	d, isDict := contract.(*pyDict)
	if !isDict {
		return nil, true
	}
	fields, _ := d.get("fields")
	list, isList := fields.([]any)
	if !isList {
		return nil, true
	}
	keys := map[string]bool{}
	for _, e := range list {
		field, isDict := e.(*pyDict)
		if !isDict {
			continue
		}
		key, _ := field.get("key")
		if !pyTruthy(key) {
			continue
		}
		if !pyHashable(key) {
			return nil, false
		}
		if s, isStr := key.(string); isStr {
			keys[s] = true
		}
	}
	return keys, true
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
	// metadataKeys maps a resource id to the keys its METADATA values
	// carried, each with the first line it appeared on. They are checked
	// against the resource's contract once the file is read.
	metadataKeys map[string]map[string]int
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
	return &resources{base: f, level: level, seen: map[string]bool{}, samples: map[string]bool{},
		metadataKeys: map[string]map[string]int{}}
}

// metadata checks a METADATA value: it must be a JSON object. The keys of
// an object are remembered for checkContracts.
func (r *resources) metadata(fields [][]byte, i int, v string) {
	if v == "" || resourceNull(v) {
		return
	}
	a := r.atLine().colAt(i + 1).because(pyPrefix(v, 80))
	parsed, err := pyJSONLoads(v)
	if err != nil {
		r.log().error(a, "METADATA value is not valid JSON")
		return
	}
	d, isDict := parsed.(*pyDict)
	if !isDict {
		r.log().error(a, "METADATA must be a JSON object (key-value map), not an array or scalar")
		return
	}
	id := ""
	for k, col := range r.cols {
		if col == "RESOURCE_ID" {
			if k < len(fields) {
				id = strip(string(fields[k]))
			}
			break
		}
	}
	if id == "" {
		return
	}
	seen := r.metadataKeys[id]
	if seen == nil {
		seen = map[string]int{}
		r.metadataKeys[id] = seen
	}
	for _, k := range d.keys {
		if _, ok := seen[k]; !ok {
			seen[k] = r.lineNo
		}
	}
}

func (r *resources) complete() {
	r.checkContracts()
	r.baseComplete()
}

// checkContracts is checkMetadataAgainstContracts: the METADATA keys of
// each resource with a CUSTOM_METADATA contract must be the ones it
// declares. An undeclared key is an error, a declared key no row carries
// a warning.
func (r *resources) checkContracts() {
	ids := make([]string, 0, len(r.metadataKeys))
	for id := range r.metadataKeys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		declared, ok := r.v.resourceContracts[id]
		if !ok {
			continue
		}
		keys := r.metadataKeys[id]
		var undeclared []string
		first := 0
		for k, line := range keys {
			if !declared[k] {
				undeclared = append(undeclared, k)
				if first == 0 || line < first {
					first = line
				}
			}
		}
		if len(undeclared) > 0 {
			sort.Strings(undeclared)
			r.log().error(r.at.ln(first).because(strings.Join(undeclared, ", ")),
				"METADATA carries keys that resource '%s' does not declare in CUSTOM_METADATA, so the portal would not show them. Declare them or remove them from the file.", id)
		}
		var unused []string
		for k := range declared {
			if _, ok := keys[k]; !ok {
				unused = append(unused, k)
			}
		}
		if len(unused) > 0 {
			sort.Strings(unused)
			r.log().warning(r.atLine().because(strings.Join(unused, ", ")),
				"CUSTOM_METADATA for resource '%s' declares keys that no row carries, so those columns would always be empty.", id)
		}
	}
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
		if col == "METADATA" {
			r.metadata(fields, i, v)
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
