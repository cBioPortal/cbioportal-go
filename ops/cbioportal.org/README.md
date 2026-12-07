# cbioportal.org operations

This folder holds the code and settings the cBioPortal team uses to run its
own servers: go.cbioportal.org, hub.cbioportal.org with its datahub pull
request previews, and the cbioportal-go pull request previews. They only work with the team's own setup: they need
production's ClickHouse databases, datahub's pull requests and the team's
GitHub App.

To run cbioportal-go yourself, see [deploy/](../../deploy/) and
[Deployment](../../docs/deployment.md) instead. To import studies into your
own portal, use `cbioportal-import import-study` and `fetch-datahub`.

## Contents

- [Files](#files)
- [Settings](#settings)

## Files

The jobs are Go code (`cmd/cbioportal-ops`, `internal/`). The `.sh` files
are the paths the cluster's job manifests run; each just calls a command.
The image copies them, and the settings files, into `/app/deploy/`.

| File | Runs | What it is for |
|---|---|---|
| `hub-import.sh` | `cbioportal-ops hub import-pr` | The import job of a datahub pull request labelled `preview`. It loads the studies that pull request changes into the pull request's own preview, at datahub-pr-&lt;N&gt;.gopreview.cbioportal.org. |
| | `cbioportal-ops hub sync-master` | The job that keeps hub.cbioportal.org at datahub's `master` branch. It runs every minute and imports only when `master` has moved. |
| | `cbioportal-ops hub validate-all` | The weekly job that validates every study on datahub's `master` branch and reports the result as a "Weekly study validation" check on that commit. |
| | `cbioportal-ops hub teardown <N>`, `hub gc` | Removes the databases of one datahub pull request's preview, or of every such preview whose pull request is closed or unlabelled. With `--dry-run`, it only logs what it would remove. |
| `pr-preview-setup.sh` | `cbioportal-ops preview setup` | Builds the databases of a cbioportal-go pull request preview, at pr-&lt;N&gt;.gopreview.cbioportal.org. |
| `pr-preview-teardown.sh` | `cbioportal-ops preview teardown <N>`, `preview gc` (`--gc`) | Removes the databases of one preview, or of every preview whose pull request is closed or unlabelled. With `--dry-run`, it only logs what it would remove. |
| `mirror-prod.sh` | `cbioportal-rewrite-test java-v7-to-go mirror` | An hourly job. After each new import on production, it rebuilds go.cbioportal.org's databases as a copy (a "mirror") of production. It belongs to the move from Java, see [rewrite/](../../rewrite/). |
| `public-portal.properties`, `public-portal-frontend-config.json` | | The portal settings of www.cbioportal.org. go.cbioportal.org and the other servers that mirror production use them too, so they look and behave like www. |

## Settings

All jobs read ClickHouse's address from `CLICKHOUSE_URL`, `CLICKHOUSE_USER`
and `CLICKHOUSE_PASSWORD`, and the GitHub App from `GH_CLIENT_ID`,
`GH_INSTALLATION_ID` and `GH_APP_KEY` (default `/etc/gh-app/key.pem`).
Without the App, GitHub is read anonymously and nothing is posted.
`GITHUB_API` (default `https://api.github.com`) points them at another
GitHub API, `DATAHUB_GIT` and `DATAHUB_LFS_URL` at another datahub.

**`hub sync-master`**

| Setting | Default | Meaning |
|---|---|---|
| `HUB_DB` | `<hub db>` | the hub's portal database; `HUB_RAW_DB` and `HUB_REF_DB` default to it plus `_raw` and `_ref` |
| `DATAHUB_BRANCH` | `master` | the datahub branch the hub follows |
| `RETRY_AFTER` | 1800 | seconds to wait before trying again a commit whose import failed |
| `LOCK_WAIT`, `LOCK_STALE`, `LOCK_POLL` | 7200, 600, 30 | seconds to wait for another import, without a heartbeat before a lock is taken over, between checks |
| `WORKDIR` | `/tmp/hub-sync` | scratch space for the checkout |

Each run asks for `master`'s head commit and stops at once when it is the
last commit imported (`<raw>._hub_master_sync`). Otherwise it imports every
study that changed since then in one import at the head commit, removes
the studies deleted from `master`, and records the head only when the
import succeeded.

With `--all` it imports every study at the head commit, also when the hub
is up to date. Run it once as a Job after the importer starts keeping more
of each study, so the hub's older imports get it too.

**`hub validate-all`**

| Setting | Default | Meaning |
|---|---|---|
| `WORKDIR` | `/data` | a persistent volume: the checkout (`datahub/`), the LFS file cache (`lfs-objects/`) and the reports (`reports/<date>/`) |
| `DATAHUB_BRANCH` | `master` | the datahub branch to validate |
| `VALIDATE_CONCURRENCY` | 2 | studies validated at the same time |
| `KEEP_REPORTS` | 4 | weeks of reports kept |
| `LOG_URL` | | link to the job's logs, from the check |

Each run checks out the branch's newest commit again from scratch. The large
files of its studies (Git LFS) come from the cache on the volume, so a run
downloads only the files that are new since the last one. Files no longer in
datahub are then deleted from the cache. Each study is checked with the Go
validator against `.circleci/portalinfo`, the same inputs as datahub's own
pull request check. A study whose files cannot be downloaded is reported as
not validated. The check fails when a study has errors: its summary lists
those studies and its text their errors. The job itself fails only when it
could not run, for example when the checkout fails. The text and HTML
reports of every study stay on the volume.

**`hub import-pr`**

| Setting | Default | Meaning |
|---|---|---|
| `PR_NUMBER` | (required) | the datahub pull request |
| `HEAD_SHA` | the PR's head | the commit this job is for; a job for an older commit stops |
| `HUB_PR_DB_PREFIX` | `<datahub preview prefix>` | the preview's databases are `<prefix><N>`, `_raw` and `_ref` |
| `HUB_PR_BASE` | `https://datahub-pr-<N>.gopreview.cbioportal.org` | the preview's address, for links; `<N>` is the pull request |
| `HUB_DB` | `<hub db>` | the hub's databases, which `hub-preview: pr-studies-plus-hub` copies; `HUB_RAW_DB` and `HUB_REF_DB` default to it plus `_raw` and `_ref` |
| `HUB_BASE` | `https://hub.cbioportal.org` | the hub's address |
| `LOCK_WAIT`, `LOCK_STALE`, `LOCK_POLL` | 7200, 600, 30 | seconds to wait for another import, without a heartbeat before a lock is taken over, between checks |
| `WORKDIR` | `/tmp/hub-import` | scratch space for the checkout |
| `LOG_URL` | `HUB_PR_BASE` | link to the job's logs |
| `HUB_API` | `HUB_BASE` | the API the validator's reference data (cancer types, genes, gene panels) is read from |
| `VALIDATOR` | `off` | `off` imports without validating (datahub's own "Validate changed studies" check validates every pull request); `go` for the Go validator (`cbioportal-import validate`); the path of a `validateData.py` to use that instead |
| `IMPORTER` | `cbioportal-import` | the importer, whose `validate` command is the Go validator |
| `VALIDATE_TIMEOUT` | 3600 | seconds one study's validation may take |
| `VALIDATE_COMPARE` | `false` | `true`: with the Go validator, also run `validateData.py` on each study and log whether it agrees; it never changes the result |
| `PYTHON_VALIDATOR` | `/opt/cbioportal-core/scripts/importer/validateData.py` | the `validateData.py` compared with |
| `VALIDATE_COMPARE_TIMEOUT` | 900 | seconds the comparison run of one study may take |
| `PYTHON` | `python3` | `validateData.py`'s Python |

With `VALIDATOR` set, each study is validated in the background, starting
when it is imported. When the import is done, the job releases the import lock and completes the
"Hub preview import" check, which passes when every study was imported.
Studies are imported whatever the validator finds. The job then waits for
the validations and completes the "Hub preview validation" check, which
fails when a study has validation errors. Its summary gives each study's
error and warning counts, and its text lists the messages (see
[docs/deployment.md](../../docs/deployment.md#hubcbioportalorg)). Last, the
job waits for the comparison runs of `validateData.py` and logs one
`compare <study>:` line each.

A `hub-preview: pr-studies-plus-hub` line in the pull request description
starts the preview from a copy of the hub; the default, `hub-preview:
pr-studies`, holds only the pull request's studies. A list of
`- public/<study>` lines right below it limits the import to those
studies. A commit that
was imported already in the same mode is not imported again
(`<raw>._hub_import_log`).

**`hub teardown`, `gc`** read `HUB_PR_DB_PREFIX` and `PREVIEW_LABEL`
(default `preview`), the label a pull request needs to keep its preview.

**`preview setup`, `teardown`, `gc`**

| Setting | Default | Meaning |
|---|---|---|
| `PR_NUMBER` | (required for setup) | the cbioportal-go pull request |
| `HEAD_SHA` | the PR's head | the commit of this image; when the PR has moved on, setup leaves it to the newer image |
| `PR_BODY` | read from GitHub | the PR description |
| `DB_PREFIX` | `<preview prefix>` | the databases are `<prefix><N>`, `_raw` and `_ref` |
| `PREVIEW_URL` | `https://pr-<N>.gopreview.cbioportal.org` | the preview's address |
| `GO_REPO` | `cBioPortal/cbioportal-go` | the repository of the pull requests |
| `DATAHUB_REF` | `master` | the datahub branch for `preview-data: studies` |
| `FORCE` | | `1`: rebuild even when up to date |
| `MAX_ATTEMPTS` | 2 | failed builds of one commit and configuration before setup stops retrying |
| `PREVIEW_LABEL` | `preview` | gc keeps open pull requests with this label |
| `WORKDIR` | `/tmp/pr-preview` | scratch space; setup writes `state.env` (`REBUILT=1` after a build) here |
| `LOG_URL` | `PREVIEW_URL` | link to the job's logs |

The data comes from the "Preview Configuration" of the pull request
description: `prod`, `datahub-pr <N>` or `studies` (see
[PR previews](../../docs/deployment.md#pr-previews)). `prod` runs the mirror
with `TARGET_DB` set, so its settings (`SRC_DB`, `MGMT_DB`, `SRC_PREFIX`,
`PORTAL_DATABASE`) apply too.

**`mirror`**: run `cbioportal-rewrite-test java-v7-to-go mirror -h`.
