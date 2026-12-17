package validate

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cbioportal/cbioportal-go/internal/parser"
)

// checker is one kind of data file check. Its methods are the steps of
// validateData.py's Validator class that each kind overrides; base holds
// the shared state and the default steps.
type checker interface {
	b() *base
	topLines(lines []string) bool
	header(cols []string) int
	line(fields [][]byte)
	complete()
}

// base is a data file being checked: validateData.py's Validator.
type base struct {
	v            *validator
	meta         *meta
	path         string
	short        string
	at           at
	lineNo       int
	cols         []string
	numCols      int
	required     []string
	requireOrder bool
	allowBlanks  bool
	uniqueCols   []string
	parsed       bool
	newlines     *lineReader
	counter      *lineCounter
}

func newBase(v *validator, m *meta) *base {
	path := studyPath(v.dir, m.values["data_filename"])
	return &base{v: v, meta: m, path: path, short: filepath.Base(path), at: inFile(path), requireOrder: true}
}

func (f *base) b() *base                 { return f }
func (f *base) topLines([]string) bool   { return true }
func (f *base) log() *Log                { return f.v.log }
func (f *base) atLine() at               { return f.at.ln(f.lineNo) }
func (f *base) header(cols []string) int { return f.baseHeader(cols) }
func (f *base) line(fields [][]byte)     { f.baseLine(fields) }
func (f *base) complete()                { f.baseComplete() }

func (f *base) baseHeader(cols []string) int {
	f.cols = cols
	f.numCols = len(cols)
	n := f.repeatedColumns()
	if f.requireOrder {
		n += f.orderedRequired()
	} else {
		n += f.unorderedRequired()
	}
	return n
}

func (f *base) repeatedColumns() int {
	n := 0
	seen := map[string]bool{}
	for i, c := range f.cols {
		if seen[c] {
			n++
			// validateData.py reports this column counting from 0.
			f.log().error(f.atLine().colAt(i).because(c), "Repeated column header")
			continue
		}
		seen[c] = true
	}
	return n
}

func (f *base) unorderedRequired() int {
	n := 0
	for _, name := range f.required {
		if !contains(f.cols, name) {
			k := min(len(f.required), len(f.cols))
			f.log().error(f.atLine().because(strings.Join(f.cols[:k], ", ")+", (...)"), "Missing column: %s", name)
			n++
		}
	}
	return n
}

func (f *base) orderedRequired() int {
	n := 0
	for i, name := range f.required {
		switch {
		case i >= f.numCols:
			n++
			f.log().error(f.atLine(), "Invalid header: expected '%s' in column %d, found end of line", name, i+1)
		case f.cols[i] != name:
			n++
			f.log().error(f.atLine().colAt(i+1).because(f.cols[i]), "Invalid header: expected '%s' in this column", name)
		}
	}
	return n
}

func (f *base) baseLine(fields [][]byte) {
	if len(fields) >= f.numCols && f.numCols > 0 {
		same := true
		for i := 0; i < f.numCols; i++ {
			if string(fields[i]) != f.cols[i] {
				same = false
				break
			}
		}
		if same {
			f.log().error(f.atLine().because(strings.Join(f.cols, ", ")), "Repeated header")
		}
	}
	if len(fields) != f.numCols {
		f.log().error(f.atLine(), "Expected %d columns based on header, found %d", f.numCols, len(fields))
	}
	if !f.allowBlanks {
		for i, name := range f.cols {
			if i < len(fields) && strip(string(fields[i])) == "" {
				f.log().error(f.atLine().colAt(i+1).because("'"+string(fields[i])+"' (in column '"+name+"')"), "Blank cell found in column")
			}
		}
	}
}

func (f *base) baseComplete() {
	if repr, single := f.newlines.newlines(); !single {
		f.log().error(f.at.because(repr), "No line breaks recognized in file")
	}
	f.parsed = true
	f.log().info(f.at, "Validation of file complete")
	f.log().info(f.at, "Read %d lines. Lines with warning: %d. Lines with error: %d", f.lineNo, len(f.counter.warn), len(f.counter.err))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }

// joinPath is Python's os.path.join for two parts.
func joinPath(dir, name string) string {
	switch {
	case strings.HasPrefix(name, "/"):
		return name
	case dir == "" || strings.HasSuffix(dir, "/"):
		return dir + name
	}
	return dir + "/" + name
}

// studyPath is joinPath for a file name read from a study file: a name that
// is absolute, climbs out of dir or leads out of it through a symbolic link
// gives a path that cannot be opened, so the file is reported as unreadable.
func studyPath(dir, name string) string {
	if p, err := parser.ConfinedPath(dir, name); err == nil {
		return p
	}
	return joinPath(dir, "\x00"+filepath.Base(name))
}

// splitTabs splits a line on tabs into fields that point into the line.
func splitTabs(line []byte, out [][]byte) [][]byte {
	out = out[:0]
	if len(line) == 0 {
		return out
	}
	for {
		i := bytes.IndexByte(line, '\t')
		if i < 0 {
			return append(out, line)
		}
		out = append(out, line[:i])
		line = line[i+1:]
	}
}

func fieldStrings(fields [][]byte) []string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = string(f)
	}
	return out
}

// run checks a data file: validateData.py's Validator._validate_file.
func (v *validator) run(c checker) {
	f := c.b()
	f.counter = &lineCounter{warn: map[int]struct{}{}, err: map[int]struct{}{}}
	prev := v.log.counter
	v.log.counter = f.counter
	defer func() { v.log.counter = prev }()
	v.runFile(c)
}

func (v *validator) runFile(c checker) {
	f := c.b()
	log := v.log
	log.debug(f.at, "Starting validation of file")
	fh, err := os.Open(f.path)
	if err != nil {
		log.error(f.at, "File could not be opened")
		return
	}
	defer fh.Close()
	if st, err := fh.Stat(); err == nil && st.IsDir() {
		log.error(f.at, "File could not be opened")
		return
	}
	ok, err := validUTF8(f.path)
	if err != nil {
		log.error(f.at, "File could not be opened")
		return
	}
	if !ok {
		log.error(f.at, "File contains invalid UTF-8 bytes. Please check values in file")
		return
	}
	lr := newLineReader(fh)
	f.newlines = lr

	// The comment lines at the top, then the column header.
	var top []string
	var header string
	headerEnded := false
	found := false
	for {
		line, ended, more := lr.next()
		if !more {
			break
		}
		f.lineNo++
		if bytes.HasPrefix(line, []byte("#")) {
			s := string(line)
			if ended {
				s += "\n"
			}
			top = append(top, s)
			continue
		}
		header, headerEnded, found = string(line), ended, true
		break
	}
	if !found {
		log.error(f.atLine(), "No column header or data found in file")
		return
	}
	if !c.topLines(top) {
		log.error(f.at, "Invalid header comments, file cannot be parsed")
		return
	}

	// Five data lines to guess the format from.
	var first [][]byte
	var firstEnded []bool
	for len(first) < 5 {
		line, ended, more := lr.next()
		if !more {
			break
		}
		first = append(first, append([]byte(nil), line...))
		firstEnded = append(firstEnded, ended)
	}
	var sample strings.Builder
	sample.WriteString(header)
	if headerEnded {
		sample.WriteByte('\n')
	}
	for i, l := range first {
		sample.Write(l)
		if firstEnded[i] {
			sample.WriteByte('\n')
		}
	}
	s := sample.String()
	sn := sniff(s)
	if !sn.tab {
		if !strings.Contains(s, "\t") {
			log.warning(f.at, "Could not detect a tab separator. Confirm that all separators are tabs.")
			return
		}
		log.warning(f.at, "Could not reliably detect file structure. Continuing validation to check for inconsistent column counts.")
		sn.quoteChar = '"'
	}
	if sn.quoteChar != '"' || strings.Contains(s, "\t\"") || strings.Contains(s, "\"\t") {
		log.warning(f.at.because("quotation marks of type: ["+string(sn.quoteChar)+"] "), "Found quotation marks around field(s) in the first rows of the file. Fields and values surrounded by quotation marks might be incorrectly loaded (i.e. with the quotation marks included as part of the value)")
	}

	cols := fieldStrings(splitTabs([]byte(header), nil))
	unique := map[int]map[string]bool{}
	for _, name := range f.uniqueCols {
		for i, c := range cols {
			if c == name {
				unique[i] = map[string]bool{}
				break
			}
		}
	}
	if c.header(cols) > 0 {
		log.error(f.at, "Invalid column header, file cannot be parsed")
		return
	}

	var fields [][]byte
	handle := func(line []byte) {
		f.lineNo++
		fields = splitTabs(line, fields)
		blank := true
		for _, x := range fields {
			if len(stripASCII(x)) != 0 && (isASCII(x) || strip(string(x)) != "") {
				blank = false
				break
			}
		}
		switch {
		case blank:
			log.error(f.atLine(), "Blank line")
		case bytes.HasPrefix(fields[0], []byte("#")):
			log.error(f.atLine(), "Data line starting with '#' skipped")
		default:
			for i, seen := range unique {
				if i >= len(fields) {
					continue
				}
				val := string(fields[i])
				if seen[val] {
					log.error(f.at, "Cell value `%s` in column `%s` is not unique.", val, f.cols[i])
					continue
				}
				seen[val] = true
			}
			c.line(fields)
		}
	}
	for _, l := range first {
		handle(l)
	}
	for {
		line, _, more := lr.next()
		if !more {
			break
		}
		handle(line)
	}
	if lr.err != nil {
		log.error(f.at, "File could not be opened")
		return
	}
	c.complete()
}
