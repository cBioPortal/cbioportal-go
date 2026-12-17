# Configuration

This page explains how to set up go's two main programs. `cbioportal-import`
loads study files into ClickHouse, the database go runs on.
`cbioportal-api` is the web server that answers API requests and serves the
cBioPortal website. The page covers their commands and settings, login, saved
sessions, and monitoring. The other programs are described elsewhere:
`cbioportal-curate` in the [README](../README.md#run-a-portal-on-your-own-computer),
`cbioportal-ops` in [Deployment](deployment.md), and
`cbioportal-rewrite-test` in [Parity with Java](rewrite/parity.md). Each
prints its settings with `-h`.

## Contents

- [cbioportal-import](#cbioportal-import)
  - [Options of single commands](#options-of-single-commands)
  - [Fitting a build to the ClickHouse servers](#fitting-a-build-to-the-clickhouse-servers)
- [cbioportal-api](#cbioportal-api)
  - [Where the frontend comes from](#where-the-frontend-comes-from)
  - [Limits on bulk requests](#limits-on-bulk-requests)
  - [Website paths](#website-paths)
- [Portal properties](#portal-properties)
- [Login and study authorization](#login-and-study-authorization)
  - [Optional sign-in](#optional-sign-in)
  - [Login sessions in Redis](#login-sessions-in-redis)
  - [Data access tokens](#data-access-tokens)
  - [A shared user with a password](#a-shared-user-with-a-password)
  - [Moving a SAML portal](#moving-a-saml-portal)
  - [Java names](#java-names)
- [Sessions](#sessions)
- [Metrics and logs](#metrics-and-logs)

Both programs print all their options with `-h`. To see which build you
are running, use `version` (or `--version`). It prints something like
`cbioportal-api 6b38ed6 (2026-10-02T09:15:00Z)`. That is the git commit the
program was built from and the time of that commit. A `+dirty` after the
commit means the build had changes that were not committed. The rules all
the programs share, such as `--json`, `--dry-run` and the exit codes, are
in [Command-line conventions](cli.md).

## cbioportal-import

The importer works in steps. `ingest` copies a study's files as they are
into a staging database (the "raw" database). `transform` then builds the
tables the API reads, in the portal database. Reference data, such as
genes and cancer types, goes into a third database (the "ref" database).

```
$ cbioportal-import help
...
Commands:
  plan              list a study's data files and the staging tables they load into
  ingest            stage a study's data files in the raw database
  remove-study      delete studies' staged rows from the raw database
  ingest-case-lists restage only the case lists of one or more studies
  load-reference    load genes, gene aliases and cancer types from a seed dump
  load-genesets     load gene sets and their hierarchy into the reference database
  load-gene-panels  load gene panel definitions into the raw database
  import-study      import studies into a portal that is being served
  fetch-datahub     check out datahub studies with their LFS files
  transform         build the portal database's tables from the raw and reference databases
  validate          check a study's files before import, like cbioportal-core's validateData.py
  version           print the version
  completion        print a shell script that completes this program's commands and flags
  help              show the help of a command
```

```bash
cbioportal-import plan <study-dir>                                  # no ClickHouse needed
cbioportal-import ingest <study-dir> --db cbioportal_raw
cbioportal-import remove-study <study-id>... --db cbioportal_raw --dry-run   # what it would delete
cbioportal-import remove-study <study-id>... --db cbioportal_raw     # then transform
cbioportal-import ingest-case-lists <study-dir>... --db cbioportal_raw
cbioportal-import load-reference <seed.sql.gz> --db cbioportal_ref
cbioportal-import load-genesets <genesets.gmt> --version msigdb_7.5.1 \
  [--supp <supp-genesets.txt>] [--hierarchy <tree.yaml>] --db cbioportal_ref
cbioportal-import load-gene-panels <panels-dir> --db cbioportal_raw
cbioportal-import transform --raw-db cbioportal_raw --db cbioportal --ref-db cbioportal_ref
cbioportal-import fetch-datahub <dir> <study-path>...               # e.g. public/acbc_mskcc_2015
cbioportal-import import-study <study-dir>... --db cbioportal        # ingest + transform on a served portal
cbioportal-import validate -s <study-dir> -n                        # see the study validator page
cbioportal-import completion bash > /etc/bash_completion.d/cbioportal-import
```

`import-study` does what `ingest` and then `transform` do, but it is safe
to run against a portal that people are using. It runs one import at a
time, and the portal keeps serving its old tables until the new ones are
ready. [Loading studies](deployment.md#loading-studies) shows it together
with `fetch-datahub`, which downloads studies from cBioPortal/datahub.

`load-genesets` replaces all gene sets. Gene sets are the reference data
for GSVA profiles. It does the same job as two scripts of the Java importer
(cbioportal-core): `importGenesetData.pl --new-version` and
`importGenesetHierarchy.pl`. The hierarchy file is the same YAML tree the
Java importer reads: nested `Category:` keys, each with a `Gene sets:` list.
Without a hierarchy file, the API names each gene set by its id and puts
them all under one node.

`cbioportal-import help <command>` (or `<command> -h`) shows a command's
options, their defaults, and examples. Options can come before or after the
other arguments. You can write them as `-db x`, `--db x` or `--db=x`.

Every command that connects to ClickHouse takes `--url`. Its default is the
`CLICKHOUSE_URL` environment variable, or `http://localhost:18123` if that
is not set. The ClickHouse user name and password come only from the
environment variables `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD`.

Commands that report a result take `--json` to print it as JSON instead.
`remove-study` and `import-study` take `--dry-run`, which reports what
they would change and changes nothing.

The importer exits with one of three codes:

| Code | Meaning |
|---|---|
| 0 | The command worked. |
| 1 | The command failed. It prints `cbioportal-import: <command>: <error>` to stderr. |
| 2 | The command line was wrong. A mistyped command or flag gets a suggestion, such as `(did you mean --raw-db?)`. |

### Options of single commands

These options belong to one command each. `cbioportal-import <command> -h`
lists all of a command's options.

| Command | Option | What it does |
|---|---|---|
| `ingest`, `import-study` | `--production-rules` | Stages a study as cBioPortal's production import does: it loads every `data_mutations*` file and adds `CANCER_TYPE` from OncoTree. |
| `transform` | `--raw-db`, `--ref-db` | The staging and reference databases to read. The defaults are `cbioportal_raw` and `cbioportal_ref`. |
| `transform` | `--from-prod` | Only for the move from Java. Builds go's tables from a clone of a Java cBioPortal production database, which `--ref-db` names. See [Deployment](deployment.md#mirroring-production). |
| `import-study` | `--raw-db`, `--ref-db` | The staging and reference databases. The defaults are the portal database's name with `_raw` and `_ref` added. |
| `import-study` | `--seed <seed.sql.gz>` | A seed file to load the reference data from, when the reference database has no genes yet. |
| `import-study` | `--gene-panels <dir>` | A folder of shared gene panels to load, when the raw database has none. |
| `import-study` | `--reload-panels` | Loads `--gene-panels` even when the raw database already has shared gene panels. |
| `import-study` | `--lock-wait` | How long to wait for another import to finish. The default is 2 hours. |
| `import-study` | `--lock-stale` | Another import's lock is taken over when its owner has not refreshed it for this long. The default is 10 minutes. |
| `import-study` | `--lock-table` | The name of the lock table in the raw database. The default is `_import_lock`. |
| `import-study` | `--owner` | The name this import holds the lock as. The default is the host name and the process id. |
| `fetch-datahub` | `--ref` | The datahub branch, commit or `pull/<N>/head` to check out. The default is `master`. |
| `validate` | `-s`, `-p`, `-n`, `-m`, `--html-table` | See [Study validator](validator.md). |

### Fitting a build to the ClickHouse servers

`transform` and `import-study` take these tuning options. They control how
much work a build gives ClickHouse at once. The defaults suit a ClickHouse
Cloud service whose replicas (the servers of the service) have 8 cores
and 32 GB of memory each. Each option can also be set with an environment
variable.

| Option | Environment variable | Default | What it sets |
|---|---|---|---|
| `--replicas` | `IMPORT_REPLICAS` | 2 | How many replicas a full build uses at once. |
| `--insert-threads` | `IMPORT_INSERT_THREADS` | 8 | How many threads write the rows of each insert. About one per core of a replica works best. |
| `--batch-studies` | `IMPORT_BATCH_STUDIES` | 50 | How many studies a full build adds to a big table at a time. Fewer studies need less memory. |
| `--study-fills` | `IMPORT_STUDY_FILLS` | 4 | How many tables an import of a few changed studies fills at once. |
| `--stage-studies` | `IMPORT_STAGE_STUDIES` | 3 | `import-study` only: how many studies are loaded into the raw database at once. The files of the next studies are read ahead while they load. |

A full build rebuilds every study. It happens the first time a portal is
built and when the reference data or the shared gene panels change. It
fills each big table, such as the gene expression and copy-number values,
in batches of studies. One replica writes the rows of an insert about as
fast as it can, so with `--replicas 2` the build sends two batches at
once, each to a replica of its own. Each replica then needs the memory of
one batch, as before. A ClickHouse Cloud service sends all of one
connection's queries to the same replica, so the importer keeps one
connection per replica it uses. With fewer replicas than `--replicas`, the
build uses the ones there are. A ClickHouse server that is not part of a
cluster always uses one.

Set `--replicas 1` when the replicas also serve a busy website and a
slower build is better than a busy website. On bigger replicas, set
`--insert-threads` to about the number of cores of one replica, and raise
`--batch-studies` as memory allows.

## cbioportal-api

`cbioportal-api` serves the API when it is started without a command. A
command, given first, does something else:

| Command | What it does |
|---|---|
| `cbioportal-api config [flags]` | Prints the settings the server would use, and where each value came from: a flag, an environment variable, the default, the properties file or an argument. Secrets show as `(redacted)`. |
| `cbioportal-api check [flags]` | Checks the settings, then reaches ClickHouse and its three databases, each sign-in provider and the login session store. It prints one line per check and exits with 1 if any check fails. |
| `cbioportal-api version` | Prints the version. |

All three take `--json`. The server exits with 0 when it stops normally,
1 when it fails while running, and 2 when the command line or the settings
are wrong. Then nothing has started.

Each server setting can come from a command-line flag or from an
environment variable. A flag wins over the environment variable, and the
environment variable wins over the default. The container image and the
Kubernetes setup use environment variables. On the command line, flags are
usually easier.

| Flag | Environment | Default | Meaning |
|---|---|---|---|
| `-port` | `PORT` | `8080` | The port to listen on. The server listens on all network interfaces (0.0.0.0). |
| `-clickhouse-url` | `CLICKHOUSE_URL` | `http://localhost:18123` | The address of ClickHouse's HTTP interface. For ClickHouse Cloud, use `https://<host>:8443`. |
| `-clickhouse-log-comment` | `CLICKHOUSE_LOG_COMMENT` | | A label added to every query. ClickHouse keeps it in its query log (`system.query_log`), so you can tell which deployment sent a query. |
| `-db` | `CBIOPORTAL_DB` | `cbioportal` | The portal database, built by `transform`. |
| `-raw-db` | `CBIOPORTAL_RAW_DB` | `cbioportal_raw` | The staging database, written by `ingest`. |
| `-ref-db` | `CBIOPORTAL_REF_DB` | `cbioportal_ref` | The reference database, written by `load-reference`. |
| `-clickhouse-bulk-max-memory` | `CLICKHOUSE_BULK_MAX_MEMORY` | `10GiB` | The memory one ClickHouse query of a bulk endpoint may use. `0` means no limit. See [Limits on bulk requests](#limits-on-bulk-requests). |
| `-clickhouse-bulk-max-time` | `CLICKHOUSE_BULK_MAX_TIME` | `10m` | How long one query of a bulk endpoint may run, including the time the client takes to read the answer. A number alone means seconds. `0` means no limit. |
| `-clickhouse-bulk-max-rows` | `CLICKHOUSE_BULK_MAX_ROWS` | `2000000000` | How many table rows one query of a bulk endpoint may read. `0` means no limit. |
| `-clickhouse-bulk-sort-spill` | `CLICKHOUSE_BULK_SORT_SPILL` | `1GiB` | The memory a sort in a bulk query may use before ClickHouse continues it on disk. `0` keeps ClickHouse's own setting. |
| `-frontend-dir` | `FRONTEND_DIR` | | A folder with a built frontend, so the website and the API share one address. The server serves its `index.html` as the portal's pages and its files under `/reactapp/` and `/images/`. See [Where the frontend comes from](#where-the-frontend-comes-from). |
| `-static-dir` | `CBIOPORTAL_STATIC_DIR` | | A folder of the portal's own files, such as its logo or a custom tab's script. Each file is served at its path inside the folder, so `static/images/logo.png` is served at `/images/logo.png`. These files come before the built-in ones, so a portal can also replace a built-in image this way. |
| `-frontend-url` | `FRONTEND_URL` | | The address of a frontend development server. The server passes the portal's pages, and every path it does not serve itself, on to it. Use this instead of `-frontend-dir`. |
| `-oncokb-url` | `ONCOKB_URL` | `https://public.api.oncokb.org/api/v1` | The OncoKB API. The frontend reaches it through the server's `/proxy/...` path. |
| `-site-banner`, `-site-banner-link` | `SITE_BANNER`, `SITE_BANNER_LINK` | | A notice (and an optional link) shown at the top of every page. This is useful for a preview site. |
| `-session-store` | `SESSION_STORE_FILE` | | A JSON file to save sessions in (virtual studies, groups, custom data). If it is not set, sessions live in memory and are lost on restart. It is not used with a session service, see [Sessions](#sessions). |
| `-auth-enabled` | `AUTH_ENABLED` | `false` | Requires a bearer token signed with HS256 on every request. It cannot be combined with `dat.method=oauth2`. |
| `-auth-default-user` | `AUTH_DEFAULT_USER` | | A single user name for development. Requests without a token are treated as this user. It cannot be combined with `authenticate=oauth2`. |
| `-metrics-addr` | `METRICS_ADDR` | | An address, such as `:9090`, where the server serves Prometheus metrics at `/metrics`. It is separate from the API's port. |
| `-access-log` | `ACCESS_LOG` | `false` | Writes one JSON line per request to stdout. |
| `-portal-properties` | `PORTAL_PROPERTIES` | | A portal properties file, see [Portal properties](#portal-properties). |

The login settings (`--login`, `--login-google-client-id` and the others)
and the login session settings (`--login-session-store`, `--redis-*`) are
described under [Login and study authorization](#login-and-study-authorization).

Secrets have no flag. Every user on a machine can see the command lines of
running programs (for example with `ps`), so secrets come only from
environment variables:

| Environment only | Meaning |
|---|---|
| `CLICKHOUSE_USER`, `CLICKHOUSE_PASSWORD` | The ClickHouse user name and password. If they are not set, ClickHouse's default user is used. `cbioportal-import` reads them too. |
| `ONCOKB_TOKEN` | The OncoKB API token that the `/proxy/...` path sends to OncoKB. The `oncokb.token` property sets it too, but the variable wins. With either one set, `/config_service` reports `oncoKbTokenDefined: true`. |
| `AUTH_JWT_SECRET` | The HS256 secret used to check bearer tokens. |
| `PUBLISHER_API_KEY` | The key needed to publish or unpublish a virtual study through `/api/public_virtual_studies`. The `session.endpoint.publisher-api-key` property sets it too. |
| `SESSION_SERVICE_URL`, `SESSION_SERVICE_USER`, `SESSION_SERVICE_PASSWORD` | The address of a cBioPortal session service, and its user name and password. They are used when the `session.service.*` properties are not set. See [Sessions](#sessions). |
| `CBIOPORTAL_PPROF_ADDR` | An address, such as `127.0.0.1:6060`, where the server serves Go's profiling pages (`net/http/pprof`). |

These two commands do the same thing:

```bash
cbioportal-api -db cbioportal -frontend-dir frontend/dist
PORT=8080 CBIOPORTAL_DB=cbioportal FRONTEND_DIR=frontend/dist cbioportal-api
```

When it starts, the server logs its version and the settings it uses:

```
sessions: session service http://session-service:5000/api/sessions/my_portal/
cbioportal-api 6b38ed6 (2026-10-02T09:15:00Z) listening on 0.0.0.0:8080 (clickhouse http://localhost:18123, db cbioportal, raw-db cbioportal_raw, ref-db cbioportal_ref)
portal properties: 5 used (authenticate, quick_search.enabled, session.service.url, skin.blurb, skin.title), 3 ignored (not used by this server: db.user, spring.datasource.password, spring.datasource.url)
```

### Where the frontend comes from

The frontend is the website's code: the scripts and styles that run in
the browser. The server can give the browser the frontend in three ways:

| Setting | What happens |
|---|---|
| `--frontend-assets-url` (Java name `frontend.url`) | The server sends the Java portal's page, and the browser loads the frontend's scripts and styles from this address. www.cbioportal.org works this way, with `https://frontend.cbioportal.org/`. A new frontend release then needs no new server. |
| `--frontend-dir` | The server sends a built frontend itself, from a folder. The container image does this with the frontend it was built with (`FRONTEND_DIR=/app/frontend`). |
| `--frontend-url` | The server passes the pages on to a frontend development server. This is for working on the frontend. |

If more than one is set, `--frontend-url` wins, then
`--frontend-assets-url`, then `--frontend-dir`. So setting
`--frontend-assets-url` on the container image is enough: the image's own
frontend is then not used. The server logs which one it uses when it
starts. With none of them, the pages load the frontend from the server's
own `/reactapp/`, which is empty, so only the API works.

`--frontend-assets-version` (Java name `app.version`) is added to the
frontend's file addresses, for example
`https://frontend.cbioportal.org/reactapp/main.app.js?2026-09-17`. Change it
when a new frontend is released, so browsers fetch the new files instead
of using old copies they have stored. www.cbioportal.org uses the release
date.

Both are go settings with environment variables:
`CBIOPORTAL_FRONTEND_ASSETS_URL` and `CBIOPORTAL_FRONTEND_ASSETS_VERSION`.
For example:

```bash
cbioportal-api --frontend-assets-url=https://frontend.cbioportal.org/ --frontend-assets-version=2026-09-17
```

The page that goes with this setting is the Java portal's page: it reads
`/js/load-frontend.js`, which writes the frontend's script and style tags.
It also honours the Java portal's switches for testing a frontend from
the browser: `?localdev=true` loads it from `https://localhost:3000/`, and
setting `localStorage.netlify` to a deploy preview's name loads that
preview.

### Limits on bulk requests

Some endpoints can return a whole profile of data at once: molecular data,
discrete copy number, generic assay data, gene panel data, mutations,
copy-number segments, co-expression, the expression and generic assay
enrichments, and the study download. go streams these answers, so the
server's own memory stays small. The cost lands on ClickHouse, which may be
shared with other services. So each query of these endpoints runs with
limits:

| Limit | ClickHouse setting | What happens |
|---|---|---|
| Memory (`10GiB`) | `max_memory_usage` | ClickHouse stops a query that needs more. Grouping (`GROUP BY`) moves to disk at half of it (`max_bytes_before_external_group_by`). |
| Time (`10m`) | `max_execution_time` | ClickHouse stops a query that runs longer. |
| Rows read (2 billion) | `max_rows_to_read` | ClickHouse refuses a query that would read more rows of its tables. It checks this before it starts reading, so the answer comes within a second. |
| Sort memory (`1GiB`) | `max_bytes_before_external_sort` | A larger sort continues on disk. The answer is the same, only slower. |

If a query stops before any data is sent, the client gets a 400 with a
message, as Java formats errors: `{"message": "This request needs more
database memory than one request may use. Ask for less data at a time: name
the genes (entrezGeneIds) or fewer samples, or page through the result with
pageSize and pageNumber. A whole study's data can be downloaded from its
study page."}`. If it stops after the answer has started, the
server breaks off the connection, so the client sees a broken transfer, not
a shorter list.

The defaults come from a week of the public portal mirror's query log. The
largest everyday queries (one gene across all profiles of a pan-cancer
study) use 7–9 GiB, and none ran longer than 2 minutes. The two that went
past 10 GiB were whole-profile pulls of 15 GiB. One of them pushed a 30 GiB
ClickHouse server to its limit. With the sort on disk, the 15 GiB pull
(124 million values) needs 1.3 GiB.

The row limit is three times the most rows any query of the website reads
(630 million, for co-expression in a large study). It stops requests for a
whole methylation profile of a pan-cancer study, which read 7 billion rows.
Such requests come from scripts, not the website. Without the limit they
ran for minutes, used up to 10 GiB, and often failed at the time limit
anyway.

### Website paths

The server answers the paths outside `/api/` as the Java portal does:

| Path | Answer |
|---|---|
| The portal's pages: `/`, `/index.html`, `/results/*`, `/study/*`, `/patient/*`, `/comparison/*`, `/mutation_mapper`, `/oncoprinter`, `/restore`, `/loading/*`, `/webAPI`, `/datasets`, `/news`, `/visualize`, `/ln`, `/encodedRedirect`, `/index.do`, `/case.do/*`, `/oncotree2genes` | The portal's page, see [Where the frontend comes from](#where-the-frontend-comes-from). It includes the portal's configuration, so the browser does not have to ask `/config_service` for it. A form posted to one of these paths, for a query too long for an address, is passed to the frontend as `window.postData`. |
| `/installations`, `/tutorials`, `/oql`, `/donate` | A redirect to the map of installations or to the documentation. |
| `/reactapp/…` | The frontend's code and styles. |
| A file in the static folder (`--static-dir`) | That file. It comes before everything below. |
| `/images/…`, `/js/…` | The Java portal's images and scripts, which are built into the server. Other `/images/…` files come from the frontend. |
| Anything else, such as `/about` or `/favicon.ico` | A 404 with Spring's error body. The frontend still shows its own pages, such as About, when you get there by clicking inside the website. |

Every answer also carries the security headers that Spring Security adds in
the Java portal. They tell the browser not to show the site inside a frame
of another site (`X-Frame-Options: DENY`), not to guess file types
(`X-Content-Type-Options: nosniff`), and not to cache answers
(`Cache-Control: no-store`). The frontend's code files are the exception:
browsers may cache them. A request that came in over HTTPS also gets
`Strict-Transport-Security`, which tells the browser to always use HTTPS.
Behind an ingress that ends HTTPS, the server learns this from the
`X-Forwarded-Proto` header.

## Portal properties

Portal properties set how the portal looks and behaves. They use the same
names as the Java portal. Examples are the `skin.*` properties (title,
blurb, logos, footer, example queries, quick-select buttons),
`priority_studies`, `quick_search.enabled` and `oncokb.public_api.url`.
You can pass them in two ways:

- **As arguments.** Any `--key=value` argument whose key is not one of the
  flags above is a portal property. This is how the Java portal is started
  too (`java -jar cbioportal.jar --skin.title=…`), so you can reuse an
  existing deployment's arguments as they are. A property needs both dashes
  and the `=`. If a property has the same name as a flag, put it in the
  file instead.
- **In a properties file**, named by `-portal-properties` or
  `PORTAL_PROPERTIES`. This can be an `application.properties` file or an
  older `portal.properties` file. Both use `key=value` lines.

Arguments win over the file, and the file wins over the built-in defaults.

```bash
cbioportal-api --skin.title="My portal" --quick_search.enabled=true
cbioportal-api --portal-properties=./portal.properties --skin.title="Preview"
```

**Secrets from the environment.** A property value can refer to an
environment variable with `${NAME}`, or `${NAME:default}` to give a
fallback. This works as in Spring Boot, the framework the Java portal uses.
The server looks up `NAME` at startup, in this order:

1. The arguments.
2. The environment. It tries `NAME` as written, then in upper case with
   `.` and `-` turned into `_`.
3. The properties file.

This keeps secrets such as OAuth2 client secrets and the Redis password out
of the image, the process list and the logs. The arguments or the file hold
only the placeholder, and the secret itself comes from an environment
variable (in Kubernetes, from a Secret). For example:

```bash
cbioportal-api --spring.security.oauth2.client.registration.google.clientSecret='${GOOGLE_PLUS_CONSUMER_SECRET}'
```

If a placeholder has no value and no default, the server stops at startup.
The error names the property and the placeholder, never a value.
Kubernetes only fills in `$(NAME)` in container arguments, so `${NAME}`
reaches the server unchanged.

**Reusing a cbioportal-docker-compose setup.** You can point the server at
the properties file your docker-compose setup already has. In current
versions this is `config/application.properties` (the Java container sees
it as `application.properties`). In older versions it is
`config/portal.properties`.

```bash
cbioportal-api -db cbioportal --portal-properties=../cbioportal-docker-compose/config/application.properties

docker run --rm --network host \
  -v "$PWD/config/application.properties:/app/application.properties:ro" \
  -e CBIOPORTAL_DB=cbioportal -e PORTAL_PROPERTIES=/app/application.properties \
  cbioportal/cbioportal-go
```

A few of the Java backend's server properties work here too:

| Properties | What they control |
|---|---|
| `cache.endpoint.enabled`, `cache.endpoint.api-key` | The `DELETE /api/cache` endpoint, which clears the metadata cache. |
| `sitemaps`, `robots.disallow_paths`, `robots.crawl_delay`, `robots.disallow_user_agents` | `/robots.txt`, `/sitemap_index.xml` and `/sitemap_study.xml`. |
| `robots.disallow_all` (go only) | When `true`, `/robots.txt` disallows every crawler and the sitemaps answer 404. Use it on preview sites. |
| `llms_txt.location` | A file served as `/llms.txt`. It can start with `file:`. The server reads it again every 5 minutes. |
| `feature.study.export` | Study downloads at `/export/study/<id>.zip`. |

These files often also hold settings for the Java backend itself, such as
`spring.datasource.*`, `db.*` and `security.*`. go does not use them and
ignores them. The startup log lists which keys were used and which were
ignored. It shows only the names, never the values, since values can be
passwords.

## Login and study authorization

By default the portal is open. Anyone can read every study, and nobody
logs in. The `--login` setting changes that:

| `--login` | What it does |
|---|---|
| `off` (the default) | Nobody logs in. Every study is open to everyone. |
| `optional` | Everyone may use the portal. Signing in lets users save virtual studies, groups and settings to their account. This is how www.cbioportal.org works. See [Optional sign-in](#optional-sign-in). |
| `required` | Users must log in, and they see only the studies their roles allow. |

Users log in through a sign-in provider, using OpenID Connect, a standard
way to log in through another service. go knows Google's and Microsoft's
settings, so these need only a client id and a secret. Any other provider,
such as Keycloak, needs its issuer address (the address the provider names
itself by) too:

```bash
# Keycloak; users must log in
export CBIOPORTAL_LOGIN_OIDC_CLIENT_SECRET=...
cbioportal-api --login=required \
  --login-oidc-name=keycloak \
  --login-oidc-issuer=https://keycloak.example.org/auth/realms/cbio \
  --login-oidc-client-id=cbioportal_oauth2 \
  --login-oidc-scopes=openid,email,roles \
  --login-oidc-user-name-claim=email
```

Every setting also has an environment variable, shown in the table. Client
secrets and the Redis password have no flag, only the variable, because
every user of a machine can see the command lines of running programs.

| Flag | Environment | Meaning |
|---|---|---|
| `--login` | `CBIOPORTAL_LOGIN` | `off`, `optional` or `required`, see above. |
| `--login-google-client-id` | `CBIOPORTAL_LOGIN_GOOGLE_CLIENT_ID` | Google sign-in: the OAuth client's id. The user name is the user's email address. |
| | `CBIOPORTAL_LOGIN_GOOGLE_CLIENT_SECRET` | Google sign-in: the client's secret. |
| `--login-microsoft-client-id` | `CBIOPORTAL_LOGIN_MICROSOFT_CLIENT_ID` | Microsoft sign-in, for work and personal accounts: the app registration's client id. The user name is the email address. |
| | `CBIOPORTAL_LOGIN_MICROSOFT_CLIENT_SECRET` | Microsoft sign-in: the client secret. |
| `--login-oidc-issuer` | `CBIOPORTAL_LOGIN_OIDC_ISSUER` | Any other provider: its issuer address. The server reads the provider's other addresses from it. |
| `--login-oidc-client-id` | `CBIOPORTAL_LOGIN_OIDC_CLIENT_ID` | The client's id at that provider. |
| | `CBIOPORTAL_LOGIN_OIDC_CLIENT_SECRET` | The client's secret. |
| `--login-oidc-name` | `CBIOPORTAL_LOGIN_OIDC_NAME` | The provider's name in the sign-in address `/login/oauth2/code/<name>`. The default is `oidc`. |
| `--login-oidc-scopes` | `CBIOPORTAL_LOGIN_OIDC_SCOPES` | The scopes to ask for, separated by commas. The default is `openid`. |
| `--login-oidc-user-name-claim` | `CBIOPORTAL_LOGIN_OIDC_USER_NAME_CLAIM` | The field of the login token that names the user, such as `email`. The default is `sub`. |
| `--login-roles-path` | `CBIOPORTAL_LOGIN_ROLES_PATH` | Where the login token lists the user's roles, as `claim::claim::...`. The default is `resource_access::cbioportal::roles`. |
| `--study-authorization` | `CBIOPORTAL_STUDY_AUTHORIZATION` | With `--login=optional`, `true` limits studies to the user's roles, as with `required`. |
| `--login-auto-redirect` | `CBIOPORTAL_LOGIN_AUTO_REDIRECT` | With one provider, `/login` goes straight to it (`true`, the default) instead of listing it. |
| `--login-basic-user` | `CBIOPORTAL_LOGIN_BASIC_USER` | Also one shared user who signs in with a password, see [A shared user with a password](#a-shared-user-with-a-password). |
| | `CBIOPORTAL_LOGIN_BASIC_PASSWORD_HASH` | The shared user's password, as a bcrypt hash. |
| `--login-basic-roles` | `CBIOPORTAL_LOGIN_BASIC_ROLES` | The shared user's roles, separated by commas. |

The sign-in addresses are `/login/oauth2/code/google` for Google,
`/login/oauth2/code/azure` for Microsoft, and `/login/oauth2/code/<name>`
for another provider. Register the full address with the provider, for
example `https://go.cbioportal.org/login/oauth2/code/azure`. These are the
same addresses the Java portal uses, so an existing app registration keeps
working.

`cbioportal-api check` reaches each configured provider and fetches its
signing keys, so you can test the settings before you start the server.

**The Java portal's names.** Each of these settings stands for one or more
of the Java portal's properties (Spring Security OAuth2). Those names work
too, in a properties file or as `--key=value` arguments, so a Java
portal's setup works unchanged:

```properties
authenticate=oauth2
spring.security.oauth2.client.registration.keycloak.client-id=cbioportal_oauth2
spring.security.oauth2.client.registration.keycloak.client-secret=${KEYCLOAK_CLIENT_SECRET}
spring.security.oauth2.client.registration.keycloak.client-authentication-method=client_secret_post
spring.security.oauth2.client.registration.keycloak.scope=openid,email,roles
spring.security.oauth2.client.provider.keycloak.issuer-uri=https://keycloak.example.org/auth/realms/cbio
spring.security.oauth2.client.provider.keycloak.user-name-attribute=email
spring.security.oauth2.client.jwt-roles-path=resource_access::cbioportal::roles
```

If a setting is given both ways, the two must agree. Otherwise the server
stops and names both. `cbioportal-api config` shows each setting and where
its value came from. The [table of Java names](#java-names) lists every
pair.

A few more details:

- Some provider settings have only a Java name, such as
  `client-authentication-method` and a provider's separate addresses
  (`authorization-uri`, `token-uri`, `user-info-uri` and `jwk-set-uri`).
  Set them as properties next to the go names.
- `redirect-uri` defaults to `{baseUrl}/login/oauth2/code/{registrationId}`.
- Without `issuer-uri`, the server does not check who issued the login
  token, as in Java. It still checks the token's signature, that it is for
  this client, and that it has not expired. This is how Microsoft sign-in
  for both work and personal accounts is set up: Microsoft's `common`
  addresses issue each token in the name of the user's own organization.
  The Microsoft registration has its own extra checks, described with the
  Microsoft settings below.
- Property names can be written in any of Spring's styles. `clientId`,
  `client_id` and `client-id` all mean the same.
- `{baseUrl}` is the address the browser uses. If a proxy or ingress in
  front of the server handles HTTPS, it must send the `X-Forwarded-Proto`
  header. It must also send `X-Forwarded-Host`, unless it passes on the
  original `Host` header.

How login works:

- A page sends the user to the provider's login. After logging in, the user
  comes back to the page they asked for. A form posted before the login is
  posted again.
- An `/api/**` request without a login session gets `401`. `/api/health`
  and `/api/public_virtual_studies` stay open to everyone.
- `/logout` ends the session at the portal and at the provider. Some
  providers, such as Google, have no way to end their session. Then
  `/logout` shows the "You are now signed out" page at
  `/login?logout_success`. That page does not send the user back to the
  provider, so they are not signed in again at once.
- The portal offers every provider that has a client id. If there is only
  one, `/login` goes straight to it, unless `--login-auto-redirect=false`.
  If there are several, `/login` lists them.

Which studies a user can read:

- A user's roles name the studies they may read, as in the Java portal. A
  role can be a study id, one of the study's `groups`, `ALL`, `ALL_TCGA` or
  `ALL_NCI_TARGET`.
- With `filter_groups_by_appname=true` (the default), only roles that start
  with `<app.name>:` count.
- Everyone gets the group named in `always_show_study_group`, such as
  `PUBLIC`.
- Lists of studies, profiles, sample lists, patients, samples and clinical
  attributes leave out studies the user cannot read. With
  `skin.home_page.show_unauthorized_studies=true`, the home page lists them
  anyway, marked as not readable.
- Asking one of those lists for a count only (`projection=META`, and
  `/api/studies/meta`) gives the number of records the list itself would
  return, so the count never says more than the user may see.
- A request that names a study the user cannot read gets `403`. The same
  endpoints under `/api/legacy/` and `/api/not-ready-yet/` serve the same
  data, so they are checked in the same way.
- A study's `readPermission` in `/api/studies` also depends on its import
  status, but only when `study_availability.enabled=true`. Then a study
  that is still being imported (status not 1) is not readable. Java
  does the same.

Login sessions end after 30 minutes without activity. They are kept in the
server's memory, so a restart logs everyone out. They can be kept in Redis
instead, see [Login sessions in Redis](#login-sessions-in-redis).

go does not support the other `authenticate` values (`saml`,
`saml_plus_basic`) or `authorization=true` (users and their permissions
stored in the database). With any of them, the server stops at startup
instead of running an open portal by mistake. A portal that signs in
with SAML can sign in through the same provider with OpenID Connect
instead, see [Moving a SAML portal](#moving-a-saml-portal).

### Optional sign-in

With `--login=optional`, the portal stays open, as on www.cbioportal.org.
Users who do not sign in get exactly what they would get with
`--login=off`. Signing in is optional. Signed-in users can save virtual
studies, groups and page settings to their account.

This is www.cbioportal.org's setup, with Google and Microsoft:

```bash
export CBIOPORTAL_LOGIN_GOOGLE_CLIENT_SECRET=... CBIOPORTAL_LOGIN_MICROSOFT_CLIENT_SECRET=...
cbioportal-api --login=optional \
  --login-google-client-id=<google client id> \
  --login-microsoft-client-id=<microsoft client id>
```

- Google's settings come built in. In the Java portal's names, a
  registration (or its `provider`) named `google` gets them by default, and
  any of these that you set yourself wins:

  | Setting | Default |
  |---|---|
  | Login page | `https://accounts.google.com/o/oauth2/v2/auth` |
  | Token address | `https://www.googleapis.com/oauth2/v4/token` |
  | Signing keys (JWKs) | `https://www.googleapis.com/oauth2/v3/certs` |
  | User info | `https://www.googleapis.com/oauth2/v3/userinfo` |
  | Issuer | `https://accounts.google.com` |
  | Scopes | `openid,profile,email` |
  | User name | the `sub` field (`--login-google-client-id` uses `email`) |
  | Redirect address | `{baseUrl}/login/oauth2/code/google` |

  You must register the redirect address with Google, for example
  `https://go.cbioportal.org/login/oauth2/code/google`. GitHub and Facebook
  do not support OpenID Connect, so go does not support them.
- Microsoft's settings come with `--login-microsoft-client-id`: Microsoft's
  `common` addresses (for work and personal accounts), the scopes
  `openid,profile,email`, and the email address as user name. In the Java
  portal's names, this is a registration named `azure` with these
  addresses, as on www.cbioportal.org.

  The email address is the user name, and saved sessions (virtual studies,
  groups, settings) belong to that name. Microsoft does not check the
  `email` claim for work and school accounts: the administrator of any
  organization can set any address. So go signs a user in only when
  Microsoft vouches for the address, and refuses the sign-in otherwise
  (the user lands on the login failure page, and the server log says why,
  without the user's data). Go also checks that the token's issuer is
  `https://login.microsoftonline.com/<tenant>/v2.0` for the token's own
  tenant. The sign-in is accepted when either:

  - the token's tenant is Microsoft's personal-account tenant
    (`9188040d-6c67-4c5b-b112-36a304b66dad`), where the account owner owns
    the address, or
  - the token has the claim `xms_edov` set to true. It means Microsoft
    verified that the address's domain belongs to the user's organization.

  Microsoft adds `xms_edov` only when the app registration asks for it.
  In the Azure portal, open the registration, then Token configuration,
  Add optional claim, choose token type ID, and tick `xms_edov`. (In the
  manifest, add `xms_edov` to `optionalClaims.idToken`.) Without it, work
  and school accounts cannot sign in; personal accounts still can.
- `/config_service` reports `authenticationMethod: optional_oauth2`, so the
  frontend shows its sign-in button. It also reports the signed-in user in
  `user_display_name` and `user_email_address`, or `anonymousUser` when
  nobody is signed in.
- The sign-in button opens `/login` in a new window. After the login, the
  provider returns to `/login/oauth2/code/{registrationId}`, which sends the
  window to `/`. The frontend then closes the window and reloads its
  settings.
- `/logout` ends the session and returns to `/`. The user stays logged in
  at the provider, as in Java.
- Signing in does not change which studies a user can read. Every study
  stays open to everyone. With `--study-authorization=true`, study access
  works as with `required`: signed-in users by their roles, and everyone
  else by `always_show_study_group` only.
- `dat.method=oauth2` needs `--login=required`, so it does not work here.

### Login sessions in Redis

Redis is a fast key-value database. With `--login-session-store=redis`,
login sessions, logins still in progress and data access token downloads
still in progress are kept in Redis. Then they survive a restart, and every
copy of the server shares them. Run more than one copy only with Redis: a
login that starts on one copy may come back to another.

```bash
export CBIOPORTAL_REDIS_PASSWORD=...
cbioportal-api --login=optional ... --login-session-store=redis \
  --redis-host=redis.example.org --redis-port=6379
```

| Flag | Environment | Meaning |
|---|---|---|
| `--login-session-store` | `CBIOPORTAL_LOGIN_SESSION_STORE` | `memory` (the default) or `redis`. |
| `--redis-host`, `--redis-port` | `CBIOPORTAL_REDIS_HOST`, `CBIOPORTAL_REDIS_PORT` | Where Redis runs. The defaults are `localhost` and `6379`. |
| `--redis-url` | `CBIOPORTAL_REDIS_URL` | Redis as one address instead, such as `rediss://user:pass@host:6380/0`. `rediss://` uses TLS. |
| `--redis-username` | `CBIOPORTAL_REDIS_USERNAME` | The Redis user, for Redis's access lists. |
| | `CBIOPORTAL_REDIS_PASSWORD` | The Redis password. |
| `--redis-database` | `CBIOPORTAL_REDIS_DATABASE` | The Redis database number. The default is `0`. |
| `--redis-tls` | `CBIOPORTAL_REDIS_TLS` | `true` connects with TLS. |
| `--redis-timeout` | `CBIOPORTAL_REDIS_TIMEOUT` | How long to wait for Redis, such as `5s` (the default). |

The Java portal's Spring Session properties work too
(`spring.session.store-type=redis`, `spring.data.redis.host` and so on, see
the [table of Java names](#java-names)).

- The keys start with `cbioportal-go:login:`. Each one holds JSON and
  expires after 30 minutes. The time starts over each time the session is
  used.
- go leaves the Java portal's own sessions alone. So go and Java can share
  one Redis, but a login on one does not log you in on the other.
- Without `--login-session-store=redis`, sessions stay in memory.
- The startup log names the store, such as `login sessions: redis
  host:6379`. It never shows the password.
- When Redis cannot be reached, `optional_oauth2` serves every request as
  if nobody is signed in, and `oauth2` answers `503`. Both log the error.

### Data access tokens

A data access token lets a script or program use the API as a logged-in
user. With `dat.method=oauth2` (and `authenticate=oauth2`), logged-in users
can download one with the portal's "Data Access Token" button, as in the
Java portal. The token is the provider's offline token, a long-lived token
the server can trade for short-lived ones.

```properties
dat.method=oauth2
dat.oauth2.clientId=cbioportal_oauth2
dat.oauth2.clientSecret=<secret>
dat.oauth2.issuer=https://keycloak.example.org/auth/realms/cbio
dat.oauth2.accessTokenUri=https://keycloak.example.org/auth/realms/cbio/protocol/openid-connect/token
dat.oauth2.userAuthorizationUri=https://keycloak.example.org/auth/realms/cbio/protocol/openid-connect/auth
dat.oauth2.jwkUrl=https://keycloak.example.org/auth/realms/cbio/protocol/openid-connect/certs
dat.oauth2.redirectUri=https://cbioportal.example.org/api/data-access-token/oauth2
# where the provider puts the user's roles in access tokens (default shown)
dat.oauth2.jwtRolesPath=resource_access::cbioportal::roles
# optional: only users with this authority may download a token
dat.filter_user_role=ROLE_<role>
```

**Getting a token.**

- `GET /api/data-access-token` sends the user to the provider and asks for
  the scope `openid offline_access`. The provider's client must allow
  `offline_access`, and `redirectUri` must be one of its allowed redirect
  addresses.
- The provider sends the user back to `/api/data-access-token/oauth2`.
  This downloads the file `cbioportal_data_access_token.txt`, which holds
  `token: <offline token>`.
- go adds a safety check that the Java portal does not have. The round trip
  carries an OAuth2 `state` value, tied to the browser by a cookie that
  lasts 10 minutes. A return without the cookie and its state gets `401`.
  So does a second use of the same ones.
- If `dat.filter_user_role` is set, go compares it with `ROLE_<role>` for
  each of the user's roles. Users without that role get `401`.

**Using a token.**

- An `/api/**` request with an `Authorization: Bearer <token>` header is
  logged in by the token alone.
- The server trades the token for a short-lived access token at
  `accessTokenUri`. It then checks that token's signature (with the keys at
  `jwkUrl`), its issuer and its expiry time.
- The user is the token's `sub` field, and the roles are at `jwtRolesPath`.
  Study access works as for a login session.
- A missing, revoked or invalid token gets `401`, even on paths that are
  otherwise open.
- go remembers checked tokens (at most 1024, stored by hash) until 30
  seconds before their access token expires. So when you revoke a token at
  the provider, it stops working within one access token's lifetime.

**Other rules.**

- `/api/data-access-tokens*` (listing and revoking tokens) answers `501`.
  You revoke tokens at the provider instead, for example in Keycloak's
  account console under "Applications", offline access.
- The server stops at startup in these cases: `dat.method=oauth2` without
  `authenticate=oauth2`, `dat.method=oauth2` together with `AUTH_ENABLED`,
  or any other `dat.method` value (`uuid`, `jwt`).
- `dat.ttl_seconds`, `dat.unauth_users` and the `uuid` and `jwt` settings
  belong to those other methods only.

Example of using a downloaded token:

```bash
curl -H "Authorization: Bearer $(sed -n 's/^token: //p' cbioportal_data_access_token.txt)" \
  https://cbioportal.example.org/api/studies
```

The data access token settings (`dat.*`) are cBioPortal's own names, so
they have no separate go names.

### A shared user with a password

Some scripts cannot follow a provider's sign-in. For them, the portal can
also have one shared user who signs in with a username and password. This
is the "basic" half of the Java portal's `authenticate=saml_plus_basic`,
and it uses the same addresses:

- `/j_spring_security_check` checks the `j_username` and `j_password`
  parameters (in a form post or the query string). If they are right, it
  starts a session and redirects to `/restful_login`. If not, it redirects
  to `/login?error`.
- `/j_spring_security_logout` ends the session and redirects to `/`.

The password is stored as a bcrypt hash, never in plain text. A bcrypt hash
is a scrambled form of the password that can check a password but not
reveal it. `htpasswd -nbB user password` prints one after the colon. The
shared user's roles decide which studies it can read, like a signed-in
user's roles. It works with `--login=required` or `--login=optional`.

```bash
export CBIOPORTAL_LOGIN_BASIC_PASSWORD_HASH='$2y$10$...'
cbioportal-api --login=required ... \
  --login-basic-user=portal-robot \
  --login-basic-roles=ALL
```

### Moving a SAML portal

SAML is an older sign-in standard. Providers such as Keycloak offer both
SAML and OpenID Connect for the same users. So a portal that signs in with
SAML through Keycloak can move to go by signing in through the same
Keycloak realm with OpenID Connect:

1. In Keycloak, add an OpenID Connect client to the realm, with the
   portal's sign-in address `https://<portal>/login/oauth2/code/keycloak`
   as a valid redirect address.
2. Make the client put the user's roles in its tokens. For realm roles,
   that is Keycloak's "realm roles" mapper with "Add to ID token" or "Add
   to userinfo" turned on. Then set `--login-roles-path=realm_access::roles`.
   These must be the same roles the SAML client sends, because they decide
   which studies each user can read.
3. Start go with `--login=required` and the `--login-oidc-*` settings,
   naming the provider `keycloak` (`--login-oidc-name=keycloak`).

A data access token setup (`dat.method=oauth2`) for the same realm works
unchanged. A shared user (`basic.username`, `basic.password` and
`basic.authorities`) works unchanged too, see
[A shared user with a password](#a-shared-user-with-a-password).

### Java names

This table is for moving a Java portal's login and frontend settings to
go's names.
Each go setting stands for the Java portal's properties on the right. In
the names below, `<name>` is the value of `--login-oidc-name` (default
`oidc`), and `spring…` is short for `spring.security.oauth2.client`.

| go setting | Java portal properties |
|---|---|
| `--login=off` | `authenticate=false` |
| `--login=optional` | `authenticate=optional_oauth2` |
| `--login=required` | `authenticate=oauth2` |
| `--login-google-client-id` | `spring….registration.google.client-id`, and `spring….provider.google.user-name-attribute=email` |
| `CBIOPORTAL_LOGIN_GOOGLE_CLIENT_SECRET` | `spring….registration.google.client-secret` |
| `--login-microsoft-client-id` | `spring….registration.azure.client-id`, `.scope=openid,profile,email`, and `spring….provider.azure.user-name-attribute=email`, `.authorization-uri`, `.token-uri` and `.jwk-set-uri` at `https://login.microsoftonline.com/common/...` |
| `CBIOPORTAL_LOGIN_MICROSOFT_CLIENT_SECRET` | `spring….registration.azure.client-secret` |
| `--login-oidc-issuer` | `spring….provider.<name>.issuer-uri` |
| `--login-oidc-client-id` | `spring….registration.<name>.client-id` |
| `CBIOPORTAL_LOGIN_OIDC_CLIENT_SECRET` | `spring….registration.<name>.client-secret` |
| `--login-oidc-scopes` | `spring….registration.<name>.scope` |
| `--login-oidc-user-name-claim` | `spring….provider.<name>.user-name-attribute` |
| `--login-roles-path` | `spring.security.oauth2.client.jwt-roles-path` |
| `--study-authorization` | `security.method_authorization_enabled` |
| `--login-auto-redirect` | `security.force_redirect_on_one_idp` |
| `--login-basic-user` | `basic.username` |
| `CBIOPORTAL_LOGIN_BASIC_PASSWORD_HASH` | `basic.password` |
| `--login-basic-roles` | `basic.authorities` |
| `--frontend-assets-url` | `frontend.url` |
| `--frontend-assets-version` | `app.version` |
| `--login-session-store=memory` | `spring.session.store-type=none` (or unset) |
| `--login-session-store=redis` | `spring.session.store-type=redis` |
| `--redis-url`, `--redis-host`, `--redis-port`, `--redis-username`, `--redis-database` | `spring.data.redis.url`, `.host`, `.port`, `.username`, `.database` |
| `CBIOPORTAL_REDIS_PASSWORD` | `spring.data.redis.password` |
| `--redis-tls` | `spring.data.redis.ssl.enabled` |
| `--redis-timeout` | `spring.data.redis.timeout` |

For example, go.cbioportal.org's Google sign-in written in Java names,

```
--authenticate=optional_oauth2
--spring.security.oauth2.client.registration.google.clientId=${GOOGLE_PLUS_CONSUMER_KEY}
--spring.security.oauth2.client.registration.google.clientSecret=${GOOGLE_PLUS_CONSUMER_SECRET}
--spring.security.oauth2.client.provider.google.user-name-attribute=email
```

is in go's names `--login=optional --login-google-client-id=$(GOOGLE_PLUS_CONSUMER_KEY)`,
with the secret in `CBIOPORTAL_LOGIN_GOOGLE_CLIENT_SECRET`.

## Sessions

Sessions here are things users save: virtual studies, groups, comparison
and results-view sessions, page settings, custom data and gene lists. They
use `/api/session/…` and `/api/public_virtual_studies`. go can keep them in
one of two stores:

- **The built-in store** (the default). It keeps sessions in the server's
  memory, or in the JSON file named by `SESSION_STORE_FILE`. It works for
  a single server process only.
- **cBioPortal's [session service](https://github.com/cBioPortal/session-service)**,
  set up with the same properties as the Java portal:

  ```properties
  session.service.url=http://session-service:5000/api/sessions/my_portal/
  # only when the session service requires basic authentication
  session.service.user=user
  session.service.password=pass
  ```

  Every copy of the server then shares the sessions. So do Java portals that
  use the same session service and the same portal name (`my_portal`
  above). Existing links, saved virtual studies and settings keep working.
  Without a properties file, the environment variables
  `SESSION_SERVICE_URL`, `SESSION_SERVICE_USER` and
  `SESSION_SERVICE_PASSWORD` do the same. `SESSION_STORE_FILE` is then not
  used. The startup log names the store, such as
  `sessions: session service http://…`. It never shows the password.

With the session service, go sends requests to it the same way the Java
backend does (its `SessionServiceController`):

- The service makes up the ids. If someone saves data that is already
  stored, the service returns the id of the existing session.
- Sessions carry the service's `source`, which is the portal name, and no
  `checksum`. In the built-in store, the source is `cbioportal`.
- The lists of a user's own items (saved virtual studies, groups and custom
  data for a study, gene lists, page settings) search for the user name as
  Java does. The search ignores case and matches any part of `data.users`
  (or `data.owner` for settings). So a user named `ann` also sees studies
  shared with `joanne@example.org`. The built-in store matches whole names
  only.
- When the service fails or does not answer within 30 seconds, go answers
  as Java does. Most endpoints answer `500` with Spring's error body.
  `GET /api/session/{type}/{id}` and the user's virtual studies answer a
  bare `500`. `/api/session/settings/fetch` answers a bare `400`. An
  unknown id is a `404`. go logs the failure without the password.

To publish a virtual study (`/api/public_virtual_studies/{id}`), the request
must send a key in the `X-PUBLISHER-API-KEY` header. The key is set by
`session.endpoint.publisher-api-key` or `PUBLISHER_API_KEY`. This applies
to both stores.

## Metrics and logs

Metrics are numbers that monitoring tools collect over time, such as how
many requests the server answered. With `-metrics-addr`, the server serves
them at `/metrics` on that address, in Prometheus's text format.
Prometheus, or Datadog's OpenMetrics check, can collect them. This address
is separate from the API's, so the metrics are never public through the
API's public address.

Each request is labelled with the route it matched, such as
`GET /api/studies/{studyId}`, not the full path. This keeps the number of
different labels small.

| Metric | Meaning |
|---|---|
| `cbioportal_http_requests_total{route,code}` | The number of requests, by route and status code. Code 499 means the client left (closed the page or gave up) before the answer was ready. |
| `cbioportal_http_request_duration_seconds{route}` | How long requests take, as a histogram. |
| `cbioportal_http_requests_in_flight` | The number of requests being answered right now. |
| `cbioportal_clickhouse_queries_total{outcome}` | The number of ClickHouse queries, by outcome: `ok`, `error` (ClickHouse reported an error) or `transport` (the query did not reach ClickHouse or got no answer). |
| `cbioportal_clickhouse_query_duration_seconds` | How long ClickHouse takes until the whole result is read. |
| `cbioportal_clickhouse_read_rows_total`, `…_read_bytes_total` | How many rows and bytes ClickHouse reports reading. |
| `cbioportal_metadata_cache_lookups_total{result}` | How often the metadata cache had the answer (hit) or not (miss). |
| `cbioportal_metadata_cache_entries`, `…_bytes` | How many answers the metadata cache holds, and about how much memory they take. The cache keeps at most about 64 MB. |
| `cbioportal_metadata_cache_evictions_total` | How many answers the metadata cache dropped to stay under its size limit. It drops the ones used least recently. |
| `cbioportal_logins_total{outcome}` | The number of OAuth2 logins, by outcome. |
| `cbioportal_data_access_token_checks_total{result}` | Data access token checks: answered from memory, traded at the provider, or rejected. |
| `go_*`, `process_*` | The Go runtime and the process: memory, garbage collection, goroutines, CPU and open files. |

With `-access-log`, the server writes one JSON line per request to stdout,
for a log collector to pick up. Each line has `method`, `route`, `path`,
`status`, `bytes`, `duration_ms`, `remote`, and `user` when someone is
logged in. `-clickhouse-log-comment` labels the deployment's queries in
ClickHouse's own query log (`system.query_log`).

In Kubernetes, Datadog collects the metrics when the pod has annotations
like these:

```yaml
ad.datadoghq.com/cbioportal-go.checks: |
  {"openmetrics": {"instances": [{"openmetrics_endpoint": "http://%%host%%:9090/metrics",
    "namespace": "cbioportal_go", "metrics": [".*"]}]}}
```
