// Package javaschema writes a go import in Java cBioPortal's database
// schema, so a Java cBioPortal can serve the same import as go, and compares
// two databases in that schema table by table.
package javaschema

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/cbioportal/cbioportal-go/internal/cli"
	ch "github.com/cbioportal/cbioportal-go/internal/clickhouse"
)

// Command is `java-schema` with its subcommands.
func Command() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "java-schema",
		Short: "write a go import in Java cBioPortal's schema, or compare two such databases",
	}
	cmd.AddCommand(writeCommand(), diffCommand())
	return cmd
}

func diffCommand() *cobra.Command {
	var url string
	var tables []string
	var examples int
	cmd := &cobra.Command{
		Use:   "diff <database A> <database B>",
		Short: "compare two databases in Java's schema, table by table",
		Long: `diff compares two databases in Java cBioPortal's schema, for example one
cbioportal-core imported and one go wrote. Internal ids are replaced by the
stable keys they stand for, so the two importers may number rows
differently. It prints one line per table, with example rows for each table
that differs, and fails when any table differs.`,
		Args: cli.ArgsBetween(2, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			diffs, err := Diff(ch.New(url, "default"), args[0], args[1], tables, examples)
			same := WriteReport(cmd.OutOrStdout(), diffs, args[0], args[1])
			if err != nil {
				return err
			}
			if !same {
				return cli.ErrReported
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&url, "url", "http://localhost:8123", "ClickHouse HTTP `URL`")
	cmd.Flags().StringSliceVar(&tables, "tables", nil, "compare only these `tables` (default: all)")
	cmd.Flags().IntVar(&examples, "examples", 5, "example rows to print per side for a table that differs")
	return cmd
}

func writeCommand() *cobra.Command {
	var cfg Config
	cmd := &cobra.Command{
		Use:   "write",
		Short: "write a go import in Java cBioPortal's schema",
		Long: `write keeps a database in Java cBioPortal's schema (release v7.2.8) up to
date with one go import, so that Java cBioPortal can serve the same import
as go (docs/rewrite/java-schema.md). A new database gets Java's tables and
go's reference data. Studies go imported since the last run are written
again, and studies go no longer has are deleted; the others stay as they
are.`,
		Args: cli.ArgsBetween(0, 0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cfg.DB == "" || cfg.RawDB == "" || cfg.RefDB == "" || cfg.JavaDB == "" {
				return cli.Usagef("--db, --raw-db, --ref-db and --java-db are required")
			}
			out := cmd.OutOrStdout()
			cfg.Logf = func(format string, a ...any) {
				fmt.Fprintf(out, "[java-schema %s] %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, a...))
			}
			return Write(cfg)
		},
	}
	f := cmd.Flags()
	f.StringVar(&cfg.URL, "url", "http://localhost:8123", "ClickHouse HTTP `URL`")
	f.StringVar(&cfg.DB, "db", "", "go's portal `database`")
	f.StringVar(&cfg.RawDB, "raw-db", "", "go's staging `database`")
	f.StringVar(&cfg.RefDB, "ref-db", "", "go's reference `database`")
	f.StringVar(&cfg.JavaDB, "java-db", "", "the `database` in Java's schema to bring up to date")
	f.IntVar(&cfg.Batch, "batch", 0, "write at most this many `studies` per pass, in go's import order (0: all in one pass)")
	return cmd
}
