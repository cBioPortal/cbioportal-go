package validate

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// A JSON value as Python's json.loads returns it: nil (None), bool,
// pyJSONInt (int), float64 (float), string, []any (list) or *pyDict (dict).
// Messages print these values with Python's str(), so integers keep their
// digits and objects their key order.
type pyJSONInt string

// pyDict is a JSON object as a Python dict: keys in the order they first
// appear, a repeated key keeping its first place and its last value.
type pyDict struct {
	keys []string
	vals map[string]any
}

func (d *pyDict) get(k string) (any, bool) { v, ok := d.vals[k]; return v, ok }

var errPyJSON = errors.New("invalid JSON")

// pyJSONLoads parses s as Python's json.loads does: NaN, Infinity and
// -Infinity are accepted, control characters inside strings are not.
func pyJSONLoads(s string) (any, error) {
	p := &pyJSONParser{s: s}
	p.space()
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	p.space()
	if p.i != len(p.s) {
		return nil, errPyJSON
	}
	return v, nil
}

type pyJSONParser struct {
	s string
	i int
}

func (p *pyJSONParser) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\n\r", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *pyJSONParser) lit(word string) bool {
	if strings.HasPrefix(p.s[p.i:], word) {
		p.i += len(word)
		return true
	}
	return false
}

func (p *pyJSONParser) value() (any, error) {
	if p.i >= len(p.s) {
		return nil, errPyJSON
	}
	switch c := p.s[p.i]; {
	case c == '"':
		return p.str()
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case p.lit("null"):
		return nil, nil
	case p.lit("true"):
		return true, nil
	case p.lit("false"):
		return false, nil
	case p.lit("NaN"):
		return math.NaN(), nil
	case p.lit("Infinity"):
		return math.Inf(1), nil
	case p.lit("-Infinity"):
		return math.Inf(-1), nil
	case c == '-' || c >= '0' && c <= '9':
		return p.number()
	}
	return nil, errPyJSON
}

func (p *pyJSONParser) digits() int {
	n := 0
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
		n++
	}
	return n
}

// number follows Python's pattern -?(0|[1-9]\d*)(\.\d+)?([eE][-+]?\d+)?:
// an int without a fraction or exponent, a float otherwise.
func (p *pyJSONParser) number() (any, error) {
	start := p.i
	if p.s[p.i] == '-' {
		p.i++
	}
	if p.i < len(p.s) && p.s[p.i] == '0' {
		p.i++
	} else if p.i >= len(p.s) || p.s[p.i] < '1' || p.s[p.i] > '9' {
		return nil, errPyJSON
	} else {
		p.digits()
	}
	intEnd := p.i
	isFloat := false
	if p.i+1 < len(p.s) && p.s[p.i] == '.' && p.s[p.i+1] >= '0' && p.s[p.i+1] <= '9' {
		p.i++
		p.digits()
		isFloat = true
	}
	if p.i < len(p.s) && (p.s[p.i] == 'e' || p.s[p.i] == 'E') {
		save := p.i
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
			p.i++
		}
		if p.digits() == 0 {
			p.i = save
		} else {
			isFloat = true
		}
	}
	if !isFloat {
		digits := strings.TrimPrefix(p.s[start:intEnd], "-")
		if digits == "0" || p.s[start] != '-' {
			return pyJSONInt(digits), nil
		}
		return pyJSONInt("-" + digits), nil
	}
	f, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, errPyJSON
	}
	return f, nil
}

func (p *pyJSONParser) hex4() (rune, bool) {
	if p.i+4 > len(p.s) {
		return 0, false
	}
	n, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32)
	if err != nil {
		return 0, false
	}
	p.i += 4
	return rune(n), true
}

func (p *pyJSONParser) str() (string, error) {
	p.i++ // the opening quote
	var b strings.Builder
	for {
		if p.i >= len(p.s) {
			return "", errPyJSON
		}
		c := p.s[p.i]
		switch {
		case c == '"':
			p.i++
			return b.String(), nil
		case c < 0x20:
			return "", errPyJSON
		case c != '\\':
			r, size := utf8.DecodeRuneInString(p.s[p.i:])
			b.WriteRune(r)
			p.i += size
			continue
		}
		p.i++
		if p.i >= len(p.s) {
			return "", errPyJSON
		}
		e := p.s[p.i]
		p.i++
		switch e {
		case '"', '\\', '/':
			b.WriteByte(e)
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			r, ok := p.hex4()
			if !ok {
				return "", errPyJSON
			}
			if utf16.IsSurrogate(r) && r < 0xdc00 && strings.HasPrefix(p.s[p.i:], `\u`) {
				save := p.i
				p.i += 2
				if r2, ok := p.hex4(); ok && r2 >= 0xdc00 && r2 <= 0xdfff {
					r = utf16.DecodeRune(r, r2)
				} else {
					p.i = save
				}
			}
			b.WriteRune(r)
		default:
			return "", errPyJSON
		}
	}
}

func (p *pyJSONParser) object() (any, error) {
	p.i++
	d := &pyDict{vals: map[string]any{}}
	p.space()
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return d, nil
	}
	for {
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != '"' {
			return nil, errPyJSON
		}
		k, err := p.str()
		if err != nil {
			return nil, err
		}
		p.space()
		if p.i >= len(p.s) || p.s[p.i] != ':' {
			return nil, errPyJSON
		}
		p.i++
		p.space()
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		if _, ok := d.vals[k]; !ok {
			d.keys = append(d.keys, k)
		}
		d.vals[k] = v
		p.space()
		if p.i >= len(p.s) {
			return nil, errPyJSON
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return d, nil
		default:
			return nil, errPyJSON
		}
	}
}

func (p *pyJSONParser) array() (any, error) {
	p.i++
	list := []any{}
	p.space()
	if p.i < len(p.s) && p.s[p.i] == ']' {
		p.i++
		return list, nil
	}
	for {
		p.space()
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		list = append(list, v)
		p.space()
		if p.i >= len(p.s) {
			return nil, errPyJSON
		}
		switch p.s[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return list, nil
		default:
			return nil, errPyJSON
		}
	}
}

// pyValueStr is Python's str() of a parsed JSON value.
func pyValueStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return pyValueRepr(v)
}

// pyValueRepr is Python's repr() of a parsed JSON value.
func pyValueRepr(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case pyJSONInt:
		return string(t)
	case float64:
		return pyFloatStr(t)
	case string:
		return pyRepr(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = pyValueRepr(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *pyDict:
		parts := make([]string, len(t.keys))
		for i, k := range t.keys {
			parts[i] = pyRepr(k) + ": " + pyValueRepr(t.vals[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return ""
}

// pyTypeName is type(v).__name__ for a parsed JSON value.
func pyTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case pyJSONInt:
		return "int"
	case float64:
		return "float"
	case string:
		return "str"
	case []any:
		return "list"
	}
	return "dict"
}

// pyTruthy is Python's truth value of a parsed JSON value.
func pyTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case pyJSONInt:
		return t != "0"
	case float64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case *pyDict:
		return len(t.keys) > 0
	}
	return false
}

// pyHashable reports whether Python can put the value in a set: lists and
// dicts cannot.
func pyHashable(v any) bool {
	switch v.(type) {
	case []any, *pyDict:
		return false
	}
	return true
}

// pyPrefix is s[:n] in Python: the first n characters.
func pyPrefix(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}
