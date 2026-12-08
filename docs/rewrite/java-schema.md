# Java-schema copy

go's importer keeps its data in its own database schema, which Java
cBioPortal cannot read. This page explains how go also writes its import in
Java's schema, so a Java cBioPortal can serve exactly the same import as go.
java.cbioportal.org uses it to keep running Java next to go once go does
its own imports.

## Contents

- [What it does](#what-it-does)
- [Running it](#running-it)
- [How it matches cbioportal-core](#how-it-matches-cbioportal-core)
- [Checking it](#checking-it)

## What it does

`cbioportal-rewrite-test java-v7-to-go java-schema write` keeps a database
in Java's schema up to date with one go import (its portal, staging and
reference databases). It is only needed while Java runs next to go, so the
code is in [rewrite/java-v7-to-go/javaschema](../../rewrite/java-v7-to-go/javaschema).
It uses only go's data and its own SQL, no files of the Java release.

Each run does this:

1. A new database gets Java's tables (the release's tables, kept in
   `schema.sql` next to the code) and the reference data of go's reference
   database: genes, aliases, reference genomes, cancer types and gene sets.
2. It compares each study's go import time with the one it wrote last
   time. Studies go has imported since, and studies go no longer has, are
   deleted from the copy. Nothing else is touched.
3. It writes the changed and new studies: the rows of every table
   cbioportal-core's importer fills, such as samples, clinical data,
   profiles, matrices, mutations, copy-number events and structural
   variants, with SQL over go's tables. New ids continue from the last ones
   used, as cbioportal-core's counters do, so a re-imported study gets new
   ids just as it would in Java.
4. It writes those studies' rows of the `*_derived` tables the Java backend
   reads for the study view. Most are copied from go's own, which have the
   same rows. The others are built from the copy's own tables.
5. Last, it records each written study's go import time. A run that stops
   partway leaves that time empty, so the next run deletes the half-written
   study and writes it again.

A run with no changed studies writes nothing. On ClickHouse Cloud, a
first run with msk_impact_2017 and brca_tcga_pan_can_atlas_2018 took about
5 minutes, most of it copying the derived matrix table.

## Running it

```bash
cbioportal-rewrite-test java-v7-to-go java-schema write \
  --url http://localhost:18123 --db cbioportal --raw-db cbioportal_raw --ref-db cbioportal_ref \
  --java-db cbioportal_java
```

Credentials come from `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD`. Each
query is limited to 6 GB of memory and 8 threads, and matrices are copied
one file at a time, because the ClickHouse server may serve other
databases too.

`--batch 20` writes at most 20 studies per pass and runs passes until every
study is written. Each pass is a complete run for its studies, taken in
go's import order, so the result is the same as one big run. Use it for a
first write of a large import: all of datahub at once does not fit in the
memory limit. The first write of hub.cbioportal.org's 556 studies takes
about 4 hours, most of it copying the matrices into
`genetic_alteration_derived` (10 billion rows, about as many as
production's).

To point a Java cBioPortal at the copy, run it in ClickHouse mode
(`clickhouse_mode=true`) with its database URLs set to the copy, as
`test/java_oracle.sh start` does.

## How it matches cbioportal-core

A new copy holds the same rows as a database cbioportal-core imports from
the same study files, down to the internal ids. Some of cbioportal-core's
rules are surprising, and the copy follows them on purpose:

| Rule | Example |
|---|---|
| Some orders come from Java hash tables. | A study's `groups` are joined in the order of a Java `HashSet`. Mutation events are numbered in the order Java iterates each file's new events. |
| Values keep their text. | Matrix values are stored as written, with a comma after each one. |
| Some values are rounded through a 32-bit float. | GISTIC q-values and MutSig p-values. |
| Missing text reads `NA`. | Most MAF and structural variant columns. |

Numbering follows cbioportal-core's import order: studies in the order go
imported them, and a study's files in the order of their meta files in the
study folder, as go records it while it imports.

Two differences are on purpose:

- cbioportal-core's gene set import keeps the seed's gene set genes and
  entities, so a new gene set also lists the genes of the seed's gene set
  that had the same id. The copy lists only each gene set's own genes.
- cbioportal-core writes allele-specific copy number with mutation event
  id 0, which no mutation has, so Java shows no copy number with a
  mutation. The copy links each row to its mutation, as the data of
  www.cbioportal.org are.

Rows that Java's API returns without sorting can come back in a different
order. Java returns them in the order they are stored, which depends on
how the rows were inserted. go's rules do not require that order to match.

## Checking it

`test/java_schema_check.sh` builds both databases from cBioPortal's test
studies and compares them:

1. `test/java_oracle.sh db` imports the studies with cbioportal-core into
   `java_e2e`.
2. `test/setup_test_db.sh` imports them with go, and the writer builds
   `java_go_e2e` from that import.
3. `cbioportal-rewrite-test java-v7-to-go java-schema diff` compares the
   two, table by table, and the columns of every table. It replaces
   internal ids with the stable keys they stand for, so it shows every row
   only one side has.

All tables have the same columns and rows, apart from the gene set
difference above, which the diff reports as known. Java's API was also run
on each database with the 1,450 requests of `test/parity/fixtures.txt`. The
answers differed only in the import date and in the order of unsorted
results, which also differs between two runs of Java on the same database.
