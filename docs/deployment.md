# Deployment

This page explains how cbioportal-go is packaged and where it runs. It covers
the container image, www.cbioportal.org and go.cbioportal.org, the hub that
follows datahub and previews its pull requests, and the per-pull-request
previews of cbioportal-go.

## Contents

- [Container image](#container-image)
  - [Releases](#releases)
- [www.cbioportal.org and go.cbioportal.org](#wwwcbioportalorg-and-gocbioportalorg)
  - [Sign-in](#sign-in)
  - [Loading studies](#loading-studies)
  - [Mirroring production](#mirroring-production)
- [hub.cbioportal.org](#hubcbioportalorg)
  - [Following datahub's master branch](#following-datahubs-master-branch)
  - [Pull request previews](#pull-request-previews)
  - [Weekly validation of every study](#weekly-validation-of-every-study)
- [PR previews](#pr-previews)

## Container image

The image `docker.io/cbioportal/cbioportal-go` is built and published by
`.github/workflows/docker.yml` on every push to `main`. It runs on both Intel
(linux/amd64) and ARM (linux/arm64) machines.

| Tag | When |
|---|---|
| `latest`, `sha-<7-char commit>` | every push to `main` |
| `pr-<N>`, `sha-<commit>` | pull requests labelled `preview` (see [PR previews](#pr-previews)) |
| `<X.Y.Z>`, `<X.Y>`, `sha-<commit>` | a release tag `vX.Y.Z` (see [Releases](#releases)) |

`/api/info` gives go's release as `goRewriteVersion`. It is `v0.1.0` for the
release `v0.1.0`, and `v0.1.0-12-g6b38ed6` for a commit 12 commits after it.
`portalVersion` is the cBioPortal release whose API go matches, such as
`v7.2.8`, as Java reports its own release there. `goRewriteJavaParityCommit` is the
latest commit of cBioPortal's Java backend whose changes go has taken in. The
daily upstream sync updates it. The image build also
records the git branch, commit message and author, which `/api/info` gives
as `gitBranch` and the `gitCommitMessage` fields.

The [Dockerfile](../Dockerfile) builds the frontend once and compiles the Go
programs for each platform, so the ARM image does not need slow emulation.

What is inside:

| Path | Contents |
|---|---|
| `/usr/local/bin/cbioportal-api` | the API server (the default command) |
| `/usr/local/bin/cbioportal-import` | the importer, and the Go study validator (`cbioportal-import validate`, see [validator.md](validator.md)) |
| `/usr/local/bin/cbioportal-ops` | the cBioPortal team's jobs: PR previews and the hub ([ops/cbioportal.org](../ops/cbioportal.org/)) |
| `/usr/local/bin/cbioportal-rewrite-test` | tools for the move from Java cBioPortal, such as the production mirror ([rewrite/](../rewrite/)) |
| `/app/frontend` | the built frontend |
| `/app/deploy` | deployment scripts, which the cluster's jobs run |
| `/opt/cbioportal-core` | cbioportal-core's study validator (`scripts/importer/validateData.py`) and Python 3, which the hub's import job can compare the Go validator with |

validateData.py is copied from a fixed cbioportal-core commit, the
`CBIOPORTAL_CORE_REF` build argument in the Dockerfile (its commit is also in
`/opt/cbioportal-core/REF`). To update it, change that commit to a newer one
on cbioportal-core's `main` and check that cbioportal-core's
`requirements.txt` asks for nothing new; the image provides requests, PyYAML
and Jinja2 from Alpine, and dsnparse.

The image is based on Alpine Linux, runs as a non-root user (uid 10001) and
listens on port 8080. The build has no `.git` folder, so two build arguments
record the version: `VERSION` is printed by `-version`, and `COMMIT` is shown
as `gitCommitId` in `/api/info`.

```bash
docker build -t cbioportal/cbioportal-go:dev --build-arg VERSION="$(git rev-parse --short HEAD) (dev)" \
  --build-arg COMMIT="$(git rev-parse HEAD)" .
docker run --rm --network host cbioportal/cbioportal-go:dev -db cbioportal
```

The API container uses the settings described in
[Configuration](configuration.md):

- `PORT=8080` and `FRONTEND_DIR=/app/frontend`, the frontend the image was
  built with. To load a separately released frontend instead, as
  www.cbioportal.org does, set `CBIOPORTAL_FRONTEND_ASSETS_URL` (see
  [Where the frontend comes from](configuration.md#where-the-frontend-comes-from)).
- `CLICKHOUSE_URL`, `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` to reach
  ClickHouse, the database.
- `CBIOPORTAL_DB`, `CBIOPORTAL_RAW_DB` and `CBIOPORTAL_REF_DB`, the three
  databases it reads.
- Saved sessions (virtual studies, shared links): `SESSION_STORE_FILE` on a
  persistent volume. With more than one copy of the server, use cBioPortal's
  session service instead (`SESSION_SERVICE_URL`, see
  [Sessions](configuration.md#sessions)).
- With login turned on (`authenticate=oauth2` or `optional_oauth2`) and more
  than one copy of the server, keep login sessions in Redis
  (`spring.session.store-type=redis`, see
  [Login sessions in Redis](configuration.md#login-sessions-in-redis)).

The health check is `GET /health`.

### Releases

A release is a git tag `vX.Y.Z` on `main`. Tagging builds an image with the
tags `X.Y.Z` and `X.Y`. A deployment that should change only when we choose
uses a release tag instead of `latest`. www.cbioportal.org's two deployments
(`cbioportal-go` and `cbioportal-go-api`) and the mirror job all run the same
release, so the databases the mirror builds are the ones both deployments
read.

To make a release:

1. Check that the tests pass on `main` and that the latest nightly parity run
   was clean.
2. Tag the commit and push the tag. Raise the last number for fixes and the
   middle number for new features.

   ```bash
   git tag -a v0.1.1 -m "v0.1.1" && git push origin v0.1.1
   ```

3. Write the release notes on GitHub:
   `gh release create v0.1.1 --generate-notes`.
4. When the image is built, set the new tag in `cbioportal-go-deployment.yaml`,
   `cbioportal-go-api-deployment.yaml` and `cbioportal-go-mirror.yaml`, in one
   pull request to the k8s repo.

## www.cbioportal.org and go.cbioportal.org

The deployment `cbioportal-go` serves www.cbioportal.org's browsers and
go.cbioportal.org. www's scripts and agents, and api.cbioportal.org, go to
`cbioportal-go-api`. Both run in the cBioPortal production Kubernetes cluster.
Their setup files (manifests) are in
[knowledgesystems-k8s-deployment](https://github.com/knowledgesystems/knowledgesystems-k8s-deployment)
under `apps/cbioportal-go/`. Their passwords and keys are in
portal-configuration under `secrets/cbioportal-go/`.

It reads ClickHouse Cloud databases in two copies, blue and green:
`dev_cbioportal_public_go_blue` and `dev_cbioportal_public_go_green`, each
with `_raw` and `_ref` companion databases. One copy serves the site while
the other is rebuilt. The ConfigMap `cbioportal-go-active` says which copy is
live.

It runs with www's settings: the portal properties in
[`ops/cbioportal.org/public-portal.properties`](../ops/cbioportal.org/public-portal.properties),
generated from www's `/config_service`, plus arguments for what is set only
on www. These are indexing by search engines, analytics, and www's frontend
config and llms.txt. go.cbioportal.org sends an `X-Robots-Tag: noindex`
header, so search engines index www only.

### Sign-in

Like www, the site is open to everyone and also offers Google and Microsoft
sign-in (`authenticate=optional_oauth2`), with www's login clients. The secrets come from the Kubernetes Secret
`cbioportal-public-green` as environment variables:
`GOOGLE_PLUS_CONSUMER_KEY`, `GOOGLE_PLUS_CONSUMER_SECRET`,
`REDIS_SESSION_HOST`, `REDIS_SESSION_PORT` and `REDIS_SESSION_PASSWORD`. The
container arguments refer to them with `${…}` placeholders. Kubernetes leaves
these alone, and the server fills them in when it starts:

```yaml
args:
  - --authenticate=optional_oauth2
  - --authorization=false
  - --security.method_authorization_enabled=false
  - --always_show_study_group=PUBLIC
  - --spring.security.oauth2.client.registration.google.clientId=${GOOGLE_PLUS_CONSUMER_KEY}
  - --spring.security.oauth2.client.registration.google.clientSecret=${GOOGLE_PLUS_CONSUMER_SECRET}
  - --spring.security.oauth2.client.provider.google.user-name-attribute=email
  - --spring.session.store-type=redis
  - --spring.data.redis.host=${REDIS_SESSION_HOST}
  - --spring.data.redis.port=${REDIS_SESSION_PORT}
  - --spring.data.redis.password=${REDIS_SESSION_PASSWORD}
```

Each login client must list the site's redirect address, such as
`https://www.cbioportal.org/login/oauth2/code/google`. The ingress (the entry point into the cluster) sends
`X-Forwarded-Proto: https`, so the server knows the site uses HTTPS.

### Loading studies

Use this when a portal should be loaded from study files instead of copied
from production.

To add studies to a portal that is being served, use `import-study`. It
loads the studies and rebuilds the portal in one step, and is safe while
the portal serves: one import runs at a time (a lock table in the raw
database), the new tables are swapped in together at the end, and a study
that fails is taken out again. `fetch-datahub` checks out datahub studies,
with their large files from datahub's own file store:

```bash
cbioportal-import fetch-datahub datahub public/acbc_mskcc_2015
cbioportal-import import-study datahub/public/acbc_mskcc_2015 --db cbioportal \
  --seed datahub/seedDB/seed-cbioportal_hg19_hg38_v2.14.5.sql.gz \
  --gene-panels datahub/reference_data/gene_panels
```

By default the studies load as cbioportal-core loads them. With
`--production-rules` they load as www.cbioportal.org's import loads them,
which takes two extra steps:

| Step | Example |
|---|---|
| Every file whose name starts with `data_mutations` loads into the study's mutation profile, not only the file its meta file names. Uncalled mutations (`data_mutations_uncalled*`) and `*_normals.txt` files are left out. | datahub's `difg_glass` splits its mutations over `data_mutations.txt`, `data_mutations_1.txt` and `data_mutations_2.txt`. |
| A study whose sample file has `ONCOTREE_CODE` but no `CANCER_TYPE` or `CANCER_TYPE_DETAILED` gets the missing attribute from OncoTree. `CANCER_TYPE` is the code's main type and `CANCER_TYPE_DETAILED` its name. | `CHOL` gives Hepatobiliary Cancer and Cholangiocarcinoma. |

The extra mutation files load only for studies loaded with the setting.
The raw database remembers the setting, so once one study is loaded with
it, the portal's next build adds the cancer types for all of its studies. hub.cbioportal.org and
the datahub PR previews use it. The OncoTree names come from a copy of
OncoTree's latest stable release kept in the code; `make oncotree`
refreshes it.

[`deploy/publish-local-studies.sh`](../deploy/publish-local-studies.sh)
copies studies already loaded into a local ClickHouse to another ClickHouse,
then builds the portal database there:

```bash
export CLICKHOUSE_URL=https://<host>:8443 CLICKHOUSE_USER=go_import
read -rs CLICKHOUSE_PASSWORD && export CLICKHOUSE_PASSWORD
deploy/publish-local-studies.sh my_portal \
  seed-cbioportal_hg19_hg38_v2.14.5.sql.gz msk_impact_2017 acbc_mskcc_2015
```

For a database name `<prefix>`, the script:

1. copies the studies' loaded rows, plus the shared gene panels, into
   `<prefix>_raw`;
2. loads the reference data (genes, cancer types) from the seed file into
   `<prefix>_ref`;
3. runs `transform` to build `<prefix>`, the database the API reads.

You can run it again safely: a study's old rows are replaced. The three
databases must already exist. The ClickHouse user needs SELECT, INSERT,
ALTER, CREATE TABLE, CREATE VIEW, DROP TABLE, DROP VIEW and TRUNCATE on them.

### Mirroring production

go.cbioportal.org shows exactly the same data as www.cbioportal.org. It does
this by copying production's database every hour, rather than loading study
files itself. This is needed only while go replaces the Java cBioPortal, so
the code is in [rewrite/](../rewrite/). The hourly job runs
[`ops/cbioportal.org/mirror-prod.sh`](../ops/cbioportal.org/mirror-prod.sh),
which calls `cbioportal-rewrite-test java-v7-to-go mirror`. It works like
the LibreChat copy job:

1. It finds out which production copy (blue or green) www.cbioportal.org
   serves. It reads this from `public_db.active_color` in the
   `cbioportal-db-status` ConfigMap, which the public color swap sets when
   it switches www to a new import. It reads when that copy was last
   imported from `publicdb_update_management_database.update_status`.
   It stops without changes while an import into the live copy is running,
   or when the live go copy was already built from that import. The import
   it was built from is recorded in `<prefix>_<color>_ref._go_mirror_source`.

   An import can finish without www being switched to it. Then
   `update_status` names the new copy, but the ConfigMap still names the old
   one. go keeps copying the copy www serves, so it never shows data that
   www does not show.
2. Only one run builds at a time. The hourly run and a run started by
   production's color swap can overlap. Each run adds itself to
   `<prefix>_<color>_ref._go_mirror_lock` in the copy it would build, and the
   earliest run of the last 2 hours goes ahead. A later run leaves go as it
   is. When a run's pod dies, Kubernetes starts a new pod for the same Job.
   That pod takes the lock over, because its row names the same Job
   (`JOB_NAME`). A run that finds that copy already built from the same
   import switches to it without building again.
3. It checks production's database before it copies anything (see
   [Safety checks](#safety-checks)).
4. It empties go's inactive copy. It drops tables without waiting for
   ClickHouse to delete their data, so this takes seconds. Then it clones every table of
   `cbioportal_public_<color>` into `<prefix>_<color>_ref`, except the login
   and password tables. ClickHouse's `CREATE TABLE … CLONE AS` makes this
   copy without duplicating the data on disk, in about 20 s.
5. It builds the portal database from the clone, as this command does:

   ```bash
   cbioportal-import transform --from-prod \
     --ref-db <prefix>_<color>_ref --raw-db <prefix>_<color>_raw --db <prefix>_<color>
   ```

6. It compares the new copy with the one go serves now, and refuses the new
   copy when it is much smaller (see [Safety checks](#safety-checks)).
7. It passes the three database names (`CBIOPORTAL_DB`, `CBIOPORTAL_RAW_DB`,
   `CBIOPORTAL_REF_DB`) to the step that switches `cbioportal-go-active` to
   the new copy. The API reads the three databases as they are (`-db`,
   `-raw-db`, `-ref-db`).
8. It also passes `SOURCE_SNAPSHOT`, which says which production import the
   served copy holds. That step writes it into `cbioportal-go-active` too.
   See [Which import go serves](#which-import-go-serves).

A build takes about 5 minutes. The CronJob `cbioportal-go-mirror` runs every
hour, and also right after each production switch. The public color swap sets
`public_db.active_color` in the `cbioportal-db-status` ConfigMap when it marks
an import complete. [Reloader](https://github.com/stakater/Reloader) watches
that ConfigMap and starts a Job from the CronJob's template when it changes. So
go follows each import within minutes. The hourly run retries a rebuild that
failed with an error, but not one the safety checks refused.

#### Which import go serves

`SOURCE_SNAPSHOT` in the `cbioportal-go-active` ConfigMap names the
production import go serves. Production's import pipeline reads it before an
import, to check that go follows the color that www serves. Its first word is
always the production color (`blue` or `green`). The rest says which import
of that color it is:

| Value | Meaning |
| --- | --- |
| `green 2026-11-24 08:32:30` | go serves green's import that finished at that time (UTC). |
| `green (live; blue import of 2026-11-24 08:32:30 not swapped in)` | go serves green. An import into blue finished, but www was not switched to it. |
| a database name | someone ran the mirror by hand with a fixed `SRC_DB`. |
| empty | the served copy has no record of its import. |

When a run keeps the copy go serves, the value names the import that copy
was built from. This happens when nothing is new, while an import is
running, when another run is building, and when a new copy is refused. So
after a refused copy, go's value still names the older import, and a check
against the live color shows that go is behind.

The mirror writes the value in single quotes, so the next step can read the
file with `sh`. Quotes, backslashes and control characters become `_`.

#### Safety checks

A broken or empty import on production must never reach go's users. So the
mirror checks the data twice before it switches go to a new copy. When a check
fails, go keeps serving the copy it serves now, and the Job fails with a
message that says what is wrong.

**Before copying.** Production's database must exist, and the tables the
build reads must hold rows. These are `cancer_study`, `patient`, `sample`,
`genetic_profile`, `gene`, `clinical_sample`, `clinical_patient`,
`mutation_derived`, `sample_derived`, `clinical_data_derived`,
`genomic_event_derived` and `genetic_alteration_derived`. If one is missing
or empty, the run stops before it changes anything. The next hourly run
checks again, which costs only a few small queries.

**After building.** The new copy is compared with the copy go serves now.
It is refused when:

- more of the served studies are missing from it than `MIRROR_MAX_STUDY_DROP`
  percent allows (default 5). A study that was replaced by another one counts
  as missing.
- one of these tables lost more rows than `MIRROR_MAX_ROW_DROP` percent
  allows (default 10): production's `patient`, `sample`, `sample_derived`,
  `clinical_data_derived`, `mutation_derived`, `genomic_event_derived` and
  `genetic_alteration_derived`, and the portal's own `sample` and `mutation`
  tables.

Growth is always fine. The comparison is skipped when go serves no copy yet
(the first run) and when the job builds into a fixed `TARGET_DB`.

For example, if go serves 500 studies and a new import has 470, 30 studies
(6%) are missing. The mirror refuses the copy and lists the missing studies.

**After a refusal.** The mirror notes the refused import in
`<prefix>_<color>_ref._go_mirror_refused`. The next hourly runs see that note
and fail again at once, without building the same import again. This keeps
the Job failing, so someone notices, without a 5-minute build every hour. As
soon as production finishes a new import, the mirror builds and checks that
one as usual.

**Removing data on purpose.** When studies or data were removed on purpose,
run the mirror once with `MIRROR_ALLOW_SHRINK=1`. It then builds the import
again, logs what shrank, and serves it anyway.

#### What `transform --from-prod` builds

`transform --from-prod` starts from production's tables instead of study
files. Those are the Java importer's tables plus the `*_derived` tables
production builds for the study view. From them it builds every table and
view the API reads, with the same shape and meaning as a normal import.
Like the mirror, it exists only for the move from Java. It
takes about a minute on ClickHouse Cloud and copies little data.

**Views (no copy).** The largest tables are read in place through views,
including `genetic_alteration_derived` (10 billion rows) and
`generic_assay_data_derived` (3.8 billion). The views also cover:

- samples, clinical data (empty cells left out, as a normal import does),
  genomic events, gene panels per sample and per gene, and the timeline;
- the copy-number levels −1, 0 and 1, and the gene id map (`gene_key_map`);
- in the raw database, the per-gene tables that the molecular-data,
  co-expression and enrichment endpoints read (`cna_matrix`,
  `mrna_expression_matrix`, `methylation_matrix`, `protein_level_matrix`,
  `generic_assay_matrix`), plus `genetic_profile` and the generic assay
  tables.

These views let the API's study, profile and gene filters use the sort order
of the production tables, so lookups stay fast.

**Copied tables.** Smaller data, tens of millions of rows at most, is copied
and sorted to suit the API's filters: studies, profiles, case lists,
patients, samples, clinical data, which samples are in which profile,
mutations, amplifications and deep deletions with their driver annotations,
structural variants, segments, gene panels, GISTIC, MutSig, resources, the
timeline and its attributes, and each profile's samples in the order the data
uses.

The clone also serves as the reference database: genes, gene aliases, cancer
types and reference genomes. A few responses use columns only production has,
when they exist: a study's `public` flag and import date, and a generic-assay
profile's pivot threshold, sort order and patient level.

#### Known differences from www

On the mirror, any difference from www.cbioportal.org comes from the API
code, not from the data. [Java quirks](rewrite/java-quirks.md) lists them:
the Java bugs that go fixes, and the answers go cannot match, such as rows
that tie at the edge of a page. `paritydiff` measures the differences (see
[Parity with Java](rewrite/parity.md#api-parity-with-wwwcbioportalorg)).

Java returns many lists in import order: studies, patients, clinical data,
segments, clinical events, and sample lists and their members. The mirror
keeps that order by using production's internal ids (`internal_id`,
`seg_id`, `list_internal_id`, `clinical_event_id`).

Expression and generic assay enrichments read production's
`genetic_alteration` (one row per gene or entity, keyed by profile) rather
than the derived tables, which are sorted by gene before profile and, for
generic assays, hold every study of a profile type together. A TCGA
PanCancer study's comparison reads 0.1–0.5 GiB this way, instead of 4–68 GiB.

Co-expression reads that table too. It lines up the chosen gene's values
with the profile's samples once, then scores every other gene from its own
row. Before, it joined every value of every expression profile of the study
to its sample and regrouped them by gene. For one gene in a large AML study
(2,613 samples, 40,000 genes) this takes 5 seconds instead of 19, 25
CPU-seconds instead of 118, and 0.2 GB of memory instead of 5 GB. The
answers are the same. The query reads the profile's rows in 8 ranges at
once: a profile has only one row per gene, so otherwise ClickHouse would use
only one or two cores for it.

## hub.cbioportal.org

hub.cbioportal.org shows every study on datahub's `master` branch, kept up
to date within a few minutes of each merge. Each cBioPortal/datahub pull
request labelled `preview` also gets a preview of its own, at
`https://datahub-pr-<N>.gopreview.cbioportal.org`. Both use the same
ClickHouse Cloud service as go.cbioportal.org. Their manifests are in
knowledgesystems-k8s-deployment under `apps/cbioportal-hub/`.

### Following datahub's master branch

The hub's databases are `dev_cbioportal_hub_go`, `_raw` and `_ref`. A
CronJob runs `cbioportal-ops hub sync-master` every minute. Only one runs
at a time: a new one is not started while the last is still running. Each
run:

1. Asks GitHub which commit `master` points at (`git ls-remote`). This
   takes about a second.
2. Compares it with the last commit the hub imported, which is recorded in
   `_hub_master_sync` in the raw database. When they are the same, the run
   stops there. So most runs do nothing and end within seconds.
3. Otherwise, it lists the files that changed between the last imported
   commit and the new one. Several merges since the last run are handled
   together: the run imports the studies as they are at the newest commit,
   and never the commits in between one by one.
4. It takes the hub's import lock and imports every changed study in one
   import, as `cbioportal-import import-study` does (see
   [Loading studies](#loading-studies)). It removes the studies that were
   deleted from `master`, and loads the shared gene panels again when they
   changed.
5. It records the new commit as imported only when the import succeeded.

A study that fails to load is left out of the hub, and the commit still
counts as imported. The study is tried again when a later commit changes
it. When the whole import fails, for example because the build of the
portal tables failed, the commit is not recorded. The next runs wait 30
minutes (`RETRY_AFTER`) before they try that commit again, so a broken
commit does not start a new import every minute. A newer commit is tried
at once.

The very first run finds no imported commit, so it imports every study on
`master`. That is a full build of all of datahub and takes a few hours,
mostly to download the files. It also removes any study the hub held that
is not on `master`. A new seed dump in datahub (`seedDB/`) is not loaded
automatically: the reference data is loaded only into an empty reference
database.

### Pull request previews

For each new commit of a datahub pull request labelled `preview`, Argo CD
(the tool that deploys to the cluster) starts a job that runs
[`ops/cbioportal.org/hub-import.sh`](../ops/cbioportal.org/hub-import.sh),
which calls `cbioportal-ops hub import-pr`. The preview has its own
databases, `dev_cbioportal_go_prdatahub<N>`, `_raw` and `_ref`, and its own
API pod, so previews never change the hub or each other.

A `hub-preview:` line in the pull request description chooses what the
preview holds. A list of studies right below it, one `- ` line each,
limits the import to those of the pull request's studies:

| Line | The preview holds |
|---|---|
| none, or `hub-preview: pr-studies` | The reference data and the studies the pull request changes. This is the default and the fastest. |
| `hub-preview: pr-studies-plus-hub` | A copy of every study on hub.cbioportal.org, with the pull request's studies imported on top. Use it to see a study next to all the others, for example in a query across studies. |

For example, this imports only `brca_tcga` of the pull request's studies,
on top of a copy of the hub:

```
hub-preview: pr-studies-plus-hub
- public/brca_tcga
```

A listed study that the pull request does not change is not imported,
and the preview's summary on the pull request says so. A preview only
ever shows the pull request's own version of a study. Text inside HTML
comments (`<!-- -->`) is ignored, so the commented example in datahub's
pull request template does nothing until it is copied out of the comment.

With `pr-studies-plus-hub`, the first import copies the hub's staged
studies, reference data and built portal tables into the preview's
databases. The copy takes about 20 seconds, because ClickHouse attaches
the data instead of rewriting it. The import then rebuilds only the pull
request's studies on top of the copy, as an import into the hub itself
would. So the preview is ready about as fast as a `pr-studies` one. If the
hub was built by another version of the importer, the preview builds
every study instead, which takes about half an hour for all of datahub.
Later commits of the pull request import only their studies on top. The
copy is of the hub as it was when the preview was first built. Changing
the mode rebuilds the preview from empty with the next commit.

The job:

1. Checks out the studies the pull request changes.
2. Imports them into the preview, as `cbioportal-import import-study` does.
3. When the import is done, it completes the "Hub preview import" check
   and the Deployment on the pull request. The Deployment links to the
   preview, which can be looked at from then on.

The job does not validate the studies: datahub's own "Validate changed
studies (Go validator)" check does that on every pull request.

**Validation in the job (off).** With `VALIDATOR=go` the job also checks
each study with the Go validator, `cbioportal-import validate`
([validator.md](validator.md)), in the background as it is imported, waits
for it (up to an hour per study) and completes a "Hub preview validation"
check. With `VALIDATE_COMPARE=true` it also runs `validateData.py` on each
study, for up to 15 minutes, and logs whether it agrees. The validator compares each study with the hub's reference
data: cancer types, genes, gene sets and gene panels. The job reads these
once from hub.cbioportal.org's API and saves them as files for the
validator (its `-p` option). If the pull request adds or changes gene
panel files, those panels replace the hub's, because the preview loads
them only during the import. Their genes are matched by Hugo symbol or
Entrez id only. Gene aliases are not checked, as when the validator asks a
portal's API directly.

A study is imported whatever the validator finds, so the preview can always
be looked at. The import check passes when every study was imported. The
validation check shows, for each study, whether validation passed or how
many errors and warnings it found, and lists the messages under the
summary, up to GitHub's size limit. The job's log has the full output. The
validation check fails when a study has validation errors. It is neutral
when a study could not be validated, for example when the job was stopped.
A stopped job still completes both checks. A commit whose studies all
imported is not imported again, even if validation failed. If the validator
is missing or the hub's API cannot be read, the studies are imported
without validation, there is no validation check, and the import check's
summary says so.

If a study fails to load, it is removed from the preview. If the build of
the portal tables fails, the pull request's studies are removed and the
preview is rebuilt without them. Meanwhile the preview keeps serving its
previous build.

Closing the pull request or removing the label deletes the preview's API
pod, and a cleanup step (`cbioportal-ops hub teardown <N>`) drops its
databases. A daily job (`cbioportal-ops hub gc`) also removes the previews
of closed or unlabelled pull requests that the cleanup missed.

The settings are listed in [ops/cbioportal.org](../ops/cbioportal.org/).
The jobs can also run locally against any ClickHouse, datahub copy
(`DATAHUB_GIT`) and GitHub API (`GITHUB_API`).

### Weekly validation of every study

Once a week, a job checks every study on datahub's `master` branch with the
Go validator (`cbioportal-ops hub validate-all`). It uses the same inputs as
datahub's pull request check: the study's files and `.circleci/portalinfo`.
So a study that broke because the reference data or the validator changed
shows up even when nobody changed the study.

The result is a "Weekly study validation" check on `master`'s newest commit
in cBioPortal/datahub. It fails when a study has errors, and lists those
studies with their errors. The full text and HTML reports of every study are
kept on the job's volume for four weeks.

datahub's large files are about 130 GB. The job keeps them on a persistent
volume, so each week it downloads only the files that changed. It runs in the
same AWS region as datahub's file store, so the download costs little.

## PR previews

A cbioportal-go pull request labelled `preview` gets its own copy of the
portal at `https://pr-<N>.gopreview.cbioportal.org`. It runs the pull
request's image on its own databases (`dev_cbioportal_go_pr<N>`, `_raw` and
`_ref`), built with the pull request's own `ingest` and `transform`. That way
changes to the database layout are tested too.

The "Preview Configuration" section of the pull request description chooses
the data ([template](../.github/pull_request_template.md)):

| `preview-data:` | Data |
|---|---|
| `prod` (default) | a copy of production, made as for the mirror (`cbioportal-rewrite-test java-v7-to-go mirror` with `TARGET_DB`) |
| `datahub-pr <N>` | reference data plus the studies that cBioPortal/datahub#N changes, at its latest commit (limit them with `preview-studies:`) |
| `studies` | reference data plus the datahub master studies listed under `preview-studies:` |

[`ops/cbioportal.org/pr-preview-setup.sh`](../ops/cbioportal.org/pr-preview-setup.sh)
(`cbioportal-ops preview setup`) runs every few minutes in the cluster. It
rebuilds a preview from empty
databases only when the pull request's latest commit or its configuration has
changed. It records what it built in `<raw>._preview_setup`, and reports a
"Preview" Check Run and a Deployment on the pull request.

Closing the pull request or removing the label deletes the preview, and
`pr-preview-teardown.sh` (`cbioportal-ops preview teardown`) drops its
databases. A cleanup job (`cbioportal-ops preview gc`) also removes the
previews of closed or unlabelled pull requests. The manifests are in
knowledgesystems-k8s-deployment under `apps/cbioportal-go-preview/`.

To run the jobs locally:

```bash
make build && export PATH=$PWD/bin:$PATH
PR_NUMBER=9999 HEAD_SHA=abc1234 PR_BODY="$(cat body.md)" WORKDIR=/tmp/pr \
  cbioportal-ops preview setup     # prod mode: also SRC_DB=<a Java-schema db>
cbioportal-ops preview teardown 9999
```
