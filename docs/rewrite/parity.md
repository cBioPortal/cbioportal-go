# Parity with Java

"Parity" means go gives the same answer as the Java backend for the same
request. This page explains the tools that check it: comparing go with
production (www.cbioportal.org) on real requests, the nightly job that does
this on a day's traffic, and the "Java oracle", a local Java server run on the same
test data as go.

## Contents

- [API parity with www.cbioportal.org](#api-parity-with-wwwcbioportalorg)
- [Logged production requests](#logged-production-requests)
- [Nightly parity job](#nightly-parity-job)
- [Java oracle](#java-oracle)

## API parity with www.cbioportal.org

"Parity" means go gives the same answer as Java. `rewrite/java-v7-to-go/paritydiff` sends a
list of API requests to two servers and compares the responses.

- The order of keys in JSON does not matter.
- Numbers match if they differ by less than one part in a million (1e-6),
  so they agree to about 6 significant digits. Rounding in the last digit
  of a float does not count as a difference.
- Options on each request can sort arrays whose order Java does not define
  (`unordered`, `unordered=key`, `ties=field`), drop keys (`ignore=`), or
  mark a difference as expected with its reason (`known="..."`), as
  expected only when go answers an empty list (`known-if-empty="..."`), or
  as expected only when go succeeds and Java fails with a 4xx or 5xx
  (`known-if-b-fails="..."`), or as expected only when Java answers 200
  with an empty body (`known-if-b-empty="..."`). Two more options accept a
  list that is missing some items on one side only. With
  `known-if-a-subset="..."`, every item go answers must also be in Java's
  longer list. With `known-if-b-subset="..."`, every item Java answers must
  also be in go's longer list. The option `sortvalues=KEY` (or
  `sortvalues=KEY:OTHERKEY=VALUE`, to read only objects whose OTHERKEY has
  that value, or `sortvalues=KEY:once`, to read `KEY` once from each list
  of objects that all repeat it, such as the rows of one sample in a clinical
  table sorted by patient id) names the field a list is sorted by. With
  `known-if-same-sort-values="..."`, a difference is expected only when both
  answers hold the same values of that field, so they differ only in which
  of the items that tie on it fall on a page. With
  `known-if-same-set="..."`, a difference is expected only when both answers
  hold the same items in another order, for a list whose order Java leaves
  unspecified. With `known-if-same-shape="..."`, a difference is expected
  only when both answers are pages of the same shape: lists have the same
  length, scalar fields such as totals and counts are equal, a table keyed
  by sample has the same number of keys, and the items hold the same field
  names across them (an item may leave out a field that has no value, so
  the names are collected over the whole list or table).
  It is for a paged list without a sort, or a paged keyword search that Java
  does not sort, where Java leaves which items fill the page unspecified. It reads the bodies token by token and keeps only
  the counts, the scalars and the distinct field sets, so it also works for
  bodies too large to decode. `known-if-same-set` needs bodies small enough
  to decode.
  Values inside lists are
  compared in order, and values inside an object keyed by sample are
  compared as a set.

Responses from the reference server are cached in `.parity/cache`, which git
ignores. They are fetched at most twice a second with a browser User-Agent,
so running the check again does not load www.

`test/parity/corpus.txt` holds about 275 requests the frontend makes. They
cover studies, samples, clinical data, profiles, mutations, copy number,
structural variants, molecular and generic assay data, study view, results
view, group comparison and patient view, on four studies
(acc_tcga_pan_can_atlas_2018, msk_impact_2017, acbc_mskcc_2015 and
lgg_ucsf_2014). Run it against an API serving a copy of production's data
(see [Deployment](../deployment.md#mirroring-production)):

```bash
go run ./rewrite/java-v7-to-go/paritydiff -a http://localhost:18091 -b https://www.cbioportal.org \
  -corpus test/parity/corpus.txt -q -dump .parity/dump
```

| Flag | Effect |
|---|---|
| `-q` | list only requests whose answers differ |
| `-run REGEXP` | run only matching requests |
| `-dump DIR` | save both responses of each difference |
| `-refresh` | fetch www's responses again instead of using the cache |

The command fails (non-zero exit status) when a request differs without a
`known` reason.

A request whose difference is expected is marked `known` in the corpus,
with its reason. [Java quirks](java-quirks.md) explains each kind of
difference: the Java bugs go fixes, and the answers go cannot match.

### Logged production requests

Production logs the API requests it receives in a ClickHouse table of logged
requests. `rewrite/java-v7-to-go/loggedgen` picks a sample of
them, GET and POST, in proportion to how often each endpoint is called.

It also marks requests whose difference is expected. The list is in
`rewrite/java-v7-to-go/loggedgen/known.go`:

- **Saved sessions:** sessions and custom data exist only in www's session
  store.
- **Server-specific fields:** version numbers in `/api/info` and the address
  in the API documentation.
- **Bugs in www:** Java bugs that go fixes, listed in
  [Java quirks](java-quirks.md#what-go-fixes). The treatments of the whole
  portal are marked only when go answers an empty list.
- **Paging go adds:** a page of an endpoint whose Java controller has no
  paging parameters, and the API documentation that lists them.
- **Parameters go adds:** the copy-number GET with an `entrezGeneId`.
  Java's GET has no gene parameter and answers every gene, while go
  answers that gene only. The difference is accepted when go's calls are
  all among Java's (`known-if-a-subset`).
- **Tied rows:** a page boundary falls among rows that Java leaves in no
  fixed order, such as samples with the same id in several studies.

Three kinds of requests are left out, because they ask for gigabytes,
too costly to replay every night:

- A profile's whole copy-number matrix (`discreteCopyNumberEventType=ALL`
  without genes). For Java only a POST body can name genes there. Java's
  GET has no gene parameter, so it answers every gene even when the
  address has an `entrezGeneId`, and such a GET is left out too.
- One page (`pageSize` or `pageNumber`) of a profile's values without
  genes. Java has no paging there and sends the whole matrix, so the
  answers would differ anyway: go sends just the page.
- A `molecular-data` fetch (POST) without `entrezGeneIds`, which asks
  for whole matrices. When such a body also has a field the filter does
  not have, such as `sampleIds` or `genes`, Java answers with nothing and
  go with the matrices.

The sample draws 30 spare requests per endpoint and drops those that are
left out, so an endpoint whose first draws are whole matrices still gets
its share from its other requests. An endpoint that has only such requests
in the window is not in the list.

`-annotate` marks an existing list again with the current expectations,
replacing earlier marks, and leaves out the requests now skipped. Compare against
Java on www.cbioportal.org, with go serving a copy of production built by
`transform --from-prod`:

```bash
go run ./rewrite/java-v7-to-go/loggedgen -n 500 > .parity/logged.txt      # needs CLICKHOUSE_URL/USER/PASSWORD
go run ./rewrite/java-v7-to-go/paritydiff -corpus .parity/logged.txt -b https://www.cbioportal.org \
  -ua 'Mozilla/5.0 (compatible; cbioportal-go-parity)' -a http://localhost:18091 -cache .parity/cache-api -q
```

In one run, 620 of 636 requests were identical and 16 were known
differences. One more request failed on www rather than differing: for a
study without clinical events, www can time out (HTTP 502), because Java then
reads the whole `clinical_event_data` table.

### Nightly parity job

`cbioportal-rewrite-test java-v7-to-go parity run` compares go.cbioportal.org
with Java on a day of real production traffic. For each request it reports
whether the answers are identical, a known difference, or unexplained.

The Java side is java.cbioportal.org: a private Java cBioPortal of the release
go matches, which reads the same copy of production's data as go. So both
always answer from the same import, and Java stays available after www moves
to go. Every request to it needs a password (HTTP basic auth). The run reads
it from the first line of `~/.config/cbioportal-go/java-reference-password`
(`--origin-b-password-file`), with the user `parity` (`--origin-b-user`).

It runs every night at 15:17 UTC, after the day's mirror update, from the
crontab of the machine that keeps the password. Seven clean nights in a row
are the bar for moving www.cbioportal.org's browser traffic to go (issue
#18). Run it by hand with:

```bash
go run ./rewrite/cmd/cbioportal-rewrite-test java-v7-to-go parity run [--day YYYY-MM-DD] [--dry-run]
```

`test/parity/nightly.sh` runs the same command. `parity run -h` lists
the settings. Each is a flag that falls back to an environment variable,
for example `--dir` to `PARITY_DIR`, `--origin-a` to `A` and `--rate` to
`RATE`.

**The request list.** `parity corpus` (or `test/parity/logged_corpus.sh`)
builds a list of about 5,000 logged requests. Every run builds a new list
first, so each night tests different requests:

- They come from the previous day (midnight to midnight, UTC) of
  that table. `CORPUS_SINCE` and `CORPUS_UNTIL` set
  another window. Each distinct request counts once.
- Only requests to www.cbioportal.org and api.cbioportal.org, only read-only
  endpoints, only those that returned 200 with a complete body.
- Busy endpoints get more requests, growing with the square root of their
  volume, with at least 3 each.
- A quarter (`CORPUS_API_SHARE`) comes from api.cbioportal.org and the rest
  from www.cbioportal.org, most of it the website's own requests. Entries
  from api.cbioportal.org are named `api-…`.
- The list is saved to `.parity/nightly/corpus.txt`,
  which git ignores and only the owner can read, because it is real user
  traffic. Its header records the window, the requests per host and which
  endpoints are covered.
- Each run marks the list again with `loggedgen -annotate`, so new and
  changed entries in `known.go` apply right away.

**How requests are sent.** To compare with Java on www.cbioportal.org instead,
set `--origin-b https://www.cbioportal.org --origin-b-user ''`. The user agent
contains `Mozilla`, because www sends browsers to Java and every other client
to go. Every request goes to Java twice
(`-self-check`), at most 4 requests a second, with no cache. If Java's two
answers differ, the request is reported as *Java nondeterministic*, never as
unexplained. Requests that fail to connect or get 502, 503 or 504 are sent
once more after 2 minutes, so a server restart is not reported as a bug.
HTML pages are compared without the bot-detection script Cloudflare adds to
some of them, which differs on every request.
The same goes for a request where go answers and Java returns 500: Java
sometimes fails once under load and answers fine a minute later. A 500
from go is never sent again, so a go failure always shows.

**When production fails and go works.** If Java still answers with a 5xx
after the second try while go answers, the request is counted as
*Production failed, go worked*. It does not count against a clean night: the request was
valid, and answering it is what go should do. The report lists these
requests on their own, because there is no Java answer to check go's
answer against.

**Incomplete nights.** A night with nothing unexplained is still not clean
when too little was compared: when Production failed on more than 2% of the
requests (for example, java.cbioportal.org was down), or when fewer than 100
requests were compared at all. Such a night is recorded as `incomplete` in
`nights.txt`, the report says why, and it ends the run of clean nights.

**Memory.** paritydiff holds one request at a time, keeps bodies over 1 MB
in files, and compares large arrays element by element with an external
sort, so its memory does not grow with response size. It still runs under a
hard cap, `PARITY_MEMORY_MAX` (2G): a systemd user scope, found from cron too
via `/run/user/UID`, else `prlimit --as`. With neither, the run stops rather
than run uncapped.

**The report.** Each run writes `runs/<date>/report.md` with:

- both servers' versions from `/api/info`, the window, traffic per host and
  endpoint coverage;
- counts of identical, known, Java nondeterministic, unexplained, status
  mismatch and error, overall and per host;
- the number of clean nights in a row (stored in `nights.txt` in
  `PARITY_STATE`). Seven clean nights in a row are the bar for moving
  www.cbioportal.org's browser traffic to go;
- each unexplained request with its body (first 200 bytes) and the first
  lines of the difference, marking those that are new since the last run.

The report posted to the GitHub issue is the same, except that each request
shows only its method and path. The issue is public, and the query strings
and bodies come from real users' requests, so they stay in `report.md` on
the parity host.

`runs/<date>/dump` keeps both responses of each unexplained request, up to
1 MB each. Runs are kept for 14 days. The command exits with status 1 when
anything is unexplained, 2 when the check itself fails.

**The GitHub issue.** One issue with the label `parity` tracks the goal of 7
clean nights in a row. It is one of the gates of the www rollout issue (#18).
Its description says what the goal is and shows where
it stands: the clean nights so far and a table of recent nights, each linked
to its report. Every night, clean or not, the job posts that night's report as
a comment and rewrites the description. When the goal is reached, it says so
and closes the issue. If no issue is open, the next run opens one.

When someone changes a night's result in `nights.txt` by hand (for example,
marking a night clean after checking its differences), run
`parity status` with the same `PARITY_STATE` to rewrite the description
right away. With `--dry-run` it prints the description instead.

| Option | Effect |
|---|---|
| `--dry-run` | print the GitHub actions instead of doing them, and do not count the night |
| `--day` | record the run as that night instead of today, to redo a past night; the list then comes from the day before it |

**Where it runs.** On the parity host, cron can start it every day at 15:17
UTC. The mirror is rebuilt within an hour after each import on production
(see [Deployment](../deployment.md#mirroring-production)). Before it sends
any requests, the job compares each study's import date on go and on Java.
If production imported a study that the mirror doesn't have yet, the job
checks again every 5 minutes, for up to 2 hours. If the mirror still hasn't
caught up after that, the log names the studies that differ and the job runs
anyway. A study that production imports while the job is running can still
show up as a difference.

```bash
go build -o ~/.local/bin/cbioportal-rewrite-test ./rewrite/cmd/cbioportal-rewrite-test
# crontab -e
17 15 * * * $HOME/.local/bin/cbioportal-rewrite-test java-v7-to-go parity nightly
```

`parity nightly` works in `~/.local/share/cbioportal-go-parity` (`--home`). It
checks out `origin/main` (or the ref in `state/ref`, e.g. `local/<branch>`
from the local clone) into `src/`, runs `parity run` from there, keeps the
record of nights in `state/` (`PARITY_STATE`), and logs to `logs/<date>.log` (kept 60 days). A lock stops two runs
from overlapping.

## Java oracle

An oracle is a trusted source of correct answers. Here it is the Java backend
itself, run locally on the same test studies as go. It covers cases that
production traffic rarely reaches, such as gene panels, generic and
patient-level assays, hg38, allele-specific copy number, namespaces,
timelines and structural variants.

`test/java_oracle.sh db` builds the ClickHouse database `java_e2e` with the
tools inside the `cbioportal/cbioportal:master` image: its schema and seed
data, the Java importer for the gene panels, gene sets and five test studies,
and its derived-table script. This takes about 2 minutes.
`test/java_oracle.sh start` runs the Java backend on port 18095
(`clickhouse_mode=true`, `authenticate=false`, 2 GB memory).

```bash
test/java_oracle.sh db cbioportal-test      # needs ClickHouse on :18123
test/java_oracle.sh start
go run ./rewrite/java-v7-to-go/paritydiff -a http://localhost:18090 -b http://localhost:18095 \
  -corpus test/parity/fixtures.txt -cache '' -rate 0 -q -dump .parity/oracle
API=http://localhost:18095 go test ./test/ -run Oracle   # the oracle cases hold for Java too
test/java_oracle.sh stop
```

`test/parity/fixtures.txt` holds about 1,450 requests built from the Java
backend's own answers: each study's profiles, sample lists, attributes and
the chart values its filters use. Rebuild it with
`go run ./test/parity/fixturegen > test/parity/fixtures.txt` rather than
editing it. The go API must serve databases built by `test/setup_test_db.sh`
from the same cbioportal-test checkout.

The `TestOracle*` contract tests lock in what this comparison fixed. You can
also run the whole contract suite against Java to see where a test expects
something different from Java. The session and configuration tests fail
there on purpose, because the local Java has no session service.

In one run, 1,123 of 1,447 requests were identical. Most of the rest fall
into known groups:

| Difference | Why |
|---|---|
| Row order (about 180 requests) | The order comes from ClickHouse, not the data: the output of a `GROUP BY` or a join (study-view counts, gene panel data), ties in a sort (mutations of a gene in one sample, a sample's clinical attributes), or a Java `HashMap`. |
| Study `status` | Java's importer stores 1 (available). Production and go report 0. |
| Study `groups` order | It comes from a Java `HashSet`. |
| Numeric filter on a patient-level generic assay profile | Java ignores it (bug). |
| `/clinical-events-meta/fetch`, `/survival-data/fetch` | Java answers 500: a database query calls a function that does not exist (bug). |
| Categorical enrichments of a patient-level profile | Java answers 500 (bug). |
| `/clinical-data-table/fetch` with a `sortBy` that is not an attribute | Java answers 500 (bug). |

paritydiff ignores the order of keys in JSON. The order Java writes fields in
is checked separately by the `TestOracleProjection*` contract tests. Java
writes a model's fields in the order they are declared, parent class first,
and renamed fields last.

[Java quirks](java-quirks.md) lists every Java oddity that go copies,
fixes or cannot match. One of them shows up only on a copy of production's
data. Studies share mutation records in the Java importer's
`mutation_event` table, so a mutation reports the genome build of the study
that first imported it. go copies this on the mirror. go's own importer
keeps each study's own build.
