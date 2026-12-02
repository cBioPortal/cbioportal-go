package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	"github.com/cbioportal/cbioportal-go/internal/validate"
)

// validateOutcome is the closing line validateData.py prints for each exit
// status.
var validateOutcome = map[int]string{
	0: "succeeded",
	1: "failed",
	2: "not performed as problems occurred",
	3: "succeeded with warnings",
}

func newValidateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "validate -s <study-dir> (-p <portal-info-dir> | -n)",
		Short: "check a study's files before import, like cbioportal-core's validateData.py",
		Long: `Validate checks a study directory the way cbioportal-core's validateData.py
does and prints the same messages: one line per problem, as
"LEVEL: file: line N: message; value encountered: 'x'". It ` + validate.Matches() + `
(the first line of its output says so too).

It checks the meta files, the case lists, the clinical and timeline files
and the matrix files (CNA, expression, methylation and generic assay). It
lists the other data files as not checked yet.

The exit status is validateData.py's: 0 valid, 1 errors, 2 not validated,
3 warnings only.`,
		Example: `  cbioportal-import validate -s datahub/public/acbc_mskcc_2015 -p portal-info
  cbioportal-import validate -s datahub/public/acbc_mskcc_2015 -n`,
		Args: cli.ArgsBetween(0, 0),
	}
	fs := cmd.Flags()
	study := fs.StringP("study-directory", "s", "", "the study directory")
	info := fs.StringP("portal-info-dir", "p", "", "a directory of portal information files (info.json, genes.json, ...)")
	none := fs.BoolP("no-portal-checks", "n", false, "skip the checks that need the portal's information")
	strict := fs.BoolP("strict-maf-checks", "m", false, "report the mutation file's allele and validation checks as errors, not warnings")
	htmlPath := fs.String("html-table", "", "also write the report as an HTML page to this file")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *study == "" {
			return cli.Usagef("-s is required")
		}
		if (*info == "") == !*none {
			return cli.Usagef("give one of -p and -n")
		}
		opts := validate.Options{StudyDir: *study, StrictMAF: *strict}
		if *info != "" {
			p, err := validate.LoadPortalInfo(*info)
			if err != nil {
				return cli.Exit(2, err)
			}
			opts.Portal = p
		}
		if *htmlPath != "" {
			f, err := os.Create(*htmlPath)
			if err != nil {
				return cli.Exit(2, err)
			}
			defer f.Close()
			opts.HTML = f
		}
		fmt.Fprintf(cmd.OutOrStdout(), "cbioportal-import validate %s\n", validate.Matches())
		status, err := validate.Study(opts, cmd.OutOrStdout())
		if err != nil {
			return cli.Exit(2, err)
		}
		if f, ok := opts.HTML.(*os.File); ok {
			if err := f.Close(); err != nil {
				return cli.Exit(2, err)
			}
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Validation of data %s.\n", validateOutcome[status])
		if status != 0 {
			return cli.Exit(status, nil)
		}
		return nil
	}
	return cmd
}
