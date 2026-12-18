package main

import (
	"encoding/json"
	"sort"
	"strings"
)

// sortValuesSpec names the values a list is sorted by: the objects that hold
// Key, and, when WhereKey is set, only those whose WhereKey equals WhereValue
// (a clinical table row holds the sorted attribute in "value" next to its
// "clinicalAttributeId"). When Once is set, a list of objects that all repeat
// Key, such as the rows of one sample in a clinical table, counts its first
// Key only.
type sortValuesSpec struct {
	Key, WhereKey, WhereValue string
	Once                      bool
}

// parseSortValues parses KEY, KEY:once or KEY:WHEREKEY=WHEREVALUE.
func parseSortValues(s string) (sortValuesSpec, bool) {
	key, where, hasWhere := strings.Cut(s, ":")
	if key == "" {
		return sortValuesSpec{}, false
	}
	spec := sortValuesSpec{Key: key}
	if hasWhere && where == "once" {
		spec.Once = true
	} else if hasWhere {
		k, v, ok := strings.Cut(where, "=")
		if !ok || k == "" {
			return sortValuesSpec{}, false
		}
		spec.WhereKey, spec.WhereValue = k, v
	}
	return spec, true
}

// sameSortValues reports whether A and B hold the same values of the sorted
// field, so that they differ only in which of the elements tied on that
// value fill the page. Values inside arrays are compared in order. Inside an
// object that holds values under several keys, as a table keyed by sample
// does, the order is not meaningful, so the values are compared as sets.
// A document without any such value does not match.
func sameSortValues(a, b any, spec sortValuesSpec) bool {
	va, ma := collectSortValues(a, spec)
	vb, mb := collectSortValues(b, spec)
	if len(va) == 0 || len(va) != len(vb) {
		return false
	}
	if ma || mb {
		sort.Strings(va)
		sort.Strings(vb)
	}
	for i := range va {
		if va[i] != vb[i] {
			return false
		}
	}
	return true
}

// collectSortValues returns the values in document order, and whether an
// object held values under more than one key.
func collectSortValues(v any, spec sortValuesSpec) (values []string, inMap bool) {
	switch t := v.(type) {
	case []any:
		if spec.Once {
			for _, x := range t {
				if m, ok := x.(map[string]any); ok {
					if val, ok := m[spec.Key]; ok {
						b, _ := json.Marshal(val)
						return []string{string(b)}, false
					}
				}
			}
		}
		for _, x := range t {
			vs, m := collectSortValues(x, spec)
			values = append(values, vs...)
			inMap = inMap || m
		}
	case map[string]any:
		if val, ok := t[spec.Key]; ok && matchesWhere(t, spec) {
			b, _ := json.Marshal(val)
			values = append(values, string(b))
		}
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		contributing := 0
		for _, k := range keys {
			vs, m := collectSortValues(t[k], spec)
			if len(vs) > 0 {
				contributing++
			}
			values = append(values, vs...)
			inMap = inMap || m
		}
		if contributing > 1 {
			inMap = true
		}
	}
	return values, inMap
}

func matchesWhere(m map[string]any, spec sortValuesSpec) bool {
	if spec.WhereKey == "" {
		return true
	}
	s, ok := m[spec.WhereKey].(string)
	return ok && s == spec.WhereValue
}
