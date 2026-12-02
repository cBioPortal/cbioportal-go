# Study validator

`cbioportal-import validate` checks a study's files before they are
imported. It does the same checks as cbioportal-core's `validateData.py`,
the validator that comes with the Java importer, and prints the same
messages. It is much faster: on a study with a 1.15 GB methylation file it
takes about 7 seconds. `validateData.py` needs well over an hour for that
study, because its check for repeated generic assay ids gets slower with
every row.

It covers part of what `validateData.py` checks so far. Files it does not
check yet are listed as "Not checked". This page lists every check
`validateData.py` makes and which ones the Go validator makes too.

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
| `-p`, `--portal-info-dir` | A folder of portal information files: `info.json`, `cancer-types.json`, `genes.json`, `genesaliases.json`, `genesets.json`, `genesets_version.json` and `gene-panels.json`. These are the files `validateData.py -p` reads. The hub's import job writes them from the hub's API. |
| `-n`, `--no-portal-checks` | Skip the checks that need the portal's information, such as whether a gene is known. |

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

## What it checks

| Files | Checks | Go validator |
|---|---|---|
| Meta files and case lists | Each line has a `key: value` form. The file type is known, and all its required fields are there. Unknown fields get a warning. The alteration type, datatype and `stable_id` form a known profile. Every file names the same study. `stable_id`s are valid and unique. The study's name and other fields are not too long. `pmid` is a list of numbers. The reference genome is known. Gene panels in `gene_panel` exist. `show_profile_in_analysis_tab` is `false` for continuous and log2 CNA. Segment and GISTIC files use hg19 or hg38. | Yes |
| The study as a whole | There is one study file, one sample file and at most one patient file. The study's cancer type is known. The case lists the data needs exist (`_all`, `_sequenced`, `_cna`, `_cnaseq`). Z-score and GSVA profiles name a source profile that is in the study. The tags file is YAML or JSON. | Yes, except the cancer type check when the study has its own cancer type file. |
| Case lists | The `stable_id` starts with the study id and is unique. The category is valid and not used twice. Samples are listed once, without spaces, and are in the sample file. | Yes |
| Every data file | The file can be read and is UTF-8. It has a header. It uses tabs, not quotes. It has one kind of line break. Lines are not blank and do not start with `#`. Each line has as many columns as the header. The header has no repeated columns and has the required ones. | Yes, for the file types below. |
| Clinical sample and patient files | Four lines of attribute definitions with valid datatypes and priorities. Attribute names are upper case. Fixed attributes, such as `AGE` or `OS_STATUS`, have the right level and datatype. `MUTATION_COUNT` and `FRACTION_GENOME_ALTERED` are not given. Numbers and booleans are valid. Ids have only allowed characters and are not repeated. No values look like dates Excel made by mistake. Survival statuses are valid. Each patient has samples, and each sample's patient has data. | Yes |
| Timeline files | The first four columns, valid start dates, colors and shapes. | Yes |
| CNA (discrete, log2, linear), expression and methylation matrices | Gene columns come before sample columns. Every sample is in the sample file. Each gene is known to the portal and listed once. Values are numbers or `NA`, or for discrete CNA one of -2, -1.5, -1, 0, 1, 2 and `NA`. | Yes |
| Generic assay matrices | The `ENTITY_STABLE_ID` column and the columns in `generic_entity_meta_properties` are there. Entity ids are valid and unique. Samples or patients are in the clinical files. Values are numbers without `NaN` or infinity (a warning for whole numbers), `yes`/`no`/`true`/`false`, or the categories of `ARMLEVEL_CNA`. | Yes |
| Discrete CNA in long format, and driver annotations | Values, repeated genes per sample, and the `cbp_driver` columns. | No |
| Mutation files (MAF) | Required columns, gene names, positions, allele columns, variant classifications, SWISSPROT ids, mutation status, duplicates, off-panel variants. | No |
| Structural variant files | Gene ids for both sites, genome build, status, duplicates. | No |
| Segment files | Chromosomes, positions within the chromosome, numbers. | No |
| Gene panel matrix | Panels exist, samples are listed once and in the sequenced case list. | No |
| Protein (RPPA) files | The `Composite.Element.REF` column and values. | No |
| GSVA scores and p-values | Values in range, the same genes and samples in both files. | No |
| GISTIC and MutSig files | Cytobands, peaks, genes and q-values. | No |
| Cancer type files | Types, colors and parents. | No |
| Resource files | Resource ids, types and links. | No |

## How parity is checked

The goal is the same output as `validateData.py`, message for message.
Two tools check this:

- **Unit tests** (`internal/validate`). The folder `testdata` holds small
  studies that break each check on purpose. For each one, the file
  `<study>.expected` is what `validateData.py` printed for it. The test
  checks that the Go validator prints the same lines with the same exit
  status. To record a new expected output, run `validateData.py -s <study>
  -p portal-info` from `testdata`.
- **`validator-parity`**. This command runs both validators on real
  studies and lists the warnings and errors only one of them reports:

  ```bash
  cbioportal-rewrite-test java-v7-to-go validator-parity \
    --validator cbioportal-core/scripts/importer/validateData.py \
    -p portal-info datahub/public/acbc_mskcc_2015 datahub/public/brca_tcga_pub
  ```

  It leaves out the files the Go validator does not check yet. It only
  runs a `validateData.py` from the commit the Go validator matches (see
  below). It reads that commit from a `REF` file two folders above the
  script. The image's `/opt/cbioportal-core` has one. For your own copy,
  download that commit and write the file:

  ```bash
  ref=61438ff5cea71f361ad938cafe4b5bb86d604180   # validate.CoreRef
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
cbioportal-import validate matches cbioportal-core validateData.py at 61438ff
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
- `validateData.py` stops with a Python error on some broken files, for
  example a matrix line with fewer columns than its gene columns. The Go
  validator reports the problems it can and carries on.
