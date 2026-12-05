#!/usr/bin/env bash
# Checks go's Java-schema copy against cbioportal-core (docs/rewrite/java-schema.md):
# imports cBioPortal's test studies with both, writes the copy, and compares
# the two databases table by table.
#
#   test/java_schema_check.sh <cbioportal-test checkout> <seed.sql.gz>
#
# The seed is the MySQL seed that test/setup_test_db.sh takes. Env: IMAGE
# (cbioportal/cbioportal:v7.2.8 style tag of the Java release go matches,
# default cbioportal/cbioportal:7.2.8), CLICKHOUSE_URL (http://localhost:18123),
# CLICKHOUSE_CONTAINER (see test/java_oracle.sh).
set -euo pipefail
FIXTURES="${1:?usage: test/java_schema_check.sh <cbioportal-test checkout> <seed.sql.gz>}"
SEED="${2:?usage: test/java_schema_check.sh <cbioportal-test checkout> <seed.sql.gz>}"
export IMAGE=${IMAGE:-cbioportal/cbioportal:7.2.8}
CH=${CLICKHOUSE_URL:-http://localhost:18123}
cd "$(dirname "$0")/.."
test/java_oracle.sh db "$FIXTURES"
# metaImport marks each study available after it builds the derived
# tables; setup_test_db.sh keeps study_hg38 unavailable on purpose.
curl -sf "$CH" --data-binary "ALTER TABLE java_e2e.cancer_study UPDATE status = 1 WHERE cancer_study_identifier != 'study_hg38' SETTINGS mutations_sync = 1"
CLICKHOUSE_URL="$CH" test/setup_test_db.sh "$FIXTURES" "$SEED"
go build -o bin/cbioportal-rewrite-test ./rewrite/cmd/cbioportal-rewrite-test
curl -sf "$CH" --data-binary "DROP DATABASE IF EXISTS java_go_e2e SYNC"
bin/cbioportal-rewrite-test java-v7-to-go java-schema write --url "$CH" --db cbioportal_e2e --raw-db cbioportal_e2e_raw \
  --ref-db cbioportal_ref --java-db java_go_e2e
bin/cbioportal-rewrite-test java-v7-to-go java-schema diff java_e2e java_go_e2e --url "$CH"
