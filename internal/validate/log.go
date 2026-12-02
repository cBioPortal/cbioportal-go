package validate

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Level is a message's severity, with the names validateData.py prints.
type Level int

const (
	Debug Level = iota
	Info
	Warning
	Error
	Critical
)

func (l Level) String() string {
	return [...]string{"DEBUG", "INFO", "WARNING", "ERROR", "CRITICAL"}[l]
}

// at holds a message's optional fields: the file it is about, a line, a
// column and the value found (the "cause").
type at struct {
	file              string
	line, col         int
	cause             string
	colName           string // the column's name; only the HTML report shows it
	hasLine, hasCol   bool
	hasCause, hasFile bool
	// noCause marks a cause validateData.py gives as None: the text
	// output leaves it out unless the message has other causes too.
	noCause bool
}

// becauseNone is a cause of None.
func (a at) becauseNone() at { a = a.because("None"); a.noCause = true; return a }

func inFile(file string) at { return at{file: file, hasFile: true} }

func (a at) ln(n int) at             { a.line, a.hasLine = n, true; return a }
func (a at) colAt(n int) at          { a.col, a.hasCol = n, true; return a }
func (a at) because(v string) at     { a.cause, a.hasCause = v, true; return a }
func (a at) inColumn(name string) at { a.colName = name; return a }

// distinctInts collects the distinct values of a field in first-seen order:
// the first three for printing and how many there are. Line numbers mostly
// arrive in increasing order, so a sorted copy finds repeats cheaply.
type distinctInts struct {
	first  []int
	n      int
	sorted []int
}

// add records v and reports whether it is new.
func (d *distinctInts) add(v int) bool {
	k := len(d.sorted)
	if k == 0 || v > d.sorted[k-1] {
		d.sorted = append(d.sorted, v)
	} else {
		i := sort.SearchInts(d.sorted, v)
		if i < k && d.sorted[i] == v {
			return false
		}
		d.sorted = append(d.sorted, 0)
		copy(d.sorted[i+1:], d.sorted[i:])
		d.sorted[i] = v
	}
	d.n++
	if len(d.first) < 3 {
		d.first = append(d.first, v)
	}
	return true
}

type distinctStrings struct {
	first []string
	seen  map[string]struct{}
}

// add records v and reports whether it is new.
func (d *distinctStrings) add(v string) bool {
	if d.seen == nil {
		d.seen = map[string]struct{}{}
	}
	if _, ok := d.seen[v]; ok {
		return false
	}
	d.seen[v] = struct{}{}
	if len(d.first) < 3 {
		d.first = append(d.first, v)
	}
	return true
}

// group is one printed message: every record with the same level, file
// and text, with their lines, columns and causes combined.
type group struct {
	level   Level
	file    string
	hasFile bool
	msg     string
	lines   distinctInts
	cols    distinctInts
	causes  distinctStrings
	hasLine bool
	hasCol  bool
	hasCaus bool
	// realCause is set when a cause other than None was logged.
	realCause bool

	// For the HTML report: every distinct value of each field, and of
	// their combination.
	all *groupValues
}

type groupValues struct {
	lines  []int
	cols   []int
	causes []string
	names  []string
	tuples []valueTuple
	seen   map[valueTuple]bool
}

// valueTuple is one message's line, column and cause; has* say which of
// them it has.
type valueTuple struct {
	line, col       int
	cause           string
	hasLine, hasCol bool
	hasCause        bool
}

type groupKey struct {
	level Level
	file  string
	msg   string
}

// lineCounter counts the distinct line numbers of the warnings and errors
// logged while one data file is checked, for its "Read N lines" summary.
type lineCounter struct {
	warn, err map[int]struct{}
}

// Log collects validation messages the way validateData.py prints them:
// messages with the same level, file and text are combined into one line
// listing their line numbers, columns and values, in the order each
// message first occurred. validateData.py combines messages per source
// line of its own code; the same text from two places in one file is
// rare, so the text stands in for the place.
type Log struct {
	studyDir string
	groups   []*group
	byKey    map[groupKey]*group
	max      Level
	any      bool
	counter  *lineCounter
	errors   int // messages at level Error and above
	keepAll  bool
}

func newLog(studyDir string) *Log {
	return &Log{studyDir: studyDir, byKey: map[groupKey]*group{}}
}

func (l *Log) add(level Level, a at, format string, args ...any) {
	msg := format
	if len(args) > 0 {
		msg = fmt.Sprintf(format, args...)
	}
	if !l.any || level > l.max {
		l.max, l.any = level, true
	}
	if level >= Error {
		l.errors++
	}
	if l.counter != nil && a.hasLine {
		switch level {
		case Warning:
			l.counter.warn[a.line] = struct{}{}
		case Error:
			l.counter.err[a.line] = struct{}{}
		}
	}
	if level == Debug {
		return
	}
	file := ""
	if a.hasFile {
		file = a.file
	}
	k := groupKey{level, file, msg}
	g := l.byKey[k]
	if g == nil {
		g = &group{level: level, file: file, hasFile: a.hasFile, msg: msg}
		l.byKey[k] = g
		l.groups = append(l.groups, g)
	}
	var newLine, newCol, newCause bool
	if a.hasLine {
		g.hasLine = true
		newLine = g.lines.add(a.line)
	}
	if a.hasCol {
		g.hasCol = true
		newCol = g.cols.add(a.col)
	}
	if a.hasCause {
		g.hasCaus = true
		g.realCause = g.realCause || !a.noCause
		newCause = g.causes.add(a.cause)
	}
	if !l.keepAll {
		return
	}
	if g.all == nil {
		g.all = &groupValues{seen: map[valueTuple]bool{}}
	}
	all := g.all
	if newLine {
		all.lines = append(all.lines, a.line)
	}
	if newCol {
		all.cols = append(all.cols, a.col)
	}
	if newCause {
		all.causes = append(all.causes, a.cause)
	}
	if a.colName != "" && !contains(all.names, a.colName) {
		all.names = append(all.names, a.colName)
	}
	t := valueTuple{line: a.line, col: a.col, cause: a.cause, hasLine: a.hasLine, hasCol: a.hasCol, hasCause: a.hasCause && !a.noCause}
	if !all.seen[t] {
		all.seen[t] = true
		all.tuples = append(all.tuples, t)
	}
}

func (l *Log) debug(a at, f string, args ...any)   { l.add(Debug, a, f, args...) }
func (l *Log) info(a at, f string, args ...any)    { l.add(Info, a, f, args...) }
func (l *Log) warning(a at, f string, args ...any) { l.add(Warning, a, f, args...) }
func (l *Log) error(a at, f string, args ...any)   { l.add(Error, a, f, args...) }

// ExitStatus is validateData.py's exit status for the messages logged: 0
// valid, 3 warnings, 1 errors, 2 not validated (a critical problem).
func (l *Log) ExitStatus() int {
	switch {
	case !l.any || l.max <= Info:
		return 0
	case l.max == Warning:
		return 3
	case l.max == Error:
		return 1
	}
	return 2
}

func joinInts(d distinctInts) string {
	parts := make([]string, 0, 4)
	for _, v := range d.first {
		parts = append(parts, fmt.Sprint(v))
	}
	if more := d.n - len(d.first); more > 0 {
		parts = append(parts, fmt.Sprintf("(%d more)", more))
	}
	return strings.Join(parts, ", ")
}

// relPath is the file's path relative to the study, as Python's
// os.path.relpath prints it.
func (l *Log) relPath(file string) string {
	file = strings.TrimSpace(file)
	abs, err1 := filepath.Abs(file)
	base, err2 := filepath.Abs(l.studyDir)
	if err1 != nil || err2 != nil {
		return file
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return file
	}
	return rel
}

// Write prints the messages at level Info and above, one per line, with an
// empty line wherever the file changes.
func (l *Log) Write(w io.Writer) error {
	var b strings.Builder
	prev, first := "", true
	for _, g := range l.groups {
		if !first && g.file != prev {
			b.WriteByte('\n')
		}
		first, prev = false, g.file
		file := "-"
		if g.hasFile {
			file = l.relPath(g.file)
		}
		fmt.Fprintf(&b, "%s: %s:", g.level, file)
		if g.hasLine {
			if g.lines.n == 1 {
				fmt.Fprintf(&b, " line %d:", g.lines.first[0])
			} else {
				fmt.Fprintf(&b, " lines [%s]:", joinInts(g.lines))
			}
		}
		if g.hasCol {
			if g.cols.n == 1 {
				fmt.Fprintf(&b, " column %d:", g.cols.first[0])
			} else {
				fmt.Fprintf(&b, " columns [%s]:", joinInts(g.cols))
			}
		}
		b.WriteByte(' ')
		b.WriteString(g.msg)
		if g.hasCaus && g.realCause {
			if len(g.causes.seen) == 1 {
				fmt.Fprintf(&b, "; value encountered: '%s'", g.causes.first[0])
			} else {
				vals := append([]string{}, g.causes.first...)
				if more := len(g.causes.seen) - len(vals); more > 0 {
					vals = append(vals, fmt.Sprintf("(%d more)", more))
				}
				fmt.Fprintf(&b, "; values encountered: ['%s']", strings.Join(vals, "', '"))
			}
		}
		b.WriteByte('\n')
		if b.Len() > 1<<16 {
			if _, err := io.WriteString(w, b.String()); err != nil {
				return err
			}
			b.Reset()
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
