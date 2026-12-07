package main

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// sameShape reports whether A and B are pages of the same size and form:
// lists have the same length, and objects hold the same keys. Scalar fields
// (totals and counts) are equal. A table keyed by sample (an object of
// objects or lists) has the same number of keys, and its values have the
// same field sets. Which items fill the page may differ.
func sameShape(a, b any) bool {
	switch x := a.(type) {
	case []any:
		y, ok := b.([]any)
		return ok && len(x) == len(y) && reflect.DeepEqual(sigCounts(x), sigCounts(y))
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok {
				return false
			}
			switch xt := xv.(type) {
			case []any:
				if !sameShape(xv, yv) {
					return false
				}
			case map[string]any:
				ym, ok := yv.(map[string]any)
				if !ok || len(xt) != len(ym) || !reflect.DeepEqual(valueSigCounts(xt), valueSigCounts(ym)) {
					return false
				}
			default:
				if !reflect.DeepEqual(xv, yv) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// sig is the form of a JSON value: an object's sorted keys, else its type.
func sig(v any) string {
	if m, ok := v.(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return "{" + strings.Join(keys, ",") + "}"
	}
	return fmt.Sprintf("%T", v)
}

func sigCounts(list []any) map[string]int {
	c := map[string]int{}
	for _, v := range list {
		c[sig(v)]++
	}
	return c
}

// valueSigCounts counts the forms of the values of a table keyed by sample.
// A list value is described by the distinct forms of its elements.
func valueSigCounts(m map[string]any) map[string]int {
	c := map[string]int{}
	for _, v := range m {
		s := sig(v)
		if l, ok := v.([]any); ok {
			set := map[string]bool{}
			for _, e := range l {
				set[sig(e)] = true
			}
			forms := make([]string, 0, len(set))
			for f := range set {
				forms = append(forms, f)
			}
			sort.Strings(forms)
			s = "[" + strings.Join(forms, ";") + "]"
		}
		c[s]++
	}
	return c
}
