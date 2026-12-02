# Study validator

`cbioportal-import validate` checks a study's files before they are
imported. It does the same checks as cbioportal-core's `validateData.py`,
the validator that comes with the Java importer, and prints the same
messages. It is much faster: on a study with a 1.15 GB methylation file it
takes about 7 seconds. `validateData.py` needs well over an hour for that
study, because its check for repeated generic assay ids gets slower with
every row.

It checks every file type `validateData.py` checks, and can write the
same HTML report. The hub's pull request previews validate studies with it,
and can also run `validateData.py` to compare the two
([deployment.md](deployment.md#hubcbioportalorg)). This page lists the
checks, how they are compared with `validateData.py`, and the few places
where the two differ.

- [Running it](#running-it)
- [Output and exit status](#output-and-exit-status)
- [What it checks](#what-it-checks)
- [How parity is checked](#how-parity-is-checked)
- [Which validateData.py it matches](#which-validatedatapy-it-matches)
- [Known differences](#known-differences)

## Running it

```bash
cbioportal-import validate -s datahub/public/acbc_mskcc_2015 -p portal-info
```

| Option | What it does |
|---|---|
| `-s`, `--study-directory` | The study to check. |
| `-p`, `--portal-info-dir` | A folder of portal information files: `info.json`, `cancer-types.json`, `genes.json`, `genesaliases.json`, `genesets.json`, `genesets_version.json` and `gene-panels.json`. These are the files `validateData.py -p` reads. The hub's import job writes them from the hub's API. A missing file turns off the checks that need it. The one exception is `genesaliases.json`: without it, genes are checked against `genes.json` alone, and the report starts with a note saying so. |
| `-n`, `--no-portal-checks` | Skip the checks that need the portal's information, such as whether a gene is known. |
| `-m`, `--strict-maf-checks` | Report the mutation file's allele and validation column problems as errors, not warnings (`validateData.py -m`). |
| `--html-table` | Also write the report as an HTML page to this file (`validateData.py --html_table`). |

## Output and exit status

Each message is one line, in `validateData.py`'s format:

```
WARNING: data_cna.txt: lines [3, 4, 6, (81 more)]: Gene symbol not known to the cBioPortal instance. This record will not be loaded.; values encountered: ['MARCH10', 'SEPT4', 'SEPT9', '(81 more)']
```

Messages with the same level, file and text are combined into one line.
The line lists the first three line numbers, columns and values, and how
many more there are. Messages come in the order they first happened, with
an empty line wherever the file changes.

The exit status is also `validateData.py`'s:

| Status | Meaning |
|---|---|
| 0 | No warnings or errors. |
| 3 | Warnings, no errors. |
| 1 | Errors. |
| 2 | The study could not be checked, for example because the folder has no meta files. |

The HTML report is the page `validateData.py --html_table` writes, with
the same markup character for character (as `validateData.py` renders it
with Jinja2 3.1): one table of messages per file, with every line number
and value of a message behind a "See all values" link.

## What it checks

| Files | Checks | Go validator |
|---|---|---|
| Meta files and case lists | Each line has a `key: value` form. The file type is known, and all its required fields are there. Unknown fields get a warning. The alteration type, datatype and `stable_id` form a known profile. Every file names the same study. `stable_id`s are valid and unique. The study's name and other fields are not too long. `pmid` is a list of numbers. The reference genome is known. Gene panels in `gene_panel` exist. `show_profile_in_analysis_tab` is `false` for continuous and log2 CNA. Segment and GISTIC files use hg19 or hg38. | Yes |
| The study as a whole | There is one study file, one sample file and at most one patient file. The study's cancer type is known. The case lists the data needs exist (`_all`, `_sequenced`, `_cna`, `_cnaseq`). Z-score and GSVA profiles name a source profile that is in the study. The tags file is YAML or JSON. | Yes |
| Case lists | The `stable_id` starts with the study id and is unique. The category is valid and not used twice. Samples are listed once, without spaces, and are in the sample file. | Yes |
| Every data file | The file can be read and is UTF-8. It has a header. It uses tabs, not quotes. It has one kind of line break. Lines are not blank and do not start with `#`. Each line has as many columns as the header. The header has no repeated columns and has the required ones. | Yes |
| Clinical sample and patient files | Four lines of attribute definitions with valid datatypes and priorities. Attribute names are upper case. Fixed attributes, such as `AGE` or `OS_STATUS`, have the right level and datatype. `MUTATION_COUNT` and `FRACTION_GENOME_ALTERED` are not given. Numbers and booleans are valid. Ids have only allowed characters and are not repeated. No values look like dates Excel made by mistake. Survival statuses are valid. Each patient has samples, and each sample's patient has data. | Yes |
| Timeline files | The first four columns, valid start dates, colors and shapes. | Yes |
| CNA (discrete, log2, linear), expression and methylation matrices | Gene columns come before sample columns. Every sample is in the sample file. Each gene is known to the portal and listed once. Values are numbers or `NA`, or for discrete CNA one of -2, -1.5, -1, 0, 1, 2 and `NA`. | Yes |
| Generic assay matrices | The `ENTITY_STABLE_ID` column and the columns in `generic_entity_meta_properties` are there. Entity ids are valid and unique. Samples or patients are in the clinical files. Values are numbers without `NaN` or infinity (a warning for whole numbers), `yes`/`no`/`true`/`false`, or the categories of `ARMLEVEL_CNA`. | Yes |
| Discrete CNA in long format, and driver annotations | Values, repeated genes per sample, and the `cbp_driver` columns. | Yes |
| Mutation files (MAF) | Required columns, gene names, positions, allele columns, variant classifications, SWISSPROT ids, mutation status, duplicates, off-panel variants. | Yes |
| Structural variant files | Gene ids for both sites, genome build, status, duplicates. | Yes |
| Segment files | Chromosomes, positions within the chromosome, numbers. | Yes |
| Gene panel matrix | Panels exist, samples are listed once and in the sequenced case list. | Yes |
| Protein (RPPA) files | The `Composite.Element.REF` column and values. | Yes |
| GSVA scores and p-values | Values in range, the same genes and samples in both files. | Yes |
| GISTIC and MutSig files | Cytobands, peaks, genes and q-values. | Yes |
| Cancer type files | Types, colors and parents. | Yes |
| Resource files | Resource ids, types and links. A resource's `CUSTOM_METADATA` contract is a JSON object with a `fields` list, and each field has a `key`, a known `type`, true-or-false flags and no unknown keys. The `METADATA` values of sample, patient and study resources are JSON objects, and carry only the keys their resource's contract declares. | Yes |

## How parity is checked

The goal is the same output as `validateData.py`, message for message.
Two tools check this:

- **Unit tests** (`internal/validate`). The folder `testdata` holds small
  studies that break each check on purpose. For each one, the file
  `<study>.expected` is what `validateData.py` printed for it, and
  `<study>.expected.html` its HTML report. The tests check that the Go
  validator prints the same lines with the same exit status, and writes
  the same HTML. To record a new expected output, run `validateData.py -s
  <study> -p portal-info` (with `--html_table <study>.expected.html`) from
  `testdata`, with Jinja2 3.1 installed, as in the image. cbioportal-core's
  `requirements.txt` asks for Jinja2 2.11, which orders the report's files
  differently. The one exception is `python_crashes`, where
  `validateData.py` stops with a Python error (see
  [Known differences](#known-differences)).
- **`validator-parity`**. This command runs both validators on real
  studies and lists the warnings and errors only one of them reports:

  ```bash
  cbioportal-rewrite-test java-v7-to-go validator-parity \
    --validator cbioportal-core/scripts/importer/validateData.py \
    -p portal-info datahub/public/acbc_mskcc_2015 datahub/public/brca_tcga_pub
  ```

  It only runs a `validateData.py` from the commit the Go validator matches (see
  below). It reads that commit from a `REF` file two folders above the
  script. The image's `/opt/cbioportal-core` has one. For your own copy,
  download that commit and write the file:

  ```bash
  ref=e95442b807053a02ccdeeef18249a4de00d25f52   # validate.CoreRef
  mkdir cbioportal-core
  curl -fsSL https://codeload.github.com/cBioPortal/cbioportal-core/tar.gz/$ref \
    | tar -xz -C cbioportal-core --strip-components=1
  echo $ref > cbioportal-core/REF
  ```

## Which validateData.py it matches

The Go validator matches one version of `validateData.py`: the
cbioportal-core commit in `validate.CoreRef` (in
`internal/validate/version.go`). This is the same commit as
`CBIOPORTAL_CORE_REF` in the Dockerfile, the `validateData.py` the image
ships. The validator's first output line says which commit it matches, as
does `cbioportal-import --version`:

```
cbioportal-import validate matches cbioportal-core validateData.py at e95442b
```

A unit test fails when the two commits differ. To move to a newer
cbioportal-core:

1. Set the new commit in both `CBIOPORTAL_CORE_REF` and `validate.CoreRef`.
2. Compare the old and new `scripts/importer/validateData.py` and
   `cbioportal_common.py`. List any new or changed checks in
   [What it checks](#what-it-checks), and port them.
3. Record the fixtures' expected output again with the new
   `validateData.py`, and run `validator-parity` on a few real studies.
   Both must show no differences.

## Known differences

- `validateData.py` lists some values in a random order, because it keeps
  them in a Python set. These are the attributes defined at both sample and
  patient level, and the patients with samples but no patient data. The Go
  validator sorts them.
- `validateData.py` combines messages by the line of its own code that
  logged them. The Go validator combines them by their text. The two only
  differ if two places log the same text about the same file, which no
  check does today.
- `validateData.py` stops with a Python error on some broken files. The
  Go validator reports the problems it can and carries on. These are:
  - a matrix or mutation line with fewer columns than the header;
  - a `Start_Position` or `End_Position` that is not a number (the Go
    validator reports it as not an integer and skips the allele position
    checks for that line);
  - a GSVA score or p-value that is not a number (reported as "Value is not
    a real number");
  - a segment file with extra columns (the Go validator ignores them);
  - a negative segment position on an unknown chromosome (the Go validator
    reports the chromosome only);
  - a resource line with a `METADATA` value but no `RESOURCE_ID` cell (the
    Go validator checks the value and skips the contract check for it);
  - a `CUSTOM_METADATA` field key that is a number, when that resource's
    rows carry metadata (the Go validator leaves such keys out, since no
    metadata key can match them).
- `validateData.py` lists the extra genes of a CNA driver annotation file
  in a random order (a Python set); the Go validator sorts them.
