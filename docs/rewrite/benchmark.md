# Benchmark: cbioportal-go vs the Java backend

This page compares cbioportal-go with cBioPortal's Java backend and Java
importer. It answers five questions: is go as fast, does it give the same
answers, what does it cost to run, how fast does it load a study, and how
quickly can a developer build and start it. How the
rewrite and the comparison were done is in [Rewrite method](method.md).

Both backends read their data from ClickHouse, a database built for fast
counting and filtering over very large tables. A few terms used below:

- **p50, p95, p99**: the response time that 50%, 95% or 99% of requests beat.
  p50 is the typical request (the median). p99 shows the slow tail.
- **Pod**: one running copy of a server in Kubernetes, the system that runs
  cBioPortal's servers.
- **Mirror**: Traefik, the router in front of www.cbioportal.org, sends a copy
  of some real requests to go. Java answers the user. go's answers are thrown
  away, but its speed and load are measured.
- **Parity**: whether go's response is identical to Java's for the same
  request.

## Summary

These numbers come from real API traffic on 2026-10-06, 05:00–15:20 UTC.
10% of www's non-browser API requests were mirrored to go (see
[Mirrored production traffic](#mirrored-production-traffic)).

- **Speed:** go is as fast as Java for a typical request (31 vs 34 ms) and
  much faster on slow ones (p95 296 vs 746 ms, p99 1.4 vs 6.0 s). Its p99 is
  lower on every busy route.
- **Database load:** over three days, go used 1.47 times Java's ClickHouse
  CPU per request on www's traffic and 0.92 times on api's. Java answers many
  repeat requests from its Redis cache, and go has no response cache yet.
  Most of go's extra cost in that window came from one slow query. That
  query now reads 127 MiB instead of 9.8 GiB
  ([details](#clickhouse-load-per-request)).
- **Errors:** go returns "bad request" (HTTP 400) as often as Java on each
  route. go had no server errors (5xx); Java had 60. Two cases still differ:
  paths ending in `;` (Java 400, go 404) and some
  `POST /api/studies/{id}/clinical-data/fetch` bodies.
- **Stability:** go never restarted or ran out of memory. Its pods peaked at
  131 MiB of the 2 GiB they are allowed. Java's pods restarted 7 times
  because they stopped answering health checks.
- **Resources:** a go pod uses 48 MiB of memory on average, a Java pod
  1,838 MiB ([why](#why-go-uses-less-memory)). go uses a third of Java's
  CPU per request (0.11 vs 0.34 s).
- **Cost:** the 20 Java backend pods cost about $1,280 a month in servers, or
  about $1,500 with their Redis caches. go would need about $100, saving about
  $1,390 a month. Moving api to go has saved $155 a month so far
  ([details](#cost-estimate)).
- **Import:** in a test on 2026-10-08, go loaded a study and built its tables
  2.3 to 3.7 times faster than Java's importer. The 50,000-sample MSK-IMPACT
  study took about 90 s instead of about 320 s, with 0.2 GB of memory instead
  of 3.9 GB ([Import](#import)). In a portal with all 496
  datahub studies, importing one study again takes 48 to 88 s, as long as
  in a portal of 10 ([details](#a-portal-with-all-of-datahub)).
- **Build and start-up:** after a one-file change, go's API rebuilds in
  1.5 s and Java's in 47 s. go answers its first request 0.14 s after it
  starts, Java after 16 to 19 s. go's image is 80 MB to download, Java's
  492 MB ([details](#build-and-start-up-time)).
- **Same answers:** 613 of 618 logged production requests gave identical
  responses, and the other 5 differ for known reasons. The nightly check's
  first run found 65 unexplained differences out of 5,009 requests. These are
  tracked in cBioPortal/cbioportal-go#1.

## Contents

- [Mirrored production traffic](#mirrored-production-traffic)
- [Latency by route](#latency-by-route)
- [Errors by status](#errors-by-status)
- [Pods: CPU, memory, restarts](#pods-cpu-memory-restarts)
- [Why go uses less memory](#why-go-uses-less-memory)
- [ClickHouse load per request](#clickhouse-load-per-request)
- [Headline requests](#headline-requests)
- [Parity](#parity)
- [Frontend e2e run](#frontend-e2e-run)
- [Cost estimate](#cost-estimate)
- [Import](#import)
  - [A portal with all of datahub](#a-portal-with-all-of-datahub)
  - [On your own computer](#on-your-own-computer)
- [Build and start-up time](#build-and-start-up-time)
- [Code size](#code-size)

## Mirrored production traffic

| | Java | go |
|---|---|---|
| Deployment | `cbioportal-backend-public-api-green`, 2 pods, `v7.1.2-web-shenandoah` | `cbioportal-go-api`, 2 pods, `cbioportal-go:latest` |
| Memory request / limit | 4 / 7 GiB | 512 MiB / 2 GiB |
| Response cache | Redis, kept 60 min | none (only study metadata is cached in memory) |
| Database | production database | the same data on the same ClickHouse service (`dev_cbioportal_public_go_green`, from 14:10 `dev_cbioportal_public_go_blue`, rebuilt with current code) |
| Requests | www's non-browser requests, plus 2% of api.cbioportal.org | 10% of www's non-browser requests; responses thrown away |

Browser traffic is not mirrored. Java handled about 3 requests a second, so
this compares the cost of each request, not how the servers behave under heavy
load.

| Window (UTC) | Java requests | go requests |
|---|---|---|
| **2026-10-06 05:00–15:20** | 114,938 | 11,924 (10.6%) |

The window ends at the weekly switch between the blue and green Java pods,
which moved traffic to new pods. Switching go's database at 14:10 made no
visible difference, so the window is not split.

## Latency by route

Java's times come from Traefik's access log and only count requests that
reached Java. go's times come from its own log. The percentiles were computed
in Datadog, a monitoring service, over all response codes. Times are in ms.

| Route | n Java / go | p50 Java / go | p95 Java / go | p99 Java / go |
|---|---|---|---|---|
| GET …/molecular-profiles/{id}/mutations | 13,500 / 1,377 | 28 / 36 | 121 / 141 | 675 / 296 |
| GET …/molecular-profiles/{id}/molecular-data | 9,071 / 894 | 61 / 70 | 275 / 191 | 987 / 408 |
| GET /api/studies/{id}/clinical-data | 8,409 / 777 | 116 / 39 | 858 / 314 | 6,095 / 573 |
| GET /api/studies/{id}/molecular-profiles | 6,802 / 732 | 7.5 / 16 | 86 / 38 | 1,729 / 76 |
| GET /api/genes/{id} | 6,160 / 679 | 8.0 / 7.6 | 60 / 32 | 139 / 66 |
| POST …/molecular-profiles/{id}/mutations/fetch | 4,870 / 523 | 90 / 54 | 2,850 / 529 | 13,839 / 1,653 |
| GET /api/studies/{id}/samples | 4,802 / 492 | 35 / 25 | 154 / 89 | 1,415 / 296 |
| GET /api/molecular-profiles | 3,890 / 418 | 39 / 43 | 79 / 67 | 5,091 / 107 |
| POST …/molecular-profiles/{id}/molecular-data/fetch | 3,823 / 426 | 192 / 183 | 26,245 / 12,712 | 39,945 / 22,704 |
| GET /api/studies/{id}/patients/{id}/clinical-data | 3,532 / 350 | 72 / 19 | 253 / 81 | 808 / 99 |
| GET /api/studies | 3,013 / 367 | 24 / 27 | 234 / 327 | 3,925 / 789 |
| POST …/discrete-copy-number/fetch | 2,290 / 237 | 88 / 87 | 2,154 / 659 | 7,011 / 2,187 |
| **All /api/** | 105,695 / 11,209 | **34 / 31** | **746 / 296** | **5,974 / 1,437** |

Java has the faster median on small requests that repeat often, because its
Redis cache answers them. Examples are the mutations and molecular-data GETs
and the profile lists. go has the faster median on clinical data, samples and
the fetch routes. go has the faster p99 on every busy route.

## Errors by status

| Window | 2xx Java / go | 400 Java / go | 404 Java / go | 5xx Java / go |
|---|---|---|---|---|
| 2026-10-06 | 90.7 / 91.1% | 3.5 / 2.9% | 4.8 / 5.4% | 60 (502, 500) / 0 |

On each route the share of 400 errors is about the same. For example, the
molecular-data GET is 1.3% on Java and 1.6% on go, and the mutations GET is
19.3% and 20.0%. The overall numbers differ for two reasons:

- Paths ending in `;`, such as `/api/genes/lookup/ACSL1;` (722 requests).
  Java's firewall rejects them with 400. go answers 404.
- `POST /api/studies/{id}/clinical-data/fetch`. Java rejected 55 of 202. go
  answered all 22 that were mirrored to it.

## Pods: CPU, memory, restarts

The numbers come from Datadog's Kubernetes metrics. go's request count leaves
out health checks.

| Window | CPU-s per request Java / go | Memory per pod, avg Java / go | Max pod Java / go | Restarts Java / go |
|---|---|---|---|---|
| 2026-10-06 | 0.34 / 0.11 | 1,838 / 48 MiB | 6,810 / 131 MiB | 7 / 0 |

Java's restarts happened because its pods stopped answering Kubernetes'
health checks, not because they ran out of memory. go's CPU includes four
deployments of new versions during the window.

### 30 days in production

The figures below cover 2026-10-07 to 2026-11-05. They compare the Java pods
that answer api.cbioportal.org with go's API pods. In this period go answered
a copy of a quarter of the same requests. Each figure adds up CPU and memory
over the pods every 5 minutes, and counts each pod once.

Most of these requests don't go to api.cbioportal.org itself (about 10,000
to 15,000 a day). They are requests to www.cbioportal.org/api from scripts
and agents, which the same Java pods answer. In early November these grew
from about 300,000 to about 1 million a day.

![CPU, memory and requests per day of the Java and go API pods over 30 days](images/production-pods-30-days.png)

Java's CPU was high and uneven in early October, when its pods often ran out
of memory and restarted. It settled from about October 31, after the cap on
the clinical-events page size and other fixes in Java. go stayed low the
whole time.

![Each week's spread of 5-minute CPU and memory for Java and go](images/production-pods-by-week.png)

The boxes show the middle half of the 5-minute samples for each week, and
the line inside each box is the median. Java's median CPU fell from about 0.8
to about 0.45 cores over the five weeks. Its median memory stayed at about
3.5 to 3.8 GB. go's boxes stay close to zero.

![CPU by hour of day, and CPU time per request each day](images/production-cpu-per-request.png)

On the left is CPU by hour of the day for October 31 to November 5. On the
right is CPU time per request for each day. go's requests are counted as a
quarter of Java's, because that is the share it receives. From October 31 to
November 5, Java used about 75 ms of CPU per request and go about 20 ms.
Java answers repeated requests from its Redis cache, which go doesn't have
yet, so this comparison favors Java slightly.

#### ClickHouse

The pods above are only half of the cost: both backends send their queries
to the same ClickHouse service (2 replicas of 8 cores). The table shows its
average CPU per day, from ClickHouse's own query log, split by who sent the
queries:

- "Java portals" are the queries of Java's websites and API.
- "Java importer" is what the Java importer writes: its inserts and table
  changes.
- "cBioLab" is the cBioLab chat assistant, which runs its own queries on
  the same data.
- "Other users" are everything else on the same service, such as GENIE,
  monitoring and other teams' tools.
- "Whole service" also counts ClickHouse's background work, such as
  merging newly written data.

Before November 19, the saved days have only three groups. The Java
importer is part of "Java portals" there, and cBioLab is part of "Other
users", so those columns show a dash.

| Day (UTC) | Java portals | Java importer | go | cBioLab | Other users | Whole service | Whole service, busiest 5% of 5-minute periods |
|---|---|---|---|---|---|---|---|
| 2026-11-06 (from 10:30) | 2.91 | – | 0.83 | – | 0.59 | 6.00 | 9.0 |
| 2026-11-07 | 2.00 | – | 0.46 | – | 0.70 | 4.56 | 8.3 |
| 2026-11-08 | 2.01 | – | 0.52 | – | 0.44 | 4.34 | 7.6 |
| 2026-11-09 | 2.41 | – | 0.70 | – | 0.83 | 6.52 | 14.3 |
| 2026-11-10 | 2.54 | – | 0.91 | – | 0.53 | 5.89 | 12.5 |
| 2026-11-11 | 2.75 | – | 1.57 | – | 0.38 | 6.54 | 10.9 |
| 2026-11-12 | 2.64 | – | 1.24 | – | 0.45 | 6.15 | 9.4 |
| 2026-11-13 | 2.73 | – | 1.31 | – | 0.84 | 6.79 | 11.4 |
| 2026-11-19 (from 02:00) | 3.39 | 0.02 | 0.78 | 5.22 | 0.18 | 12.08 | 15.3 |
| 2026-11-20 (17 hours saved) | 4.01 | 0.01 | 0.74 | 0.13 | 0.17 | 7.65 | 12.7 |
| 2026-11-21 | 3.49 | 0.01 | 0.66 | 0.00 | 0.13 | 6.61 | 13.4 |
| 2026-11-22 | 4.01 | 0.01 | 0.42 | 0.01 | 0.23 | 6.89 | 10.8 |
| 2026-11-23 | 3.58 | 0.01 | 0.68 | 0.20 | 0.25 | 6.87 | 8.8 |
| 2026-11-24 | 2.90 | 0.01 | 0.82 | 0.10 | 0.33 | 6.55 | 13.1 |
| 2026-11-25 (to 21:00) | 3.12 | 0.01 | 1.17 | 0.19 | 0.35 | 7.48 | 14.5 |
| **Average, Nov 6 to 13** | **2.50** | – | **0.94** | – | **0.60** | **5.85** | |

All figures are CPU cores. In this period go received a quarter of www's
API traffic as a copy, plus go.cbioportal.org's own visitors and the
nightly parity check, while Java answered all of www and api. So go's
column is not a like-for-like share; per request it is in the
[ClickHouse load per request](#clickhouse-load-per-request) section.

Other users can load the service far more than this, unannounced. On
November 19, cBioLab used 5.2 cores on average over the day, more than
Java and go together, and one replica briefly reached all 8 cores. That
load had nothing to do with go or Java. A ClickHouse figure for a single
day therefore says little about go on its own; the per-group split above
does. The Java importer's column stays near zero on every saved day,
including November 24, when a public import ran.

![ClickHouse CPU per day, split into Java portals, go, everyone else and ClickHouse's own background work](images/production-clickhouse-per-day.png)

The figure shows the same days as the table, stacked. The grey top of each
bar is ClickHouse's own background work, such as merging newly written
data. From November 19, Java's share was 2.9 to 4.0 cores a day. Since the
switch, go answers api.cbioportal.org, so Java's queries come from
www.cbioportal.org's website, which Java still serves. go's share includes
a copy of a quarter of www's website traffic.

The next figure puts the pods, ClickHouse and the requests on one time
line, from October 7 to today. The dotted line marks the switch on
November 6, when go started answering api.cbioportal.org. From then on,
the Java API pods get no requests, and go's API pods answer between
about 230,000 and 1.35 million requests a day.

![API pod CPU, ClickHouse CPU by who sent the queries, and requests per day, from October 7](images/production-load-since-october.png)

ClickHouse keeps its query log for only a short time, and clears it when
its servers are replaced, so the load is saved every hour. That is why the
ClickHouse part starts on November 6. Days from November 14 to the early
hours of November 19 are missing: the servers were replaced on November 18
and again early on November 19, which cleared the log before those days
were saved.

## Why go uses less memory

A Java API pod used about 1.8 GB of memory on average and a go pod about
50 MB. The importers differ just as much: 3–4 GB for Java and 35–215 MB for
go. Four things explain most of the gap.

**1. Java reserves memory ahead of time.** A Java program runs inside the
Java virtual machine (JVM), which manages memory for it. The production API
pods start the JVM with a maximum of 6 GB (`-Xmx6g`). The JVM lets its memory
grow toward that maximum before it cleans up thoroughly, and it gives freed
memory back to the system slowly. So a Java pod's memory shows how much it is
*allowed* to use more than how much it *needs*. go's runtime cleans up a
little at a time while the program runs, so its memory stays close to what
it is actually using.

**2. Java brings a lot of machinery along.** The Java backend is built on
Spring Boot. Before it answers its first request, it loads thousands of
classes from many libraries, plus the JVM's own compiler, which turns hot
code into machine code while the program runs. That takes hundreds of
megabytes. go's API is one program that was compiled to machine code ahead
of time. The whole program is a single file of about 25 MB.

**3. go sends large answers row by row.** When a client asks for a large
answer, for example a whole data profile with millions of values, Java first
reads all of it from the database into a list in memory, then turns the list
into JSON and sends it. Its memory grows with the size of the answer. go
writes each row to the client as soon as it arrives from ClickHouse, reusing
the same small buffers, so its memory stays about the same whether the answer
has ten rows or ten million. (Before go worked this way, the biggest
downloads made its pods run out of memory too.)

**4. The go importer lets the database do the work.** Java's importer reads
every record into Java objects, checks and converts it, and keeps lookup
tables in memory, such as every gene. It also starts a new JVM for each
file. go's importer copies each file into ClickHouse almost unchanged, in
batches, and then builds the final tables with SQL that runs *inside*
ClickHouse. ClickHouse uses memory for that work, but it is the database
server both importers already use, and its memory is not counted in either
importer's number above.

Two cautions when reading these numbers:

- go received about a tenth of Java's requests (the mirrored share), at
  about 3 requests a second in total. At that rate both servers are mostly
  idle, so the gap mostly shows the cost of simply running each one. go
  has not yet been tested at www's full request rate.
- Java's memory could be lowered by giving the JVM a smaller maximum, at the
  risk of more frequent cleanups and out-of-memory errors on large answers.
  go needs no such setting to stay small.

## ClickHouse load per request

ClickHouse logs every query along with a tag that says which server sent it.
The totals for each server were divided by its number of requests. Java's
`SELECT 1` connection checks are left out.

| Window | Traffic | ClickHouse CPU per request, Java / go |
|---|---|---|
| 2026-10-06, 10 hours | www and api together | 131 / 99 ms (0.75×) |
| 2026-10-06 to 10-08, 3 days | www | 1.47× |
| 2026-10-06 to 10-08, 3 days | api | 0.92× |

The 3-day numbers are the better guide: a 10% sample of a 10-hour window
catches the rare heavy requests unevenly. Two things made go cost more on
www's traffic:

- **No response cache.** Java's Redis cache answers 65–75% of its lookups
  without asking ClickHouse. go asks ClickHouse every time.
- **One slow query.** Counting a pan-cancer molecular-data request
  (`projection=META`) read 9.8 GiB and took 32 s of CPU, because the protein
  part of the query could not use the table's index. It now reads 127 MiB
  and takes 3.5 s of CPU. It was go's most expensive query.

go also sends more queries per request than Java (1.66 vs 0.65 on
2026-10-06), because about 0.6 per request check whether its metadata cache
is still fresh.

One example: the query for a single gene's molecular data reads 3.7 MB on go
(57 ms CPU) and 21 MB on Java (48 ms CPU).

## Headline requests

One client outside the cluster sent each request three times, one second
apart, on 2026-10-06 around 17:24 UTC. The table shows total time in ms for
the first request, then the average of the two repeats.

| Request | www | go |
|---|---|---|
| `GET /api/studies` | 385 / 168 | 607 / 280 |
| `GET …/molecular-data`, 1 gene, brca_tcga_pub2015 | 465 / 207 | 472 / 348 |
| `POST /api/molecular-data/fetch`, 5 genes × 2 profiles | 908 / 382 | 738 / 491 |
| `POST …/mutations/fetch`, 3 genes, msk_impact_2017 | 739 / 464 | 444 / 345 |
| `GET /api/studies/msk_impact_2017/clinical-data` | 3,524 / 1,966 | 734 / 708 |
| `POST …/discrete-copy-number/fetch`, 6 genes, msk_impact_2017 | 294 / 214 | 530 / 310 |

go is faster on the three largest first responses. It is about the same on
the molecular-data GET and slower on the two small requests. www's repeats are
fast because Redis answers them.

## Parity

The `paritydiff` tool sends the same logged production requests to
api.cbioportal.org and to go and compares the answers (see
[Parity with Java](parity.md)). The "logged" set ran against go on a fresh copy of
production's data. The [nightly job](parity.md#nightly-parity-job) runs
against go.cbioportal.org.

| Request set, 2026-10-06 | Requests | Identical | Known differences | Unexplained |
|---|---|---|---|---|
| Logged | 618 | 613 | 5 | 0 |
| Nightly, first run | 5,009 | 4,918 | 26 | 65 |

Known differences have a reason. Examples are bugs in www, fields that
describe the server itself, saved sessions that exist only on www, and rows
that tie in sort order. The nightly run's unexplained differences are tracked
in cBioPortal/cbioportal-go#1.

## Frontend e2e run

The frontend's end-to-end (e2e) tests click through the real web pages in a
browser. This run used the 598 tests written for public portals, with two
workers and `CI=1`, against www and go.cbioportal.org on 2026-10-02 and 03.
The table covers the 182 tests that passed on both.

| | www | go |
|---|---|---|
| Total time | 2,476 s | 2,312 s (−7%) |
| Median per-test ratio go/www | | 0.86 |
| Faster on go | | 142 of 182 |

go was about twice as fast on multi-study expression and faster on most
views. It was slower on the embeddings tab and the gnomAD tooltip. Most tests
that failed on go failed for setup reasons: they needed www's saved sessions,
or go served a different frontend build.

## Cost estimate

Prices are AWS on-demand list prices in us-east-1.

**Java.** These are the Java backends and the servers ("nodes") they ran
on, on 2026-10-06. For portals with blue and green copies, only the copy
serving traffic is counted.

| Account | Portals (pods) | Nodes | ≈ $ per month |
|---|---|---|---|
| Public portals | www (2), api (2), GENIE public (3) and private (3), containerized, master, public beta (1 each) | 3 × r7g.xlarge, 3 × r7g.large, 2 × t4g.xlarge | 900 |
| MSK | MSK (2), MSK beta, private, SCLC, triage, staging (1 each) | 3 × r7g.large, 3 × t4g.large | 380 |
| **Total** | 20 pods | | **1,280** |

The Redis response caches add about $215 (2 × r7g.large, 2 × t3.medium).

**go.** A go pod uses 48 MiB of memory on average (131 MiB at most), so every
portal fits on a few small nodes: about $100, two in each account. ClickHouse
Cloud is not included:
it is billed at a flat rate, and go uses 0.92 to 1.47 times Java's CPU per
request there.

**Realized so far.** Nodes come in whole units, so a portal's share of the
cost is saved only when a whole node is freed.

| Step | Status | ≈ $ saved per month |
|---|---|---|
| api.cbioportal.org to go | ✅ done | 155 (1 × r7g.xlarge) |
| www.cbioportal.org to go | 🟡 ready | 155 (1 × r7g.xlarge: the Java pods left fit on one node) |
| Smaller nodes for go (2 × t4g.medium for 2 × t4g.xlarge) | ⏳ after www | 145 |
| GENIE private to go | 🟡 prepared; needs a Keycloak client | 80 (1 × r7g.large) |
| GENIE public to go | ⬜ needs per-user study access | 155 (the other 2 × r7g.large) |
| containerized and the test portals to go | ⬜ not started | 155 (the last r7g.xlarge) |
| MSK's account (MSK, beta, private, SCLC, triage, staging) to go | ⬜ needs SAML login | 330 (keeps two small nodes for go) |
| Redis response caches | ⏳ after GENIE | 215 |
| **Total** | ✅ 155 saved so far | **1,390** |

## Import

The import benchmark loads two large studies with each importer and times
it. RSS ("resident set size") is the memory a process actually uses; the
table shows the peak of the largest process.

How it was run: `scripts/import-benchmark.sh` on 2026-10-08, against one
local ClickHouse 25.3, with the studies as they are on datahub's master
branch. Each run started from empty databases with genes, cancer types and
gene panels already loaded.

- **Java:** cbioportal-core from `cbioportal/cbioportal:v7.1.2`
  (`cbioportalImporter.py`, `-Xmx6g`, container limited to 8 GiB), then
  `populate_derived_tables.sql`.
- **go:** `ingest`, then `transform` (container limited to 4 GiB).

Each was run twice, and both results are shown.

| Study (rows, MB) | Importer | Import time | Derived/transform time | Peak RSS |
|---|---|---|---|---|
| msk_chord_2024 (21.7M, 346) | Java | 125 / 123 s | 28 / 26 s | 3.2 / 2.8 GB |
| | go | 17 / 21 s | 34 / 44 s | 35 / 37 MB |
| msk_impact_50k_2026 (49.2M, 589) | Java | 281 / 256 s | 45 / 54 s | 3.9 / 3.7 GB |
| | go | 39 / 39 s | 58 / 50 s | 213 MB |

go uses little memory because it copies each file into ClickHouse in batches
without changing it. It then builds the tables the API reads with SQL inside
ClickHouse. Java reads every record into its own memory and starts a new Java
process for each file.

Java also runs a validator, which go does not have. It is not counted above.
It adds 56–71 s and 0.6 GB on msk_chord_2024, and 132–141 s and 1.2 GB on
msk_impact_50k_2026.

### Load on ClickHouse

The table above counts only the importers' own work. ClickHouse does work
too: it stores the rows, and for go it also builds the tables the API reads.
The table below shows ClickHouse's side of the same runs, taken from its
query log and its once-a-second metric log.

| Study | Importer | ClickHouse CPU | Time spent on ClickHouse | Average cores | Largest query's memory | ClickHouse memory above idle | Written | Read |
|---|---|---|---|---|---|---|---|---|
| msk_chord_2024 | Java | 56 / 55 s | 4–5½ min | 0.6–0.9 | 0.5 GB | 0.5 / 1.2 GB | 3.1 GB | 3.4 GB |
| | go | 72 / 80 s | about 1 min | about 1.7 | 1.0 GB | 1.0 / 1.2 GB | 7.8 GB | 8 GB |
| msk_impact_50k_2026 | Java | 86 / 91 s | 8–10 min | 0.5–0.8 | 1.1 GB | 1.2 GB | 6.8 GB | 3.0 GB |
| | go | 151 / 147 s | about 1½ min | 2.3–2.4 | 1.2 GB | 1.2 GB | 21.5 GB | 22 GB |

"ClickHouse memory above idle" is the server's peak memory during the run
minus what it used when idle (about 2.2 GB).

go moves the work into ClickHouse:

- ClickHouse does more work for go: 1.3 to 1.7 times the CPU, and about
  three times the data written. go first copies the files into ClickHouse
  as they are, then builds the final tables from them with SQL.
- go's load is short and heavy: about 2.4 cores for a minute and a half
  on the large study. Java's is light and long: less than one core for 8
  to 10 minutes.
- Both need about the same peak memory on ClickHouse.

Counting both sides, go still needs far less memory and time: Java's
importer itself needs 3 to 4 GB for several minutes, while go's needs at
most 213 MB for about a minute and a half.

These numbers come from one local ClickHouse server, not production. They
count only queries on the benchmark's own databases.

Both importers produced the same samples, patients, clinical data, mutations,
structural variants, alterations and generic-assay rows. One small
difference remains: Java's `clinical_data_derived` table also keeps a row
for each empty value. (In this test go also kept the copy-number segments
whose start is not before their end, 4 on chord and 10 on 50k; it now skips
them as Java does.)

### A portal with all of datahub

The tests above load one study into an empty portal. A real portal holds
hundreds of studies, and one study changes at a time. This test loads all
496 public studies of datahub into one portal, then imports single studies
again, the way a weekly update does.

How it was run: on 2026-11-18 and 2026-11-19, with go's importer, against a
ClickHouse Cloud compute service of its own (2 replicas, each with 8 cores
and 32 GB of memory), with the studies as they are on datahub's master
branch.

| Step | Time |
|---|---|
| Stage all 496 studies (copy their files into ClickHouse), 3 at a time | 33 min |
| Build every table for all 496 studies (a *full build*), on both replicas at once | 34 min |
| Build again after a new importer release that changes no table | 22 s |
| Import `acc_2019` again (1,049 samples, 1.4 million matrix values) | 28 s |
| Import `acc_2019` again with a new importer release that changes no table | 46 s |
| Import `brca_tcga` again (1,108 samples, 157 million matrix values) | 88 s |
| Import `brca_tcga_pan_can_atlas_2018` again (1,084 samples, 141 million matrix values) | 87 s |

The portal holds 388,339 samples and 5.3 billion matrix values (expression,
copy number, methylation and protein levels).

Each single-study import is the study's staging plus building its tables.
For `acc_2019` that is 2 s and 25 s; the other two rows were timed before
the build filled a study's tables four at a time, and took 37–71 s to build. Building one study takes as long in this portal of 496
studies as in a test portal of 10 (36 s for `acc_2019`, 64 s for
`brca_tcga`): only the changed study's rows are built.

For comparison, Java's importer loads about 2 MB of study files a second
(the table above), and datahub's studies are roughly 60 to 100 GB of files.
Loading all of them with Java would take an estimated 10 to 20 hours, one
study at a time. That is an estimate from the two studies above, not a
measurement.

#### Why go imports a study in about a minute

- **Files are stored as they are.** Staging streams each file's values
  into ClickHouse as text, without checking or converting them. Clinical, mutation and other record files
  keep each row's values in one map column, so a study with new columns
  needs no change to the tables.
- **Three studies stage at once,** each sending up to three files at a time.
- **ClickHouse does the work.** The tables the API reads are built with SQL
  inside ClickHouse, not in the importer, so the importer needs little
  memory (it runs with 1.5 GB).
- **Only the changed study is built again.** Every table that holds many
  studies keeps each study's rows in a part of its own (a ClickHouse
  *partition*). An import builds the changed study's rows into new tables,
  then swaps its partitions into the served tables in one step each
  (`REPLACE PARTITION`). The other 495 studies are not touched. The portal
  keeps serving the old rows until the new ones are swapped in.
- **The same ids as Java.** The study keeps the other studies' internal ids
  and numbers its own after the highest one in use, as Java does.

#### Why a full build of all of datahub works

A full build is needed when the code that builds the tables changes, or the
reference genes or shared gene panels do. Building 496 studies at once at
first ran out of memory on ClickHouse, then took long on two tables. Three
changes fixed it:

- **50 studies at a time.** Each table that holds many studies is filled in
  batches of 50 studies, one query per batch, so a query needs the memory of
  50 studies. The largest used 12 GB of the 28.5 GB a replica allows.
- **Clinical data read once per value.** The clinical tables were read
  through a view with a column for each of datahub's 2,448 clinical
  attributes, so 950 million values were built and dropped to keep 7.7
  million. Reading each row's map of values directly takes 0.9 s for all of
  datahub. The two clinical tables went from about 8 minutes each to under 2.
- **Resumable.** A full build that stops part of the way, for example
  because its server went away, is resumed by the next import: the tables
  and batches it finished are kept.
- **Both replicas at once.** One replica writes the rows of an insert
  about as fast as it can, so the build sends two batches at a time, each
  to a replica of its own. A ClickHouse Cloud service sends all queries of
  one connection to the same replica, so the importer keeps one
  connection per replica. This took the full build from 55 to 34 minutes,
  with the same rows, and each replica still needs the memory of one
  batch. `--replicas 1` turns it off (see
  [Configuration](../configuration.md#fitting-a-build-to-the-clickhouse-servers)).

`genetic_alteration_derived` holds every value of every expression,
copy-number, methylation and protein matrix, 9.6 billion values on the hub.
Production's table of the same name holds the same rows, one per value.
Writing and sorting one row per value took more than half of a full build:
about 78 minutes of server time on the hub. The build now stores one row
per gene and profile with the values in a list, and
`genetic_alteration_derived` is a view that unpacks them (see
[Architecture](../architecture.md)). That part of the build takes about 6
minutes on the hub, and every study-view, filter and co-expression response
stays the same, byte for byte.

#### Why a new release builds in seconds

Any change to the code that builds the tables asks for a full build,
because the import cannot tell which tables the change affects. A full
build first works out, for each table, a hash (a fingerprint) of its SQL,
the tables it reads and the studies and reference data. When a table's
hash matches the one recorded by the build that published it, the table
would come out the same, so it is kept as it is: the build reads the
published table, and nothing is copied. Only the tables whose SQL changed
and the tables that read them are built again.

On datahub, a release that changes no table's SQL finishes in 22 seconds
and keeps all 24 tables.

A changed study changes every table, so a build of a new release that also
has new or changed studies could keep nothing. An import therefore checks
first whether the portal was built by another release. If so, it rebuilds
the portal before it stages its studies, while no study has changed, and
then imports the studies with a study build. Re-importing `acc_2019` with a
new release takes 46 seconds this way: 19 for the rebuild, 27 for the
study. A release that changes, for example, how the
mutation count is computed rebuilds the clinical tables, which take a few
minutes, but keeps `genetic_alteration_lines`.

### On your own computer

`cbioportal-curate` runs the importer and the API in one program, with
ClickHouse inside it (chDB), on a laptop. On a Linux server with cBioPortal's
5 test studies:

| Step | Time |
|---|---|
| Import the 5 test studies into an empty portal | 8–9 s |
| Show an edited clinical value in the API, after the file is saved | 9 s |
| Download and import `acc_2019` from cbioportal.org's study archives | 25 s |

The API contract tests that CI runs against a full server pass against it
(224 of 227; the other 3 expect the test portal's login settings).

## Build and start-up time

How long a developer waits between changing the code and trying the change
decides how quickly the backend can be worked on. This section measures that
wait for both backends.

Both were measured on 2026-10-22 on the same machine, with 4 CPU cores and
16 GB of memory. Java is version 7.2.0, built with Maven 3.9 and Java 21 in
the official Maven image. go is the main branch, built with Go 1.27.3. Each
number is the range of two or three runs.

| Step | Java | go |
|---|---:|---:|
| Rebuild after changing one file | 47 s | 1.5 s (API), 2.5 s (all four programs) |
| Start until the first request is answered | 16–19 s | 0.14 s |
| First build on a new machine, downloading dependencies | 174 s | 67–72 s |
| Full rebuild, dependencies already downloaded | 47–57 s | 67–72 s |
| Container image, download size | 492 MB | 80 MB |
| Container image, unpacked | 1.33 GB | about 120 MB |
| Checks on a pull request (GitHub Actions) | about 7 min | about 2 min |

What each row measures:

- **Rebuild after changing one file.** One line is added to one source file,
  then the program is built again. For Java this is `mvn package`, which
  compiles the project again and packs the 130 MB Spring Boot jar. For go it
  is `go build`, which compiles only the changed package and what depends on
  it.
- **Start until the first request is answered.** The time from starting the
  program until `/api/info` answers, against the same ClickHouse database
  with the test studies. Java's own log reports 13 to 15 s of this as
  Spring Boot starting up. Java was measured with version 7.1.3, because
  7.2.0 needs a newer database schema than the local test database has. Both
  versions start the same Spring Boot application.
- **First build and full rebuild.** For go, a full rebuild compiles the
  standard library and every dependency from source, because its build
  cache is empty. That only happens on a new machine or a CI runner without
  a cache. Java's full rebuild reuses its downloaded libraries, which come
  already compiled, so it is faster than go's here.
- **Scope.** Java's numbers are for the web API only. Its importer is a
  separate project (cbioportal-core) with its own build. go's numbers cover
  all four programs, the importer included.
- **Checks on a pull request.** The average of recent pull request runs in
  each repository on GitHub. Java's are its core and integration tests, which
  run side by side. Java's frontend tests run separately on CircleCI and are
  not included. go's are lint, unit tests, contract tests and the image
  build.

## Code size

Lines of code, not counting blank lines and comments. The go numbers were
counted on 2026-10-19, and the Java numbers on 2026-10-03. The frontend,
which both use, is not counted.

| | Main code | Tests |
|---|---|---|
| **cbioportal-go** (API + importer) | **≈ 38,100** | ≈ 20,200 |
| cbioportal (Java backend) | ≈ 80,000 | ≈ 60,500 |
| cbioportal-core (Java importer + Python validator) | ≈ 33,300 | ≈ 22,700 |

The go row counts the API and the importer, with the contract tests. It
leaves out the cbioportal.org tools and the Java-migration tools, which add
about 5,800 lines of code and 2,000 lines of tests.

go is about a third of the size and uses one language. It has seven direct
dependencies, listed in [Architecture](../architecture.md#dependencies).
go does not yet have the study validator, SAML login and
a few MSK-only endpoints, which would add roughly 5,000–10,000 lines. The
container image, frontend included, is about 120 MB unpacked. The Java image
is 1.33 GB ([Build and start-up time](#build-and-start-up-time)).
