// Package validatorparity compares go's study validator
// (cbioportal-import validate) with cbioportal-core's validateData.py,
// the validator the Java importer ships with. It runs both on the same
// studies and lists the warnings and errors only one of them reports.
package validatorparity

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	"github.com/cbioportal/cbioportal-go/internal/validate"
)

// message is one printed warning or error, split into its parts.
type message struct {
	level, file, text string
}

var lineRE = regexp.MustCompile(`^(INFO|WARNING|ERROR|CRITICAL): (.*?):( .*)$`)

// unorderedValues are messages whose values validateData.py lists in the
// order of a Python set, which changes from run to run. Their value lists
// are compared as sets, or by count when they are cut short.
var unorderedValues = []string{
	"Clinical attribute is defined both as sample-level and as patient-level",
	"Missing clinical data for a patient associated with samples",
}

var valuesRE = regexp.MustCompile(`; values encountered: \['(.*)'\]$`)

func normalize(text string) string {
	for _, u := range unorderedValues {
		if !strings.Contains(text, u) {
			continue
		}
		m := valuesRE.FindStringSubmatchIndex(text)
		if m == nil {
			return text
		}
		vals := strings.Split(text[m[2]:m[3]], "', '")
		if strings.HasPrefix(vals[len(vals)-1], "(") {
			var n int
			fmt.Sscanf(vals[len(vals)-1], "(%d more)", &n)
			return text[:m[0]] + fmt.Sprintf("; %d values", len(vals)-1+n)
		}
		sort.Strings(vals)
		return text[:m[0]] + "; values encountered: ['" + strings.Join(vals, "', '") + "']"
	}
	return text
}

// parse reads a validator's output: its warnings and errors, and the files
// go lists as not checked.
func parse(out string) (msgs []message, notChecked map[string]bool) {
	notChecked = map[string]bool{}
	for line := range strings.SplitSeq(out, "\n") {
		m := lineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if m[1] == "INFO" {
			if strings.Contains(m[3], " Not checked: the Go validator does not check") {
				notChecked[m[2]] = true
			}
			continue
		}
		msgs = append(msgs, message{m[1], m[2], normalize(m[3])})
	}
	return msgs, notChecked
}

// Diff is the outcome of comparing the two validators on one study.
type Diff struct {
	OnlyPython, OnlyGo []string
	NotChecked         []string // files go does not check, left out
}

// Compare lists the warnings and errors that only one validator reports,
// leaving out the files go does not check yet.
func Compare(pythonOut, goOut string) Diff {
	py, _ := parse(pythonOut)
	gm, skip := parse(goOut)
	count := map[string]int{}
	key := func(m message) string { return m.level + ": " + m.file + ":" + m.text }
	for _, m := range gm {
		count[key(m)]++
	}
	var d Diff
	for _, m := range py {
		if skip[m.file] {
			continue
		}
		k := key(m)
		if count[k] > 0 {
			count[k]--
			continue
		}
		d.OnlyPython = append(d.OnlyPython, k)
	}
	for _, m := range gm {
		if k := key(m); count[k] > 0 {
			count[k]--
			d.OnlyGo = append(d.OnlyGo, k)
		}
	}
	for f := range skip {
		d.NotChecked = append(d.NotChecked, f)
	}
	sort.Strings(d.NotChecked)
	return d
}

// Command is `validator-parity`.
func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validator-parity <study-dir>...",
		Short: "compare go's study validator with cbioportal-core's validateData.py",
		Long: `Validator-parity runs cbioportal-core's validateData.py and go's validator
(cbioportal-import validate) on each study, with the same portal
information, and lists the warnings and errors only one of them reports.
Files go does not check yet are left out. It prints how long each took.

The exit status is 1 when any study differs.`,
		Example: `  cbioportal-rewrite-test java-v7-to-go validator-parity \
    --validator cbioportal-core/scripts/importer/validateData.py \
    -p portal-info datahub/public/acbc_mskcc_2015`,
		Args: cli.ArgsBetween(1, -1),
	}
	fs := cmd.Flags()
	python := fs.String("python", "python3", "the Python interpreter")
	script := fs.String("validator", "/opt/cbioportal-core/scripts/importer/validateData.py", "validateData.py")
	info := fs.StringP("portal-info-dir", "p", "", "a directory of portal information files, for both validators")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *info == "" {
			return cli.Usagef("-p is required")
		}
		if err := checkRef(*script); err != nil {
			return err
		}
		portal, err := validate.LoadPortalInfo(*info)
		if err != nil {
			return err
		}
		w := cmd.OutOrStdout()
		fmt.Fprintf(w, "go's validator %s\n", validate.Matches())
		differ := false
		for _, dir := range args {
			start := time.Now()
			var pyOut bytes.Buffer
			c := exec.CommandContext(cmd.Context(), *python, *script, "-s", dir, "-p", *info)
			c.Stdout = &pyOut
			if err := c.Run(); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					return fmt.Errorf("%s: %w", dir, err)
				}
			}
			pyTime := time.Since(start)
			start = time.Now()
			var goOut bytes.Buffer
			p := *portal
			if _, err := validate.Study(validate.Options{StudyDir: dir, Portal: &p}, &goOut); err != nil {
				return fmt.Errorf("%s: %w", dir, err)
			}
			goTime := time.Since(start)
			d := Compare(pyOut.String(), goOut.String())
			report(w, dir, d, pyTime, goTime)
			differ = differ || len(d.OnlyPython)+len(d.OnlyGo) > 0
		}
		if differ {
			return cli.Exit(cli.ExitFailure, nil)
		}
		return nil
	}
	return cmd
}

// checkRef makes sure validateData.py comes from the cbioportal-core
// commit go's validator matches (validate.CoreRef). The commit is read
// from the REF file two folders above the script, which the image's
// /opt/cbioportal-core has; a checkout of cbioportal-core needs one
// written (docs/validator.md).
func checkRef(script string) error {
	path := filepath.Join(filepath.Dir(script), "..", "..", "REF")
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("cannot tell which cbioportal-core commit %s is from: %w (write the commit to that file)", script, err)
	}
	if ref := strings.TrimSpace(string(b)); ref != validate.CoreRef {
		return fmt.Errorf("%s is from cbioportal-core %s, but go's validator matches %s", script, ref, validate.CoreRef)
	}
	return nil
}

func report(w io.Writer, dir string, d Diff, pyTime, goTime time.Duration) {
	fmt.Fprintf(w, "%s: validateData.py %.1fs, go %.1fs; %d only from validateData.py, %d only from go\n",
		dir, pyTime.Seconds(), goTime.Seconds(), len(d.OnlyPython), len(d.OnlyGo))
	if len(d.NotChecked) > 0 {
		fmt.Fprintf(w, "  not checked by go: %s\n", strings.Join(d.NotChecked, ", "))
	}
	for _, l := range d.OnlyPython {
		fmt.Fprintf(w, "  validateData.py only: %s\n", l)
	}
	for _, l := range d.OnlyGo {
		fmt.Fprintf(w, "  go only: %s\n", l)
	}
}
