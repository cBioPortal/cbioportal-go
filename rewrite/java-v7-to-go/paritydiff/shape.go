package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
)

// shape summarizes a page without keeping its items: for a list, its length
// and the field names across its items; for an object, the same for each
// of its list or table values, and the value of each scalar field. Reading
// it takes memory in proportion to the number of distinct field names, not to
// the size of the body, so it also serves bodies too large to decode.
type shape struct {
	Kind   string // "list", "table" (an object keyed by sample), "object" or "scalar"
	Count  int
	Forms  map[string]bool // the field names across the items
	Scalar string
	Fields map[string]shape
}

// sameShape reports whether A and B are pages of the same size and form:
// lists have the same length, scalar fields (totals and counts) are equal,
// a table keyed by sample has the same number of keys, and the items hold
// the same field names across them. Which items fill the page may differ.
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
			if err := addFields(dec, t, s.Forms); err != nil {
				return s, err
			}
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
		if err := addValueFields(dec, t, s.Forms); err != nil {
			return s, err
		}
		s.Count++
	}
	_, err := dec.Token()
	return s, err
}

// addFields adds to set the field names of the item that starts with tok,
// consuming it: an object's keys, else the item's type. Items of one list
// leave out fields they have no value for, so the names are collected across
// the items.
func addFields(dec *json.Decoder, tok json.Token, set map[string]bool) error {
	d, ok := tok.(json.Delim)
	if !ok {
		set["#"+fmt.Sprintf("%T", tok)] = true
		return nil
	}
	if d == '[' {
		set["#list"] = true
		return skipRest(dec)
	}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return err
		}
		set[k.(string)] = true
		v, err := dec.Token()
		if err != nil {
			return err
		}
		if err := skipValue(dec, v); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

// addValueFields adds the field names of a value of a table keyed by sample:
// those of every element of a list, else those of the value itself.
func addValueFields(dec *json.Decoder, tok json.Token, set map[string]bool) error {
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return addFields(dec, tok, set)
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		if err := addFields(dec, t, set); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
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
