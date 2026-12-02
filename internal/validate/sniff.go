package validate

import (
	"strings"
	"unicode/utf8"
)

// validateData.py guesses each data file's format from its header and
// first five data lines with Python's csv.Sniffer, restricted to tab
// delimiters. sniff reproduces the two answers it uses: whether a tab
// delimiter was found, and which quote character the sample seems to use.

type sniffResult struct {
	tab       bool // a tab delimiter was found
	quoteChar byte // '"' or '\''
}

// isDelimChar is the regular expression class [^\w\n"'].
func isDelimChar(r rune) bool {
	return r != '\n' && r != '"' && r != '\'' && !isWord(r)
}

type quoteMatch struct {
	quote rune
	delim rune // 0 for the pattern without a delimiter
}

// runeAt returns the character at byte offset i, or -1 past the end.
func runeAt(s string, i int) (rune, int) {
	if i < 0 || i >= len(s) {
		return -1, 0
	}
	return utf8.DecodeRuneInString(s[i:])
}

func isQuote(r rune) bool { return r == '"' || r == '\'' }

// findClose returns the byte offset of the first q at or after from that
// is followed by a character accepted by next, or -1.
func findClose(s string, from int, q rune, next func(r rune, i int) bool) int {
	for i := from; i < len(s); {
		r, n := runeAt(s, i)
		if r == q {
			nr, _ := runeAt(s, i+n)
			if next(nr, i+n) {
				return i
			}
		}
		i += n
	}
	return -1
}

// guessQuote runs the four regular expressions of csv.Sniffer's
// _guess_quote_and_delimiter (Python's re has backreferences, Go's does
// not), stopping at the first one that matches.
func guessQuote(s string) []quoteMatch {
	lineStart := func(i int) bool { return i == 0 || s[i-1] == '\n' }
	lineEnd := func(r rune, i int) bool { return r == -1 || r == '\n' }
	// delimFirst: (?P<delim>[^\w\n"'])(?P<space> ?)(?P<quote>["']).*?(?P=quote) then end.
	delimFirst := func(end func(d rune) func(r rune, i int) bool, endLen func(int) int) []quoteMatch {
		var ms []quoteMatch
		for p := 0; p < len(s); {
			d, dn := runeAt(s, p)
			if !isDelimChar(d) {
				p += dn
				continue
			}
			qpos := p + dn
			if r, _ := runeAt(s, qpos); r == ' ' {
				qpos++
			}
			q, qn := runeAt(s, qpos)
			if !isQuote(q) {
				p += dn
				continue
			}
			j := findClose(s, qpos+qn, q, end(d))
			if j < 0 {
				p += dn
				continue
			}
			ms = append(ms, quoteMatch{q, d})
			p = endLen(j + 1)
		}
		return ms
	}
	// quoteFirst: (?:^|\n)(?P<quote>["']).*?(?P=quote) then end.
	quoteFirst := func(end func(r rune, i int) bool, withDelim bool) []quoteMatch {
		var ms []quoteMatch
		for p := 0; p < len(s); {
			try := func(qpos int) (quoteMatch, int, bool) {
				q, qn := runeAt(s, qpos)
				if !isQuote(q) {
					return quoteMatch{}, 0, false
				}
				j := findClose(s, qpos+qn, q, end)
				if j < 0 {
					return quoteMatch{}, 0, false
				}
				m := quoteMatch{quote: q}
				e := j + 1
				if withDelim {
					d, dn := runeAt(s, e)
					m.delim = d
					e += dn
					if r, _ := runeAt(s, e); r == ' ' {
						e++
					}
				}
				return m, e, true
			}
			if lineStart(p) {
				if m, e, ok := try(p); ok {
					ms = append(ms, m)
					p = e
					continue
				}
			}
			if s[p] == '\n' {
				if m, e, ok := try(p + 1); ok {
					ms = append(ms, m)
					p = e
					continue
				}
			}
			_, n := runeAt(s, p)
			p += n
		}
		return ms
	}
	keep := func(i int) int { return i }
	if ms := delimFirst(func(d rune) func(rune, int) bool {
		return func(r rune, _ int) bool { return r == d }
	}, func(i int) int { _, n := runeAt(s, i); return i + n }); len(ms) > 0 {
		return ms
	}
	if ms := quoteFirst(func(r rune, _ int) bool { return r != -1 && isDelimChar(r) }, true); len(ms) > 0 {
		return ms
	}
	if ms := delimFirst(func(rune) func(rune, int) bool { return lineEnd }, keep); len(ms) > 0 {
		return ms
	}
	return quoteFirst(lineEnd, false)
}

// sniff is csv.Sniffer().sniff(sample, delimiters='\t') as validateData.py
// uses it.
func sniff(sample string) sniffResult {
	res := sniffResult{quoteChar: '"'}
	ms := guessQuote(sample)
	if len(ms) > 0 {
		var order []rune
		count := map[rune]int{}
		for _, m := range ms {
			if count[m.quote] == 0 {
				order = append(order, m.quote)
			}
			count[m.quote]++
			if m.delim == '\t' {
				res.tab = true
			}
		}
		best := order[0]
		for _, q := range order[1:] {
			if count[q] > count[best] {
				best = q
			}
		}
		res.quoteChar = byte(best)
	}
	if !res.tab {
		// _guess_delimiter: with at most six sample lines its threshold
		// means every non-empty line has the same, non-zero number of tabs.
		n := -1
		same := true
		for line := range strings.SplitSeq(sample, "\n") {
			if line == "" {
				continue
			}
			c := strings.Count(line, "\t")
			if n == -1 {
				n = c
			} else if c != n {
				same = false
			}
		}
		res.tab = same && n > 0
	}
	return res
}
