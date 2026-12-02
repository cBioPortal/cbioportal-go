package validate

import (
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The checks below follow Python's rules for text and numbers, which
// validateData.py relies on: str.strip, str.isupper, float() and int().

// isSpace is Python's str.isspace for one character.
func isSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func isASCIISpace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r') || (c >= 0x1c && c <= 0x1f)
}

// strip is Python's str.strip().
func strip(s string) string {
	i, j := 0, len(s)
	for i < j {
		c := s[i]
		if c < utf8.RuneSelf {
			if !isASCIISpace(c) {
				break
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if !isSpace(r) {
			break
		}
		i += n
	}
	for j > i {
		c := s[j-1]
		if c < utf8.RuneSelf {
			if !isASCIISpace(c) {
				break
			}
			j--
			continue
		}
		r, n := utf8.DecodeLastRuneInString(s[i:j])
		if !isSpace(r) {
			break
		}
		j -= n
	}
	return s[i:j]
}

// stripBytes is strip for ASCII-only bytes; callers fall back to strip
// for other text.
func stripASCII(b []byte) []byte {
	i, j := 0, len(b)
	for i < j && isASCIISpace(b[i]) {
		i++
	}
	for j > i && isASCIISpace(b[j-1]) {
		j--
	}
	return b[i:j]
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isUpper is Python's str.isupper(): at least one cased character, and
// none in lower or title case.
func isUpper(s string) bool {
	cased := false
	for _, r := range s {
		switch {
		case unicode.IsLower(r) || unicode.IsTitle(r):
			return false
		case unicode.IsUpper(r):
			cased = true
		}
	}
	return cased
}

// isDigit is Python's str.isdigit() for one character.
func isDigit(r rune) bool {
	return unicode.IsDigit(r) || strings.ContainsRune("²³¹⁰⁴⁵⁶⁷⁸⁹₀₁₂₃₄₅₆₇₈₉", r)
}

// digitsOnly is Python's str.isdigit(): not empty, all digits.
func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isDigit(r) {
			return false
		}
	}
	return true
}

// isWord is a character of Python's regular expression class \w.
func isWord(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// decimalValue is the value of a Unicode decimal digit (category Nd).
// Python's float() and int() accept any of them.
func decimalValue(r rune) int {
	start := r
	for start > 0 && unicode.Is(unicode.Nd, start-1) {
		start--
	}
	return int(r-start) % 10
}

// asciiNumber turns a number written with any Unicode decimal digits and
// spaces into ASCII, as Python does before parsing one. ok is false for
// other non-ASCII characters.
func asciiNumber(s string) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			b.WriteRune(r)
		case unicode.Is(unicode.Nd, r):
			b.WriteByte(byte('0' + decimalValue(r)))
		case isSpace(r):
			b.WriteByte(' ')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// withoutUnderscores checks Python's rule for underscores in a number:
// each one sits between two digits. It returns the number without them.
func withoutUnderscores(s string) (string, bool) {
	if strings.IndexByte(s, '_') < 0 {
		return s, true
	}
	isD := func(i int) bool { return i >= 0 && i < len(s) && s[i] >= '0' && s[i] <= '9' }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '_' {
			if !isD(i-1) || !isD(i+1) {
				return "", false
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String(), true
}

// pyFloat parses a number the way Python's float() does: surrounding
// spaces, underscores between digits, inf, infinity and nan in any case,
// but no hexadecimal. ok is false where float() raises ValueError.
func pyFloat(s string) (v float64, ok bool) {
	if !isASCIIString(s) {
		t, ok := asciiNumber(s)
		if !ok {
			return 0, false
		}
		s = t
	}
	s = strip(s)
	s, ok = withoutUnderscores(s)
	if !ok || !floatSyntax(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		if ne, isNum := err.(*strconv.NumError); isNum && ne.Err == strconv.ErrRange {
			return f, true
		}
		return 0, false
	}
	return f, true
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// floatSyntax checks an ASCII number without spaces or underscores:
// [sign] (digits [. digits] | . digits) [(e|E) [sign] digits], or
// [sign] inf, infinity or nan in any case.
func floatSyntax(s string) bool {
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	switch strings.ToLower(s[i:]) {
	case "inf", "infinity", "nan":
		return true
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			digits++
		}
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		exp := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			exp++
		}
		if exp == 0 {
			return false
		}
	}
	return i == len(s)
}

// isFloat is pyFloat's ok, with a fast path for plain ASCII numbers, the
// values of the large matrix files.
func isFloat(b []byte) bool {
	n := len(b)
	if n == 0 {
		return false
	}
	// Fast path: [sign] digits [. digits] [e [sign] digits], ASCII only.
	i := 0
	if b[0] == '+' || b[0] == '-' {
		i++
	}
	digits := 0
	for i < n && b[i] >= '0' && b[i] <= '9' {
		i++
		digits++
	}
	if i < n && b[i] == '.' {
		i++
		for i < n && b[i] >= '0' && b[i] <= '9' {
			i++
			digits++
		}
	}
	if digits > 0 {
		if i == n {
			return true
		}
		if b[i] == 'e' || b[i] == 'E' {
			j := i + 1
			if j < n && (b[j] == '+' || b[j] == '-') {
				j++
			}
			e := 0
			for j < n && b[j] >= '0' && b[j] <= '9' {
				j++
				e++
			}
			if e > 0 && j == n {
				return true
			}
		}
	}
	_, ok := pyFloat(string(b))
	return ok
}

// pyInt parses a whole number the way Python's int() does. It returns the
// sign and the digits without leading zeros ("0" for zero).
func pyInt(s string) (neg bool, digits string, ok bool) {
	if !isASCIIString(s) {
		t, ok := asciiNumber(s)
		if !ok {
			return false, "", false
		}
		s = t
	}
	s = strip(s)
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" || s[0] == '_' {
		return false, "", false
	}
	s, ok = withoutUnderscores(s)
	if !ok || s == "" {
		return false, "", false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false, "", false
		}
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return false, "0", true
	}
	return neg, s, true
}

// intValue is a pyInt result as an int64; big is true when it does not fit.
func intValue(neg bool, digits string) (v int64, big bool) {
	u, err := strconv.ParseUint(digits, 10, 63)
	if err != nil {
		return 0, true
	}
	if neg {
		return -int64(u), false
	}
	return int64(u), false
}

// isInteger is Python's x % 1 == 0 for a float.
func isInteger(f float64) bool { return math.Mod(f, 1) == 0 }
