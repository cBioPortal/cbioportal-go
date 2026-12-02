package validate

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The studies in testdata break the checks on purpose; each
// <study>.expected is what cbioportal-core's validateData.py printed for
// it (python3 validateData.py -s <study> -p portal-info, run from
// testdata). The case lists are listed in file system order, which differs
// between machines, so the lines are compared without their order.
func TestStudiesMatchValidateData(t *testing.T) {
	portal, err := LoadPortalInfo("testdata/portal-info")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		study string
		exit  int
	}{
		{"valid_study", 0},
		{"broken_matrix", 1},
		{"broken_clinical", 1},
		{"broken_meta", 1},
		{"unparsable_clinical", 1},
		{"clinical_header_count", 1},
		{"clinical_varying_columns", 1},
		{"broken_files", 1},
		{"resource_contracts", 1},
		// validateData.py stops with a traceback on this study (a
		// Start_Position that is not a number), so its expected output is
		// the Go validator's own: see "Known differences" in
		// docs/validator.md.
		{"python_crashes", 1},
	} {
		t.Run(tt.study, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", tt.study+".expected"))
			if err != nil {
				t.Fatal(err)
			}
			wd, _ := os.Getwd()
			t.Chdir(filepath.Join(wd, "testdata"))
			p := *portal
			var out bytes.Buffer
			exit, err := Study(Options{StudyDir: tt.study, Portal: &p}, &out)
			if err != nil {
				t.Fatal(err)
			}
			if exit != tt.exit {
				t.Errorf("exit %d, want %d", exit, tt.exit)
			}
			got, exp := lines(out.String()), lines(string(want))
			for _, l := range missing(exp, got) {
				t.Errorf("missing: %s", l)
			}
			for _, l := range missing(got, exp) {
				t.Errorf("unexpected: %s", l)
			}
		})
	}
}

// valid_study.no_aliases.expected is what validateData.py printed for
// valid_study with portal information that has no genesaliases.json: it
// checks genes against genes.json alone.
func TestStudyWithoutAliasesFile(t *testing.T) {
	dir := t.TempDir()
	entries, err := os.ReadDir("testdata/portal-info")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() == "genesaliases.json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join("testdata/portal-info", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	portal, err := LoadPortalInfo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !portal.genesKnown() {
		t.Fatal("genes are not checked without an aliases file")
	}
	want, err := os.ReadFile("testdata/valid_study.no_aliases.expected")
	if err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	t.Chdir(filepath.Join(wd, "testdata"))
	var out bytes.Buffer
	if _, err := Study(Options{StudyDir: "valid_study", Portal: portal}, &out); err != nil {
		t.Fatal(err)
	}
	got, exp := lines(out.String()), lines(string(want))
	if len(got) == 0 || got[0] != "INFO: -: No gene aliases found; checking gene symbols without aliases" {
		t.Errorf("first line %q", got)
	}
	for _, l := range missing(exp, got) {
		t.Errorf("missing: %s", l)
	}
	for _, l := range missing(got, exp) {
		t.Errorf("unexpected: %s", l)
	}
}

// <study>.expected.html is the HTML report validateData.py wrote for the
// study (--html_table, with Jinja2 3.1); the Go report must be the same,
// character for character.
func TestHTMLMatchesValidateData(t *testing.T) {
	portal, err := LoadPortalInfo("testdata/portal-info")
	if err != nil {
		t.Fatal(err)
	}
	for _, study := range []string{"broken_files", "broken_matrix", "resource_contracts"} {
		t.Run(study, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join("testdata", study+".expected.html"))
			if err != nil {
				t.Fatal(err)
			}
			wd, _ := os.Getwd()
			t.Chdir(filepath.Join(wd, "testdata"))
			p := *portal
			var html bytes.Buffer
			if _, err := Study(Options{StudyDir: study, Portal: &p, HTML: &html}, io.Discard); err != nil {
				t.Fatal(err)
			}
			got, exp := strings.Split(html.String(), "\n"), strings.Split(string(want), "\n")
			for i := range max(len(got), len(exp)) {
				g, e := "", ""
				if i < len(got) {
					g = got[i]
				}
				if i < len(exp) {
					e = exp[i]
				}
				if g != e {
					t.Fatalf("line %d:\n got %q\nwant %q", i+1, g, e)
				}
			}
		})
	}
}

func lines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// missing lists the lines of want not in got, counting repeats.
func missing(want, got []string) []string {
	n := map[string]int{}
	for _, l := range got {
		n[l]++
	}
	var out []string
	for _, l := range want {
		if n[l] > 0 {
			n[l]--
			continue
		}
		out = append(out, l)
	}
	return out
}

func TestPyFloat(t *testing.T) {
	for s, ok := range map[string]bool{
		"1": true, "1.5": true, ".5": true, "5.": true, "-1e5": true, "+.5": true, " 2.5 ": true,
		"1_000.5": true, "1e1_0": true, "nan": true, "-Infinity": true, "inF": true, "١٢": true,
		"": false, ".": false, "1e": false, "e5": false, "0x10": false, "1__0": false, "_1": false,
		"1_": false, "1_.5": false, "--1": false, "abc": false, "1.5.5": false, "infinite": false,
	} {
		if _, got := pyFloat(s); got != ok {
			t.Errorf("pyFloat(%q) = %v, want %v", s, got, ok)
		}
		if got := isFloat([]byte(s)); got != ok {
			t.Errorf("isFloat(%q) = %v, want %v", s, got, ok)
		}
	}
}

func TestPyInt(t *testing.T) {
	for _, tt := range []struct {
		in     string
		neg    bool
		digits string
		ok     bool
	}{
		{"7157", false, "7157", true}, {" 007 ", false, "7", true}, {"-5", true, "5", true},
		{"+5", false, "5", true}, {"-0", false, "0", true}, {"1_0", false, "10", true},
		{"1.0", false, "", false}, {"abc", false, "", false}, {"", false, "", false}, {"_1", false, "", false},
	} {
		neg, digits, ok := pyInt(tt.in)
		if neg != tt.neg || digits != tt.digits || ok != tt.ok {
			t.Errorf("pyInt(%q) = %v %q %v", tt.in, neg, digits, ok)
		}
	}
}

func TestTextRules(t *testing.T) {
	if got := strip("\x1c a  "); got != "a" {
		t.Errorf("strip: %q", got)
	}
	for s, want := range map[string]bool{"AGE": true, "OS_MONTHS": true, "Age": false, "123": false, "A1": true, "": false} {
		if isUpper(s) != want {
			t.Errorf("isUpper(%q) != %v", s, want)
		}
	}
}

func TestSniff(t *testing.T) {
	for _, tt := range []struct {
		sample string
		tab    bool
		quote  byte
	}{
		{"a\tb\n1\t2\n", true, '"'},
		{"a\tb\n1\t2\t3\n", false, '"'},
		{"a b\n1 2\n", false, '"'},
		{"a\tb\nx\t\"1\"\t\n", true, '"'},
		{"a\tb\tc\nx\t'1'\t'2'\n", true, '\''},
		{"\"a\"\t\"b\"\n", true, '"'},
	} {
		got := sniff(tt.sample)
		if got.tab != tt.tab || got.quoteChar != tt.quote {
			t.Errorf("sniff(%q) = %+v", tt.sample, got)
		}
	}
}

func TestLineReader(t *testing.T) {
	lr := newLineReader(strings.NewReader("a\r\nb\rc\nd"))
	var got []string
	for {
		l, _, ok := lr.next()
		if !ok {
			break
		}
		got = append(got, string(l))
	}
	if strings.Join(got, ",") != "a,b,c,d" {
		t.Errorf("lines %q", got)
	}
	if repr, single := lr.newlines(); single || repr != `'\r', '\n', '\r\n'` {
		t.Errorf("newlines %q %v", repr, single)
	}
}

func TestLogCombinesMessages(t *testing.T) {
	l := newLog("study")
	f := inFile("study/data.txt")
	for i := 1; i <= 5; i++ {
		l.error(f.ln(i).colAt(2).because(strings.Repeat("x", i)), "Bad value")
	}
	l.warning(at{}, "No file")
	var b bytes.Buffer
	if err := l.Write(&b); err != nil {
		t.Fatal(err)
	}
	want := "ERROR: data.txt: lines [1, 2, 3, (2 more)]: column 2: Bad value; values encountered: ['x', 'xx', 'xxx', '(2 more)']\n\n" +
		"WARNING: -: No file\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	if l.ExitStatus() != 1 {
		t.Errorf("exit %d", l.ExitStatus())
	}
}
