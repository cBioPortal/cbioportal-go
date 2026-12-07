package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"
)

// shape summarizes a page without keeping its items: for a list, its length
// and the distinct field sets of its items; for an object, the same for each
// of its list or table values, and the value of each scalar field. Reading
// it takes memory in proportion to the number of distinct field sets, not to
// the size of the body, so it also serves bodies too large to decode.
type shape struct {
	Kind   string // "list", "table" (an object keyed by sample), "object" or "scalar"
	Count  int
	Forms  map[string]bool
	Scalar string
	Fields map[string]shape
}

// sameShape reports whether A and B are pages of the same size and form:
// lists have the same length, scalar fields (totals and counts) are equal,
// a table keyed by sample has the same number of keys, and the items have
// the same set of field sets. Which items fill the page may differ.
func sameShape(a, b io.Reader) bool {
	sa, errA := readShape(a)
	sb, errB := readShape(b)
	return errA == nil && errB == nil && sa.Kind != "scalar" && reflect.DeepEqual(sa, sb)
}

func readShape(r io.Reader) (shape, error) {
	dec := json.NewDecoder(bufio.NewReader(r))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return shape{}, err
	}
	s, err := shapeOf(dec, tok, true)
	if err != nil {
		return shape{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return shape{}, fmt.Errorf("data after the value")
	}
	return s, nil
}

// shapeOf summarizes the value that starts with tok. An object at the top is
// summarized by its fields; deeper, as a table keyed by sample.
func shapeOf(dec *json.Decoder, tok json.Token, top bool) (shape, error) {
	d, ok := tok.(json.Delim)
	if !ok {
		return shape{Kind: "scalar", Scalar: fmt.Sprintf("%T %v", tok, tok)}, nil
	}
	if d == '[' {
		s := shape{Kind: "list", Forms: map[string]bool{}}
		for dec.More() {
			t, err := dec.Token()
			if err != nil {
				return s, err
			}
			form, err := formOf(dec, t)
			if err != nil {
				return s, err
			}
			s.Forms[form] = true
			s.Count++
		}
		_, err := dec.Token()
		return s, err
	}
	s := shape{Kind: "table", Forms: map[string]bool{}}
	if top {
		s = shape{Kind: "object", Fields: map[string]shape{}}
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return s, err
		}
		t, err := dec.Token()
		if err != nil {
			return s, err
		}
		if top {
			if s.Fields[k.(string)], err = shapeOf(dec, t, false); err != nil {
				return s, err
			}
			continue
		}
		form, err := valueForm(dec, t)
		if err != nil {
			return s, err
		}
		s.Forms[form] = true
		s.Count++
	}
	_, err := dec.Token()
	return s, err
}

// formOf is the form of the item that starts with tok, consuming it: an
// object's sorted keys, else its type.
func formOf(dec *json.Decoder, tok json.Token) (string, error) {
	d, ok := tok.(json.Delim)
	if !ok {
		return fmt.Sprintf("%T", tok), nil
	}
	if d == '[' {
		return "[]", skipRest(dec)
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return "", err
		}
		keys = append(keys, k.(string))
		v, err := dec.Token()
		if err != nil {
			return "", err
		}
		if err := skipValue(dec, v); err != nil {
			return "", err
		}
	}
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	sort.Strings(keys)
	return "{" + strings.Join(keys, ",") + "}", nil
}

// valueForm is the form of a value of a table keyed by sample: the distinct
// forms of a list's elements, else formOf.
func valueForm(dec *json.Decoder, tok json.Token) (string, error) {
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return formOf(dec, tok)
	}
	set := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return "", err
		}
		f, err := formOf(dec, t)
		if err != nil {
			return "", err
		}
		set[f] = true
	}
	if _, err := dec.Token(); err != nil {
		return "", err
	}
	forms := make([]string, 0, len(set))
	for f := range set {
		forms = append(forms, f)
	}
	sort.Strings(forms)
	return "[" + strings.Join(forms, ";") + "]", nil
}

// skipValue consumes the rest of the value that started with tok.
func skipValue(dec *json.Decoder, tok json.Token) error {
	if d, ok := tok.(json.Delim); ok && (d == '{' || d == '[') {
		return skipRest(dec)
	}
	return nil
}

// skipRest consumes tokens up to the delimiter that closes the open one.
func skipRest(dec *json.Decoder) error {
	for depth := 1; depth > 0; {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := t.(json.Delim); ok {
			if d == '{' || d == '[' {
				depth++
			} else {
				depth--
			}
		}
	}
	return nil
}
