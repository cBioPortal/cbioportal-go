# Architecture

This page explains how cbioportal-go is built. It follows a study from its
data files to the browser, shows where each part lives in the code, and lists
the outside libraries the project uses. Read it before you change the
importer or the API.

## Contents

- [Data flow](#data-flow)
- [Code layout](#code-layout)
- [The ClickHouse client](#the-clickhouse-client)
- [Dependencies](#dependencies)
- [ClickHouse rules](#clickhouse-rules)

## Data flow

All data lives in ClickHouse, a database built for fast counting and
summarizing over very large tables. Data moves through three databases:

| Database | What it holds |
|---|---|
| `cbioportal_raw` | The "staging" area. Each study file is copied here as it is, one table per kind of file. |
| `cbioportal_ref` | Reference data that every study shares: genes, gene aliases and cancer types. |
| `cbioportal` | The finished tables that the API reads. |

```
 study files (datahub-format TSVs)
        │  cbioportal-import ingest          copy the files in as they are
        ▼
 ClickHouse  cbioportal_raw  (staging)  +  cbioportal_ref  (genes, cancer types)
        │  cbioportal-import transform       build the API's tables with SQL
        ▼
 ClickHouse  cbioportal
        ▲
        │  SQL over HTTP
 cbioportal-api  ──  /api/*  cBioPortal REST API
                 ──  everything else: the website build (frontend/dist)
```

The importer follows a pattern called ELT: **e**xtract and **l**oad the
files first, then **t**ransform them inside the database. The Java importer
does it the other way around. It cleans each row in Java before it stores
it.

### Ingest: copy the files in

`cbioportal-import ingest` streams each study file into a staging table
whose columns match the file's columns. It does not check or clean the data
yet. Because there is little work per row, ClickHouse's own speed sets the
pace. For example, msk_impact_2017 (about 11,000 samples) loads in seconds.
Ingesting a study again replaces the old copy.

Each staging table is sorted by study and file. A table with a gene or
entity column, such as an expression or methylation matrix, is also sorted
by that column. The API reads a profile's data for a few genes straight
from these tables, and the extra sort lets it skip the other genes. A
staging table gets its sort order when it is created, so an older staging
database keeps the old order until it is rebuilt.

### Transform: build the API's tables

`cbioportal-import transform` reads the staging tables and builds the tables
the API uses. All of this work is done with SQL inside ClickHouse. It
follows the same import rules as the Java importer, cbioportal-core. For
example, it matches gene names to genes, builds the case lists, filters
mutations, and computes extra clinical attributes.

It builds two kinds of tables:

- the **normalized model**: one table per kind of thing (studies, samples,
  mutations, and so on), similar to the Java database, and
- the **`*_derived` tables**: wide tables, shaped for the study view page so
  its charts can be counted quickly. Each is sorted the same way as
  production's, for example by study, then gene, then profile type. A
  request for one gene in one study then reads only those rows, not the
  whole table.

`genetic_alteration_derived` holds every value of every expression,
copy-number, methylation and protein matrix: billions of values on all of
datahub. Instead of storing each value as its own row, the build stores one
row per gene and profile, with the values of all samples in a list
(`genetic_alteration_lines`), plus the sample list of each file
(`genetic_alteration_samples`). `genetic_alteration_derived` is a view that
unpacks those lists into one row per sample, so the API reads the same rows
as before. The lists are sorted by study, then profile type, then gene, so
a request for a few genes, or for one profile across all genes such as
co-expression, reads only those lists. Files stored the old way, one value
per row, and copy-number files in long format go into
`genetic_alteration_cells`, which the view also reads.

For a portal copied from Java's database, the timeline table is sorted by
study, then event id. That is the order the API returns a study's clinical
events in, so ClickHouse can send them as it reads them instead of sorting
millions of events in memory first. A projection keeps a second copy sorted
by patient for the patient page's timeline. The patient request turns off
reading in event order (the ClickHouse setting `optimize_read_in_order`),
because otherwise ClickHouse would pick the event-id order and read the
whole study.

A few rules keep the results the same as Java:

- Every table the API reads always exists, even when no study has that kind
  of data. It is just empty then.
- Studies, patients, samples, sample lists and segments get the same
  internal ids that the Java importer would give them. Studies are numbered
  in ingest order. Inside a study, ids follow the order in which the Java
  importer reads the folder and files. This matters because the Java API
  returns many lists sorted by these ids.

**Only the changed studies are built again.** Each table that holds many
studies keeps every study's rows in a separate part of the table (a
ClickHouse *partition*). When a transform finds that only some studies were
staged or removed since the last build, it builds just those studies, into
new tables beside the published ones. At the end it swaps each of those
studies' partitions into the published tables (ClickHouse's `REPLACE
PARTITION`), and a removed study's partitions are emptied. Importing one
study into a portal of hundreds then takes about as long as building that
one study.

Like the Java importer, this keeps the other studies' internal ids and gives
the changed study new ids after the highest one in use. So the changed study
sorts last, as a study imported again in Java does.

The transform builds every study again in three cases:

- more than half of the studies changed,
- something all studies share changed: the code that builds the tables,
  the reference genes, or the shared gene panels, or
- the changed study's data would give a table different columns.

The table `_transform_build` remembers what the last build used, and
`study_rank` remembers each study's internal id and ingest time.

The transform's version is a hash of the code that builds the tables (the
transform and the packages it uses to write SQL). `_transform_build` stores
it in the column `transform_version`. A new release that changes only
other code, such as the API, keeps the version, so the next import is still
a study build. Any change to that code, even to a comment, gives a new
version, and the next import builds every study.

**A full build keeps the tables that would come out the same.** Each
table and view gets a hash of its SQL, of the hashes of the tables it
reads, and of the staged studies and reference data. `_table_hashes`
stores them. When a new version builds every study but the studies are
the same, a table with the same hash as before is not built again. The
build reads the published table instead, and publishing leaves that table
where it is, so keeping a table takes no time. A table whose SQL changed is built again, and so is every
table that reads it. For example, a change to how the mutation count is
computed rebuilds the clinical tables, but not the expression and
copy-number values, which are most of the rows.

A changed study changes every table, so a full build with new or changed
studies keeps nothing. That is why an import first checks whether the
portal was built by another version of the transform. If so, it rebuilds
the portal before it stages its studies, while no study has changed, and
then imports the studies with a study build.

**A large build goes 50 studies at a time.** When a portal has more than 50
studies, a full build fills each table that holds many studies in batches
of 50, one query per batch. Then a query needs the memory of 50 studies, not
of every study. The tables whose internal ids count across all studies
(samples, patients, sample lists and copy-number segments) are still filled
in one query, so their ids stay in one sequence.

**A full build that stops part of the way can be resumed.** A full build
of all of datahub takes about an hour. If it stops, from an error or a lost
server, its finished tables stay under their temporary names, with a list of
the steps it finished. The next full build of the same studies, with the
same import times, keeps those tables and does only the rest. A table that
is filled 50 studies at a time keeps its finished batches. If anything
changed in between, such as a study staged again, it starts over. A build
that stopped while publishing also starts over.

**Nothing changes until the transform finishes.** Each table is first built
under a temporary name (`__next_<name>`). At the end, all new tables are
swapped in at once with ClickHouse's `EXCHANGE TABLES`, and the views are
recreated on top of them. So the API keeps serving the previous build while
a transform runs. If a transform fails, nothing changes.

`transform --from-prod` builds the same tables from a different source: a
copy of cBioPortal's production ClickHouse database. Most of them become
views over production's own `*_derived` tables. This is how go.cbioportal.org
gets the same data as www.cbioportal.org (see
[Deployment](deployment.md#mirroring-production)). It is needed only while
go replaces the Java cBioPortal.

### The API

`cbioportal-api` answers the cBioPortal REST API from the `cbioportal`
tables. It also serves the website build from the same address. The Java
backend ([cBioPortal/cbioportal](https://github.com/cBioPortal/cbioportal))
and the Java importer
([cbioportal-core](https://github.com/cBioPortal/cbioportal-core)) are the
reference for how things should behave. That covers fields, row order,
statistics and errors.

## Code layout

| Folder | What it contains |
|---|---|
| `cmd/cbioportal-import`, `cmd/cbioportal-api` | The two main programs: the importer and the API server. |
| `cmd/cbioportal-curate` | The program that runs a whole portal on one computer, with ClickHouse inside it, and its macOS app. |
| `cmd/apibench` | A tool that times slow, heavy API requests. |
| `cmd/e2ereport` | A tool that summarizes the results of an e2e test run. |
| `internal/parser`, `internal/ingest` | Reading study files and streaming them into staging tables. |
| `internal/studyimport` | Importing into a portal that is being served: the import lock and the import steps (`import-study`). |
| `internal/datahub` | Checking out datahub studies with their large (LFS) files (`fetch-datahub`). |
| `internal/reference` | Loading genes, aliases, cancer types and reference-genome genes from the seed file. |
| `internal/validate` | The study validator (`cbioportal-import validate`). |
| `internal/chdb` | Running ClickHouse inside a program (chDB), for `cbioportal-curate`. |
| `internal/transform` | The SQL that builds the normalized model and the `*_derived` tables. |
| `internal/api` | The API server: it puts the packages below together into one router. |
| `internal/api/core` | What every handler uses: the server state, Java's error answers and parameter checks, paging, streaming JSON, the queries that read the big study tables, and the metadata cache. |
| `internal/api/studies` | Studies, samples, patients, clinical data, sample lists, genes, cancer types, resources and study tags. |
| `internal/api/molecular` | Molecular profiles and their data: mutations, copy number, structural variants, generic assays, gene sets, gene panels, co-expression. |
| `internal/api/studyview` | The study view: its filter, counts, bins, charts, the clinical data table and treatments. |
| `internal/api/comparison` | Group comparison: enrichments, survival and clinical events. |
| `internal/api/session`, `internal/api/sessionstore` | Saved sessions and virtual studies, and where they are stored. |
| `internal/api/export` | Downloading a study as study files. |
| `internal/api/auth` | Logging in, who may read which study, and data access tokens. |
| `internal/api/portal`, `internal/api/apidocs` | The portal's own pages (frontend settings, status, sitemaps) and the API descriptions. |
| `internal/databin`, `internal/stats` | Copies of the Java portal's chart binning and statistics code, rewritten in Go. |
| `internal/javaorder` | Code that reproduces the order in which Java collections list their items, where that order shows up in answers. |
| `internal/config` | Reading settings, including an existing `portal.properties`. |
| `internal/metrics` | Server metrics in the Prometheus format. |
| `internal/cli`, `internal/buildinfo` | What the programs share: commands, flags, JSON output and exit codes (see [Command-line conventions](cli.md)), and the version number. |
| `internal/clickhouse` | The client that talks to ClickHouse (next section). |
| `ops/cbioportal.org` | The cBioPortal team's own jobs (`cbioportal-ops`): PR previews and hub.cbioportal.org imports. |
| `rewrite/java-v7-to-go` | Tools for the move from Java cBioPortal, run as `cbioportal-rewrite-test java-v7-to-go ...`: the production mirror, the nightly parity check, and `paritydiff`, which sends the same requests to go and to another server (such as www) and compares the answers. Deleting the folder removes them. |

## The ClickHouse client

`internal/clickhouse` talks to ClickHouse over its HTTP interface. You only
need this section if you work on database queries.

**Reading rows.** `ch.Query[T]` and `ch.QueryP[T]` read rows into Go
structs. They use ClickHouse's official Go driver (clickhouse-go) and its
compact binary "Native" format. The driver uses the same HTTP address,
login and metrics as everything else. Columns are matched to struct fields
by the fields' `json` names. The values come out exactly as they would from
ClickHouse's JSON output format (JSONEachRow).

Some results still go through JSONEachRow instead:

- columns of other types in a struct field, such as Tuple, Map,
  Date/DateTime, Decimal or UUID,
- rows read as `any` or as maps,
- fields of type `json.RawMessage` or with their own JSON decoding, and
- every error.

You can change this with the `CLICKHOUSE_DECODE` environment variable.
`CLICKHOUSE_DECODE=json` sends every read through JSONEachRow.
`CLICKHOUSE_DECODE=log` logs each statement that falls back to it.

Creating tables, inserting rows and reading plain text use plain HTTP
requests.

**Passing values safely.** Values that come from a request are never pasted
into the SQL text. They are sent as ClickHouse query parameters instead. The
SQL contains placeholders such as `{name:Type}`, and ClickHouse fills them
in. `ch.QueryP` does this. Inside `internal/api`, `core.SQLArgs` collects
the values while a statement is put together.

- Small parameters are sent in the URL.
- Larger ones are sent in a multipart/form-data request body.
- A list longer than one form field allows (ClickHouse's
  `http_max_field_value_size`, 128 KiB) is sent as a temporary "external
  table", and the placeholder selects from it.

`core.SQLLit` and `core.InList` still write values straight into the SQL. Use them
only for values chosen by the code, never for values from a request.

**Cache.** In `internal/api/core`, a small cache (`CachedQueryP`) keeps answers to
metadata queries.
Each entry is stored under its SQL text plus its parameter values.

## Dependencies

The project uses Go's standard library first. HTTP serving and routing,
JSON, gzip, the OncoKB proxy and profiling all come from it. So the whole
project builds with a plain `go build`.

Outside libraries are fine when they are official and well maintained and
pull in few other packages. Examples are vendor libraries such as
ClickHouse's Go driver, and the Go team's own `golang.org/x/...` packages.
A small, widely used community package is also fine when it saves real code
and brings almost no other packages with it. The project does not add
packages for things the standard library already does well, such as
routing, logging or validation.

Statistics code is copied by hand from Java, not taken from a Go library.
The results must match the Java backend (which uses commons-math and
Datumbox) down to the last digit. CI runs `govulncheck`, which checks
dependencies for known security problems, on every push.

The project uses these libraries directly:

| Library | What it is for |
|---|---|
| `github.com/ClickHouse/clickhouse-go/v2` | ClickHouse's official driver. It reads rows in the Native format over HTTP (see [the client](#the-clickhouse-client)). It brings along ch-go, compression (lz4, zstd, brotli), its Decimal type, and a few small packages. |
| `github.com/KimMachineGun/automemlimit` | Sets Go's memory limit to 80% of the container's memory limit when the API or the importer starts, so Go frees memory before the container runs out. |
| `github.com/spf13/cobra` | The subcommands of each program (such as `cbioportal-import ingest`), their help text, shell completion, and "did you mean" suggestions for a mistyped command. |
| `github.com/spf13/pflag` | GNU-style flags (`--db X` or `--db=X`), which may come before or after a folder name. Go's standard `flag` package stops reading flags at the first argument that is not a flag. |
| `go.yaml.in/yaml/v3` | Reading YAML files: study tags and the gene set hierarchy. This is the YAML organization's maintained version of yaml.v3. |
| `golang.org/x/crypto` | `bcrypt`, to check passwords for basic login against their stored hashes. |
| `github.com/ebitengine/purego` | Loading the chDB library without cgo (a way for Go to call C code), for `cbioportal-curate`. |
| `github.com/wailsapp/wails/v3` | The window of the macOS app, built by `make curate-app`. |
| `golang.org/x/sync` | `singleflight`, so that many requests for the same data share one database query. |

## ClickHouse rules

These rules come from how ClickHouse works. Each one says what the code
does and why.

- **Deletes only mark rows.** When a study or a file is ingested again,
  the importer removes its old rows with a lightweight `DELETE`. This marks
  the rows as deleted and hides them from every query, and ClickHouse
  removes them from disk later, during its background merges. The other
  way, `ALTER … DELETE`, rewrites every part of the table that holds one of
  the rows. That is many times slower: removing a 1,500-row study from a
  163-million-row table took 3 seconds instead of 52.
- **Matrix files are stored as lines.** A matrix file has a gene or entity
  per line and a value per sample. The importer stores each line as one
  row, with the line's values as a list (`<matrix>_lines`), and each
  file's sample ids once (`matrix_samples`). The matrix's own name, such
  as `mrna_expression_matrix`, is a view that unpacks the lines into one
  row per sample and gene, which is what the transform and the API read.
  A filter on study, profile or gene reaches the lines table's sort key,
  so reading one gene reads one line. Writing a 100 MB expression file
  this way takes about a second instead of ten, because ClickHouse stores
  about 20,000 rows instead of 12 million. A raw database created before
  this keeps storing those files as one row per value.
- **Clinical, mutation, structural variant and timeline files keep their
  columns in a map.** Their headers differ a lot between studies: after a
  few dozen studies the mutation table would have hundreds of columns,
  most of them empty for any one study. The importer stores each of these
  rows in `<table>_rows` with the provenance and order columns, plus one
  map from column name to value that holds the row's non-empty values.
  The table's own name, such as `mutation_extended`, is a view with one
  column per name any file of that type has had, so the transform and the
  API read the same columns as before. A file with a new column name
  replaces the view, which takes a fraction of a second. Adding a column
  to a table instead waits for every replica of a ClickHouse Cloud
  service, about a second each time. A raw database created before this
  keeps a column per header for these tables.
- **Unchanged files are not loaded again.** The raw database keeps a list
  of every staged file (`_staged_files`): its table, its row count and a
  fingerprint of the data file, its meta file and its position in the
  study. When a study is ingested again, a file with the same fingerprint
  and row count is skipped, so updating one file of a study loads only
  that file. The list also tells the importer which files were removed,
  without reading the staging tables. A study staged before the list
  existed is loaded in full once, and listed from then on. When ingest
  starts turning files into rows differently, `stageFormat` in
  `internal/ingest/manifest.go` is raised, so every file is loaded again.
- **Deletes wait until they are done.** The importer adds
  `SETTINGS lightweight_deletes_sync = 2`. ClickHouse then waits until every
  copy hides the old rows before the importer counts the new ones.
- **Every request asks for consistent copies.** ClickHouse Cloud keeps
  several copies of the database, and two requests in a row can reach
  different copies. An `INSERT` right after `ALTER … ADD COLUMN` could reach
  a copy that does not have the new column yet. Cloud also skips an inserted
  block of rows that is identical to an earlier one, so a file ingested
  again without changes would stay deleted. To avoid both problems, the
  importer sends every request with `alter_sync = 2`, `mutations_sync = 2`,
  `lightweight_deletes_sync = 2`, `select_sequential_consistency = 1` and `insert_deduplicate = 0`. A
  single-server ClickHouse ignores these settings.
- **A query stops when its visitor leaves.** Each API request queries
  ClickHouse with the request's own context. When the visitor closes the
  page or a script gives up, the API closes its connection to ClickHouse.
  ClickHouse then stops the query instead of running it to its time limit.
  ClickHouse only does this for a read-only user with the setting
  `cancel_http_readonly_queries_on_client_close = 1`, so give the API's
  user both.
- **Writes are sent in large pieces.** If a reader hands over one line at a
  time, the HTTP client sends many tiny pieces, which is slow. So
  `BodyReader.Read` fills its whole buffer each time. This makes loading a
  large file, such as a copy-number segment file, many times faster.
