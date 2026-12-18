# Java quirks

The Java backend of cBioPortal does some things that look like bugs or odd
choices. This page lists each of them and says what go (this project) does
about it. Read it when go gives an answer that surprises you, or before you
"fix" something that only looks broken.

go answers every request the way Java does, so for most quirks go does
the same odd thing on purpose. Clients, including the cBioPortal
frontend, may depend on them. But where Java is plainly wrong, go fixes it:

- Java answers a valid request with an error (often a 500). go answers with
  the data.
- Java answers with wrong data, such as another study's rows or a wrong
  count. go answers with the right data.
- Java accepts a paging or sorting parameter (`pageSize`, `pageNumber`,
  `sortBy`, `direction`) and then ignores it. go follows it.

go also adds a few parameters that Java's endpoints do not have. Without
them, go answers as Java does.

Every fix and every added parameter is listed here, most with a test that
keeps it working.

**Summary.** The page has 158 entries:

| What go does | Entries | Meaning |
|---|---|---|
| Copied | 86 | go does the same thing as Java, on purpose. |
| Fixed in go | 60 | Java gives an error or wrong data, or ignores a paging or sorting parameter, and go gives the right answer. |
| Added in go | 1 | go accepts a parameter that Java's endpoint does not have, so Java ignores it. Without the parameter, go answers as Java does. |
| Can't match | 10 | Java gives a random or changing answer, so go cannot give the same one. |
| Does not apply | 1 | The quirk has no counterpart in go. |

A test checks 84 of the 86 copied entries. The two without a test are the
mutation's genome build, which comes from production's data, and the
marker a failed study export writes, which would need an export that fails.

**How to read the tables.** Each table has four columns:

- **Behaviour** says what Java does.
- **Java source** names the Java class that causes it. Sometimes it names
  the place the behaviour was seen instead: "www" means production
  (www.cbioportal.org), and "fixtures" means the Java backend run on the
  test studies.
- **go** says whether go copies it, fixes it, adds a parameter for it, or
  can't match it.
- **Pinned** names the test that checks go's behaviour, so it cannot
  change by accident. A dash means there is no test. The test can be one
  of these:
  - A contract test in `test/`, such as `TestContractTrailingSlashGet`. Tests
    named `TestContract…` or `TestOracle…` also pass against the Java
    backend.
  - A unit test in `internal/`.
  - A line in a parity list. Parity checks send the same requests to go
    and to Java and compare the answers. "known.go" is
    `rewrite/java-v7-to-go/loggedgen/known.go`, the list of differences we expect
    when replaying requests that production logged. "corpus" names a
    request in `test/parity/corpus.txt`, a hand-written list of requests
    the frontend makes. "fixtures" is the run against the Java backend
    itself (see [Parity with Java](parity.md#java-oracle)).

A few more terms used below:

- **Projection** is a request parameter that picks how much of each record
  to return: `ID` (just the ids), `SUMMARY`, `DETAILED`, or `META` (no
  records, only a `total-count` header).
- **`sortBy`** is a request parameter that names the field to sort a list by.
- A **500** is the HTTP status for "server error". A **400** means "bad
  request", and **200** means "OK".

## Contents

- [What go fixes](#what-go-fixes)
- [What go adds](#what-go-adds)
- [Request handling and errors](#request-handling-and-errors)
- [Studies](#studies)
- [Genes](#genes)
- [Samples, patients and clinical data](#samples-patients-and-clinical-data)
- [Molecular data and projections](#molecular-data-and-projections)
- [Study view and group comparison](#study-view-and-group-comparison)
- [Sessions and export](#sessions-and-export)
- [Importer](#importer)
- [Nondeterminism](#nondeterminism)

## What go fixes

This table collects all 59 fixes in one place (the two trailing-slash
entries share a row). It shows what a client gets
from go that it would not get from Java. Most fixes are in the API. The
last four are in the importer: go keeps data that Java throws away or
refuses, or stores less where Java stores empty rows.

| Area | Java | go |
|---|---|---|
| A path with a trailing slash, such as `/api/studies/` or `/study/summary/` | Java from v7.2.4 answers 404 for every such API path, and for the portal pages `/index/`, `/index.html/` and `/study/summary/`. Before that, only a POST to an older multi-study endpoint (`clinical-data/fetch/`, `survival-data/fetch/`, …) failed: a 400 for bad JSON, an empty 400 for `generic_assay_data`, a 500 for any other body. | go answers as it does without the slash. |
| A number with a fraction where the body wants a whole number (`"entrezGeneIds": [100.7]`) | Java drops the fraction and reads gene 100. | go refuses the request as malformed, as Java does for any other bad value. A whole number written as a decimal (`100.0`, `1e2`) is read as that number by both. |
| A field the filter does not have in the body of an older fetch endpoint (`molecular-profiles/fetch`, `patients/fetch`, the multi-study filters, …) | Java answers 200 with an empty body. | go skips the field and answers as without it. TestClinicalAttributeCountsUnknownProperty pins it for `clinical-attributes/counts/fetch`. |
| `GET /api/genes/{symbol}` and `/aliases` for a symbol with several Entrez ids | Java answers 500, "multiple Entrez gene IDs". | go answers the first matching gene. |
| `studies/fetch`, `/api/legacy/studies` | Java reports `allSampleCount: 1`. | go reports the number of samples in the study's `_all` sample list. |
| `studies/fetch`, `/api/legacy/studies`, `treatmentCount` | Java counts only timeline events of type `Treatment`, so a study whose events are typed `TREATMENT` reports 0 treated patients. | go counts both spellings, as `GET /api/studies` does in Java too. |
| Study list, `resourceCounts` | Java also counts resources of other studies that share a resource id. | go counts only this study's resources. |
| Genes pages | Java sorts every page by gene symbol and drops symbols that have more than one Entrez id. | go returns the page in the order `sortBy` asks for. |
| Genes `sortBy=cytoband` or `length` | Java fails with a 500. | go sorts the genes by their cytoband or length on the portal's reference genome. |
| Keyword searches with `sortBy` | Java ignores `sortBy` and `direction` when searching genes, patients or `/api/legacy/studies` by keyword. | go sorts the matches as asked. |
| `/api/legacy/studies` keyword search, later pages | Java fills every page that has too few matches with the studies of the matching primary site, starting from the first one each time, so pages repeat studies. | go makes one list, the matches and then those studies, and cuts the pages from it. |
| `projection=ID` with `sortBy` | About 30 list endpoints ignore `sortBy` and `direction` when only ids are asked for. | go sorts the ids as it sorts the full records. |
| Clinical table, unknown `sortBy` | Java fails with a 500. | go answers with the table. |
| `generic_assay_data/fetch` with an unknown profile id | Java fails with a 500, even when other ids are good. | go answers for the profiles that exist. |
| `not-ready-yet/custom-data-bin-counts` for an unknown attribute | Java fails with a 500. | go answers an empty list. |
| `samples/fetch` with only skipped `uniqueSampleKeys` | Java lists every sample of every study. | go answers an empty list. |
| Sample keyword search with `sortBy` | Java fails with a 500 unless `projection=ID`. | go answers with the matches. |
| `structural-variant/fetch` with a query whose `gene1` or `gene2` has no `entrezId` and no `specialValue` | Java fails with a 500. | go leaves that side unconstrained. |
| `clinical-events-meta`, `survival-data` | Java fails with a 500 for more than one patient, because a method it calls does not exist. | go answers with the data. |
| `clinical-data/fetch` without `identifiers` | Java fails with a 500 (a null pointer error). | go answers with an empty list. |
| `treatments/*` for a study without treatment data | Java returns the treatments of every study in the portal. | go returns an empty list. |
| `treatments/patient` for studies that share patient ids | Java lists the other study's samples under a treated patient, and counts the patient once. | go keeps each study's patients and samples apart. |
| Alteration enrichments across gene panels | When no sample of a group has a gene altered, Java counts every sample of the group as profiled for it, even samples whose panel lacks the gene. This changes the p-value. | go counts only the samples profiled for the gene. |
| Clinical table without `pageSize` | Java returns no samples, but the full total count. | go returns every sample. |
| Alteration enrichments, a gene profiled in fewer than two groups | Java gives the gene p = 0, the most significant value, although nothing was compared. | go gives no p-value. |
| Age bins in `clinical-data-bin-counts` for an attribute whose id ends with `_AGE` | Java does not treat it as an age, so its first bin does not start at 18. | go starts the first bin at 18, as for other age attributes. |
| A numerical filter whose bins cover every number, on the newer study view endpoints, and a genomic or generic assay filter after one with a numerical bin | Java also selects the samples without a number. With NA also selected, it selects only those. A later filter of only NA selects every sample with data. | go selects the samples in the bins, and NA when selected, as Java's `/api/legacy/` endpoints do. |
| A clinical data filter on an attribute none of the studies has, on the `/api/legacy/` study view endpoints | Java drops the filter and answers for every sample. | go applies it, so no sample matches, as Java's newer endpoints do. |
| A generic assay selection filter (a categorical entity, such as an arm-level copy number status), on the endpoints that use the legacy filter code | Java drops the filter and answers for every sample the other filters keep. | go applies it. |
| A gene filter whose query lists two or more alterations | Java also selects the samples with any later alteration in any gene. | go selects the samples with one of the alterations in that gene. |
| Alteration filter that selects none of a group of options (no driver, VUS or unknown oncogenicity, or no tier), in the mutated genes and alteration enrichments | Java skips the whole filter unless another option is partly selected, so selecting nothing answers every row, while selecting only one option filters. | go keeps the flag in force, so selecting nothing keeps no row. |
| Alteration filter with a mutation status option off, in alteration enrichments | Java applies the status to copy-number events too. They have no status, so turning off unknown status removes every copy-number event. | go applies the status only to mutations and structural variants. |
| Alteration filter with an empty tier map and no unknown tiers | An empty map means all tiers, but Java then adds no condition, so rows without a tier stay. | go keeps the rows that have a tier. |
| A numerical clinical data filter with a range and NA | Java fails with a 500 ("SQL exception"). | go answers with the samples in the range and the NA samples. |
| A case list name with an underscore, in a study view filter | Java reads the underscore as "any character", so it also selects other lists. | go matches the name literally. |
| Generic assay data, `projection=ID` | Java fails with a 500. | go answers with the data. |
| META on six fetch endpoints | Java ignores META and returns the records without a total count. | go returns an empty body with the total count. |
| `mutations/fetch` with `sampleMolecularIdentifiers` | Java returns each sample's mutations from every mutation profile of its study, such as the `_uncalled` profile next to `_mutations`. | go returns the mutations of the profiles named. |
| `genomic-data-bin-counts` with two profiles | Java puts every gene in the first profile's type and adds an extra NA bin. | go puts each gene in its own profile. |
| `genomic-data-bin-counts` and `generic-assay-data-bin-counts` with several genes or entities | Java adds one NA bin for the whole request, to one of them, so the others have none. | go gives each gene or entity its own NA bin. |
| Structural variant pair counts | Java adds earlier pairs' gene panels to later pairs. | go reports each pair's own panels. |
| Numeric filter on a patient-level generic assay | Java ignores the filter. | go filters by patient. |
| Categorical enrichment, patient-level | Java fails with a 500. | go answers with the enrichment. |
| Namespace attributes | Java reads them from one record, picked at random. | go reads them from every record. |
| `variant-counts` for a mutation profile | Java also lists outdated counts: the importer adds a profile's counts each time it computes them and never removes the earlier ones. | go counts the profile's current mutations, so it gives one row per gene and keyword. |
| `clinical-data-bin-counts` where the filtered samples have no value for an attribute | Java counts each sample as NA once for every selected study that defines the attribute, so there can be more NA samples than samples. | go counts each sample once. |
| Clinical data counts and bins for an attribute that some selected studies store per patient and others per sample | Java counts every sample of the selected patients, also samples outside the selection. | go counts only the selected samples. |
| `clinical-data-counts` and `clinical-data-bin-counts` that ask only for attributes none of the selected studies has | Java fails with a 500 ("SQL exception"). | go answers with an empty list. |
| Clinical data enrichments (`/api/not-ready-yet/clinical-data-enrichments/fetch`) for a categorical attribute that some of the groups' studies store per patient and others per sample | Java matches every value to its patient and then to each of the patient's samples in the group, so a sample's value counts once for every sample its patient has there. A patient with two samples counts twice, which inflates the score and the p-value. | go counts each sample's value once, as Java's older `/api/clinical-data-enrichments/fetch` does. |
| `mutation-data-counts` with `projection=DETAILED` and `includeSampleIds=true` and a study view filter | Java builds the "Not Profiled" item from every sample of the studies, also samples the filter left out, so the count can be far too high. | go counts only the filtered samples, as `projection=SUMMARY` does. |
| A request body over 64 MB once decompressed | Java has no limit for a plain body. It stops a gzip body at 80 MB (`request_gzip_body_size_bytes`), with a server error. | go answers 413 ("Request body too large"). |
| `clinical-data-density-plot/fetch` with a bin count over 1000, `clinical-data-violin-plots/fetch` with `numCurvePoints` over 10000 | Java sizes its arrays from the parameter without a limit. | go answers 400 ("... must be at most ..."). |
| Study view bins that would need more than 100000 bins (a tiny `binSize`, a very wide range), and numbers with an exponent beyond 10000 | Java builds every bin, or accepts the number and does the arithmetic. | go answers 400 ("Too many bins") or treats the value as not a number. |
| A page number so large that `pageSize * pageNumber` does not fit in an integer | Java computes a wrapped (negative) offset or fails. | go answers an empty page. |
| `/proxy/oncokb` and `/proxy/dev/oncokb` with a path holding `..`, `?` or `#` | Java appends the path to the proxied address as it is, so a request can reach other paths on that host with the portal's token. | go answers 400. |
| Import: `clinical_data_derived` | Java stores a row for every attribute and case, even empty ones. | go stores only real values. The API answers the same. |
| Import: timeline rows | Java drops rows for patients not in the study, and rows with more fields than the header. | go keeps them. |
| Import: a study with `add_global_case_list: true` and a case list of its own named `<study>_all` | The import stops, because the stable id is already taken. | go keeps the study's own list and adds no second copy. |
| Import: a copy-number segment whose start is not below its end | Java skips a single-base segment with a warning. | go keeps it. |

## What go adds

Java gives 33 endpoints that can return very long lists no way to ask for
one page at a time. Examples are the molecular data, clinical data and
structural variant fetches, and the enrichments. go adds Java's paging
and sorting parameters (`pageSize`, `pageNumber`, `sortBy`, `direction`)
to them. They are optional: without them, the answer is exactly what Java
would send. They are checked as Java checks them on its own list
endpoints, so a bad value gets the same kind of 400. The list of
endpoints, their sort fields and the endpoints left out are in
[API coverage](api-coverage.md#paging-that-go-adds). The tests
`TestAddedPaging` and `TestAddedPagingParams` pin them.

go also adds a gene parameter, `entrezGeneId`, to the copy-number GET
(`GET /api/molecular-profiles/{id}/discrete-copy-number`). Java's GET has
none, ignores one in the address, and answers with every gene's calls.
With it, go answers with that gene's calls. It is listed under
[Molecular data and projections](#molecular-data-and-projections) as
"Added in go", and the served API descriptions list it too.

go also limits what one query of a bulk endpoint may cost ClickHouse:
memory, time, the rows it reads, and the memory a sort may use before it
moves to disk. So go refuses some requests that Java answers, such as all
the methylation data of a pan-cancer study in one request.
Java has no such limits. A request that hits one before any data is sent
gets a 400 with a `message` that suggests naming genes, fewer samples, or
paging. One that hits it later is broken off, never cut short silently.
Normal requests stay far below the limits. See
[Limits on bulk requests](../configuration.md#limits-on-bulk-requests).
The tests `TestLiveBulkLimits` and `TestLiveBulkLimitTrips` pin them.

go also adds the portal property `robots.disallow_all`, for preview sites
that should stay out of search engines. When it is `true`, `/robots.txt`
asks every crawler to stay away and the sitemaps answer 404, whatever
`sitemaps` says. Java has no such setting. `TestRobotsDisallowAll` pins it.

## Request handling and errors

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| When Java hits an error it did not plan for, it returns Spring Boot's generic 500 body with no message. | BasicErrorController | Copied. | TestFailHidesDatabaseErrors, TestOracleSpringErrorTimestamp |
| When a parameter is given twice, Java uses only the first value. For example, `entrezGeneId=7157&entrezGeneId=5925` reads only TP53. If the first value is not a number, the error message lists all values joined by commas. A text parameter, such as `attributeId`, `keyword` or `sampleListId`, instead gets all values joined by commas: `attributeId=A&attributeId=B` asks for the attribute `A,B`, which does not exist. | Spring parameter binding (ArrayToStringConverter for text) | Copied. | TestContractRepeatedEntrezGeneID, TestContractRepeatedStringParam |
| A path with a trailing slash, such as `/api/x/`, answers 404 with Spring's error body, for every method. Up to v7.2.3 Java answered it as `/api/x`, so scripts may still send such paths. | Spring Framework 7 has no trailing-slash matching, so WebAppConfig no longer sets `setUseTrailingSlashMatch` | Fixed in go. go answers as it does without the slash. | TestContractTrailingSlashGet, TestTrailingSlashMatch, known.go |
| Up to v7.2.3, a POST with a trailing slash to an older multi-study endpoint, such as `clinical-data/fetch/`, failed. Bad JSON gave a 400. `generic_assay_data` gave an empty 400. Any other body gave a 500. From v7.2.4 these answer 404 like every other slashed path. | InvolvedCancerStudyExtractorInterceptor matches exact paths | Fixed in go. go answers as it does without the slash. | TestContractTrailingSlashPost, TestTrailingSlashMatch, known.go |
| An older fetch endpoint answers 200 with an empty body when Java cannot read its request body, for example a list sent as a single value or an unknown enum value. This covers the multi-study filters and `patients/fetch`, `molecular-profiles/fetch`, `copy-number-segments/fetch`, `survival-data/fetch` and `clinical-events-meta/fetch`. | InvolvedCancerStudyExtractorInterceptor reads these bodies before the controller | Copied. | TestContractFilterValidation, TestReadInterceptedFilters |
| The same endpoints also answer 200 with an empty body when the request body has a field the filter does not have. For example, `{"studyIds":["lihc_tcga"],"projection":"DETAILED"}` to `molecular-profiles/fetch` gets an empty answer, because `projection` belongs in the URL. | InvolvedCancerStudyExtractorInterceptor (a plain `ObjectMapper`, which fails on unknown fields) | Fixed in go. go skips the unknown field and answers as without it. | TestContractInterceptedFilterUnknownProperties, TestReadInterceptedFiltersIgnoreUnknown, known.go |
| A number with a fraction where the body wants a whole number, such as `"entrezGeneIds": [100.7]`, is read without its fraction, as gene 100. A whole number written as a decimal (`100.0`, `1e2`) is read as that number. Python scripts often send gene ids this way. | Jackson's default `ACCEPT_FLOAT_AS_INT` | Fixed in go. go reads `100.0` and `1e2` as Java does, and refuses `100.7` as a malformed body. | TestReadBodyFraction, TestReadBodyCoercesScalars |
| A structural variant fetch with an empty `sampleMolecularIdentifiers` list returns nothing, even when `molecularProfileIds` is given. Java uses the sample list whenever it is present. | StructuralVariantController | Copied. | TestContractStructuralVariantQueries |
| An empty text parameter still counts as given. So `sampleListId=` selects no samples. The same happens when a number is turned into a sample list name. | Spring / Jackson | Copied. | TestContractRequiredParams |
| Paths with `;`, `//`, `.` or `..` segments, or with an encoded `.` or `%`, get a 400 before any endpoint sees them. | StrictHttpFirewall, Tomcat | Copied. | TestContractFirewall, TestJavaFirewall |
| Only a fixed list of about 25 paths serves the portal page. Other paths outside `/api/` get a 404, even ones the frontend has a page for, such as `/about` and `/faq`. Those pages still work when you click your way to them. Paths are matched exactly as Spring does: `/patient/x` serves the page, but `/patient/x/` and `/restore/` do not. | WebAppConfig.addViewControllers, IndexPageController | Copied, except that `/index/`, `/index.html/` and `/study/summary/` still serve the page in go, as in Java up to v7.2.3. Java from v7.2.4 answers 404 for them. | TestPortalRoutes, TestContractPortalRoutes |
| `/installations`, `/tutorials`, `/oql` and `/donate` redirect to other websites, although the frontend has its own pages for them. | WebAppConfig.addViewControllers | Copied. | TestPortalRoutes, TestContractPortalRoutes |
| The API descriptions answer 406 ("not acceptable") when the request's `Accept` header rules out their format. For example, `Accept: application/json` on `/api/v3/api-docs.yaml` gets a 406. With no `Accept` header, or with `*/*`, they answer normally. | Spring content negotiation (springdoc's endpoints declare what they produce) | Copied. | TestOpenAPIDocsAccept |
| Every answer carries Spring Security's default headers, including `Cache-Control: no-store`, so browsers cache nothing, not even images or the frontend's code. | Spring Security defaults | Copied, except that go lets browsers cache the frontend's code files, which are several MB. | TestSecurityHeaders, TestContractSecurityHeaders |
| Java's request log records status 200 for a request that ends in a 500. It reads the status before the error page is written. | RequestLoggingFilter | Does not apply. go's access log records the real status. Lists of requests built from production's log may contain Java 500s marked as 200. | paritydiff `status` outcome |
| A request body over 64 MB after decompression, including a small gzip body that expands past it, answers 413 with `{"message":"Request body too large"}`. | No limit for a plain body; GzippedInputStreamRequestWrapper stops a gzip body at 80 MB with an IOException | Fixed in go. | TestLimitBodyGzipBomb, TestLimitBodyThroughBodyErrors, TestOncokbProxyBodyLimit |
| Density plot `xAxisBinCount` / `yAxisBinCount` over 1000 and violin `numCurvePoints` over 10000 answer 400 (`xAxisBinCount must be at most 1000`). | StudyViewController, ViolinPlotServiceImpl allocate from the parameter | Fixed in go. | TestPlotResolutionCaps |
| Study view bin requests that need more than 100000 bins answer 400 (`Too many bins: ...`). A number whose exponent is beyond 10000 in either direction is read as not a number, so a bin boundary or clinical value like `1e999999999` cannot make go multiply by a huge power of ten. | DataBinner, BigDecimal | Fixed in go. | TestBinCountLimit, TestParseDecimalRejectsHugeScale, TestCmpDecidesByMagnitudeWithoutAlignment, TestScientificBinsTerminateOnUnderflow |
| A `pageNumber` or `pageSize` beyond the 32-bit range answers an empty page (or the whole list for a huge size), never a negative offset. Also for the clinical data table and the sitemap `page`. | PageableUtil offset arithmetic | Fixed in go. | TestPageOffset, TestPageListHugePageNumber |
| The OncoKB proxy paths (`/proxy/oncokb/...` after decoding, `/proxy/dev/oncokb/...`) answer 400 when the path has a `.` or `..` segment, a `?`, `#`, backslash, control character, or an encoded dot, slash or backslash. | ProxyController | Fixed in go. | TestSafeProxyPath, TestOncokbProxyRejectsPathEscapes |
| A POST with `Content-Encoding: gzip` whose body is not gzip fails with Spring's 500, because the filter's `GZIPInputStream` throws. | RequestBodyGZipFilter, GzippedInputStreamRequestWrapper | Copied. go answers the same 500. It inflates a real gzip body whatever `enable_request_body_gzip_compression` says, where Java answers 500 for any gzip body when that property is off. | TestContractGzipBodyNotGzip |

## Studies

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| `GET /api/studies` numbers its pages from 1. `pageNumber=0` also gives the first page. | ColumnStoreStudyController | Copied. | TestContractPagingSlicesGetLists |
| `GET /api/legacy/studies` numbers its pages from 0, like every other list. | legacy StudyController | Copied. | TestLegacyStudiesPaging, TestPageListLegacyStudies |
| `GET /api/studies?projection=ID` returns an empty list. | ColumnStoreStudyController | Copied. | TestContractStudyProjections |
| `GET /api/studies?projection=META` returns `[]` with no newline, plus the total count. | ColumnStoreStudyController | Copied. | TestOracleProjectionBehaviour, TestContractStudiesMeta |
| `readPermission` ignores whether the study is public and ignores the PUBLIC group. | ColumnStoreStudyController.getAllStudies | Copied. | TestStudyReadable |
| A study that is being imported (its status is not 1) is listed with `readPermission: false`, but only when `study_availability.enabled` is on. | ColumnStoreStudyController | Copied. | TestContractStudyAvailability |
| `POST /api/studies/fetch` and the `/api/legacy/studies` endpoints report `allSampleCount: 1`. | www (legacy StudyMapper) | Fixed in go. go reports the size of the study's `_all` sample list. | known.go, corpus `studies-fetch-*` |
| `POST /api/studies/fetch` and the `/api/legacy/studies` endpoints count only timeline events of type `Treatment` in `treatmentCount`. A study whose events are typed `TREATMENT`, such as gist_msk_2022, reports 0 treated patients. `GET /api/studies` counts both spellings. | legacy StudyMapper (`event_type = 'Treatment'`) | Fixed in go. Every study endpoint counts both spellings. | TestTreatmentCountBothSpellings, known.go |
| `/api/legacy/studies` and `/api/legacy/studies/{studyId}` write the legacy model, not the column-store one: the nested cancer type is keyed `cancerTypeId` and comes before `allSampleCount`. The list's ID projection lists the studies by id, and META answers only the total count. A keyword is split at spaces, and each part must occur, case-sensitively, in the study's name or id or its cancer type's name or id. Matches come with names that start with the keyword first, then names containing `tcga`, then by name. Studies without sample lists are left out. | legacy StudyController, StudyMapper on ClickHouse | Copied. | TestContractLegacyStudies |
| After the matches, a `/api/legacy/studies` keyword search adds the studies whose cancer type belongs to a matching primary site. A primary site is a top cancer type, right below `tissue`, such as Breast. It matches when its id or name contains the whole keyword, ignoring case. So `keyword=breast` also lists every breast cancer study, although no study name contains "breast" in lower case. The added studies come without resource counts and in the SUMMARY projection, also when the request asks for ID or DETAILED. META counts them. | StudyServiceImpl.findPrimarySiteMatchingStudies, CancerTypeServiceImpl.getPrimarySiteMap | Copied. Java lists the added studies in no set order; go lists them in import order. | TestContractLegacyStudiesPrimarySite, TestPrimarySite |
| With paging, Java adds the primary-site studies of a keyword search to every page that has fewer matches than `pageSize`, and starts again from the first added study each time. Later pages repeat the same studies. | StudyServiceImpl.getAllStudies | Fixed in go. go cuts every page from one list: the matches, then the added studies. | TestContractLegacyStudiesPrimarySite |
| The study list and `resourceCounts` include resources of other studies that share a resource id. | CancerStudyMapper joins `resource_definition` on `resource_id` only | Fixed in go. go counts only the study's own resources. | known.go, corpus `studies-summary` |
| `POST /api/studies/tags/fetch` answers an empty list for an empty list of study ids, although the mapper alone would list every study's tags. A missing or null body is the malformed-payload 400. | StudyMyBatisRepository.getTagsForMultipleStudies, GlobalExceptionHandler | Copied. | TestContractStudyTagsFetchErrors |

## Genes

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| A gene search by keyword also matches gene aliases. It drops symbols that have more than one Entrez id, and it sorts the page by symbol. | GeneServiceImpl.getAllGenes | Copied. With `sortBy`, go sorts the page by it instead (see the keyword row below). | TestOracleGeneKeywordSearch |
| Every other gene page is also sorted by symbol and also drops symbols with more than one Entrez id. So `sortBy` only decides which genes land on the page, not their order. | GeneServiceImpl.filterGenesWithMultipleEntrezIds | Fixed in go. go returns the page in `sortBy` order, which is Entrez id by default. | TestGenesPageFollowsSortBy |
| Keyword searches ignore `sortBy` and `direction`. This happens for genes, patients and `/api/legacy/studies`. | GeneMapper, PatientMapper, StudyMapper | Fixed in go. go sorts the matches by `sortBy`. Without it, they keep the keyword order. | TestGeneKeywordSortBy, TestPatientKeywordSortBy, TestLegacyStudiesPaging |
| `projection=ID` ignores `sortBy` and `direction` on about 30 list endpoints. These are every legacy list endpoint and the three sample endpoints. | the legacy mappers, ClickhouseSampleMapper | Fixed in go. The ids come in the order the full records would. | TestSortedIDProjection, TestSortIgnored |
| `sortBy=cytoband` or `sortBy=length` fails with a 500. Java allows these values, but the gene table has no such columns. | GeneMapper; www and fixtures | Fixed in go. go sorts by the gene's cytoband, or by its length (end minus start), on the portal's reference genome. That is the `ucsc.build` property, which is hg19 unless set. Genes without a location there come last. | TestGeneSortByLocation |
| A reference-genome gene fetch whose first id is an integer reads every id as an Entrez id. A later entry that is not an integer (or is too big) makes `Integer.parseInt` throw, no handler catches it, and Java answers Spring's 500. | ReferenceGenomeGeneController.fetchReferenceGenomeGenes | Copied. go answers Spring's 500 body. A first id that is not an integer reads the list as symbols. | TestContractReferenceGenomeGenesFetchMixedIds |
| `GET /api/genes/{symbol}` and its `/aliases` fail with a 500 ("multiple Entrez gene IDs") for a symbol that has more than one Entrez id, although the request is valid. | GeneService.getGene, GlobalExceptionHandler (GeneWithMultipleEntrezIdsException) | Fixed in go. go answers the first matching gene. The test fixtures have no such symbol. | — |

## Samples, patients and clinical data

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| A patient keyword search lists a patient once for each of its matching samples. | PatientMapper joins samples | Copied. | TestContractPatientsByKeyword |
| The patient keyword search is case-sensitive, and `_` matches any single character. | PatientMapper on ClickHouse | Copied. | TestContractPatientKeywordLike |
| Clinical attribute counts count rows. A patient attribute is counted once for each selected sample of that patient. | ClinicalAttributeMapper.getClinicalAttributeCountsBySampleIds | Copied. | TestContractClinicalAttributeCountsPerSample |
| The clinical table's search is case-sensitive. | ClinicalDataMapper.searchedAttributeData | Copied. | TestContractClinicalDataTablePages |
| The clinical table sorted by a text attribute puts the samples without a value first in ascending order and last in descending order. A NUMBER attribute puts them last either way. | ClinicalDataMapper `sortAttributeData`: the left join fills a missing text value with the empty string, while `toFloat64OrNull` keeps NULL | Copied. | TestContractClinicalDataTableMissingStringValue |
| `POST /api/clinical-data/fetch` without `identifiers` fails with a 500: the controller reads the identifiers of a filter that has none. | ClinicalDataController.fetchClinicalData | Fixed in go. go answers with an empty list. | TestClinicalDataFetchWithoutIdentifiers, known.go |
| The clinical table fails with a 500 when `sortBy` is not an attribute. | StudyViewController clinical table; fixtures | Fixed in go. go answers with the table. | TestClinicalTableUnknownSortAttribute |
| A samples or patients filter with a unique key that is not base64 (`bogus`, `!!!!`) fails with a 500 and Spring's error body. The JDK's strict decoder throws while the request interceptor reads the keys. A key that decodes but has no `:` is skipped. | UniqueKeyExtractor.extractUniqueKeys, Encoder.decodeBase64 | Copied. | TestContractFetchUniqueKeysDecoding, TestAnyUndecodableKey |
| `POST /api/samples/fetch` with `uniqueSampleKeys` that are all skipped (each decodes but has no `:`, or is empty) lists the samples of every study, because the query then has no study filter. `patients/fetch` answers an empty list. | UniqueKeyExtractor.extractUniqueKeys, ClickhouseSampleMapper | Fixed in go. go answers an empty list. | TestContractFetchUniqueKeysDecoding |
| `POST /api/generic_assay_data/fetch` fails with a 500 for a profile id that does not exist, or that is not a generic assay profile such as a mutation profile. The service throws an `IllegalArgumentException` ("Sample IDs for MolecularProfileId ... are null"), also when the other ids are good. | GenericAssayServiceImpl.fetchGenericAssayData | Fixed in go. go skips such ids and answers for the others. | TestContractGenericAssayDataUnknownProfile |
| A sample keyword search with `sortBy` fails with a 500 unless `projection=ID`. The query writes two `ORDER BY` clauses, one for `sortBy` and one for the keyword match, which is a SQL error. | ClickhouseSampleMapper.xml, `sortAndLimit` | Fixed in go. go answers with the matches, the best matches first and then in the order of `sortBy`. | TestContractSamplesKeywordSortByFullProjection |
| `clinical-events-meta` and `survival-data` fail with a 500 when they name more than one patient. A database query calls the method `SqlUtils.combineStudyAndPatientIds`, which does not exist. | ClinicalEventMapper; www and fixtures | Fixed in go. go answers with the data. | corpus `clinical-events-meta`, `survival-data*`; TestContractClinicalEventsMetaRequests, TestContractSurvivalFromEvents |
| `treatments/patient` and `treatments/sample`, asked for studies or samples without treatment data, return the treatments of every study in the portal. For acbc_mskcc_2015 that is 1,445 rows. | TreatmentServiceImpl filters every sample out; TreatmentMapper builds no WHERE for empty lists | Fixed in go. go returns an empty list. | known.go |
| Gene panel data lists a sample once, however often the request names it, for `sampleMolecularIdentifiers` on `gene-panel-data/fetch` and for `sampleIds` on the per-profile fetch. | GenePanelDataMapper (the ids go into a SQL `IN` list) | Copied. | TestContractGenePanelDataDuplicateIdentifiers |
| `treatments/patient` groups the samples of the treated patients by patient id alone. When two of the asked studies share a patient id, such as lung_msk_pdx and lung_pdx_msk_2021, a treatment of the patient in one study also lists the patient's samples in the other, and the patient is counted once. | TreatmentServiceImpl.getAllPatientTreatmentRows (`samplesByPatient`) | Fixed in go. go matches patients and samples by study and patient id. | TestLiveTreatmentsPatientSharedPatientID, known.go |
| Alteration enrichments give a group in which no sample has a gene altered the profiled count of the whole group. Samples whose gene panel lacks the gene count as profiled, so the p-value compares against samples that were never tested for it. For example, MSK-IMPACT samples count as profiled for genes off the panel when compared with whole-exome samples. | AlterationEnrichmentUtil.createAlterationEnrichments | Fixed in go. go counts, for every group and gene, the samples profiled for the gene. | TestContractAlterationEnrichmentsProfiledPerGene, TestEnrichmentPValueChiSquare, known.go |
| The clinical table without `pageSize` returns no samples, though the `total-count` header has the full count. The default page size 0 is meant to mean no paging, but the list is cut at offset plus page size, which is 0. | ClinicalDataServiceImpl, PaginationCalculator.lastIndex | Fixed in go. go returns every sample. | TestContractClinicalTableWithoutPageSize, known.go |
| An alteration enrichment gives a gene p = 0 when no test can be run for it. That happens when fewer than two groups have a sample profiled for the gene, for example a gene on only one of the compared groups' gene panels, or when a group has more altered than profiled cases. p = 0 is the most significant value, so such genes sort to the top. | AlterationEnrichmentScoreUtil.calculateEnrichmentScore (`pValue` starts at 0). The Java release after v7.2.8 leaves the p-value out ([cBioPortal/cbioportal#12440](https://github.com/cBioPortal/cbioportal/pull/12440)). | Fixed in go. go leaves the `pValue` field out, and the frontend shows "-". | TestEnrichmentPValueNoTest, TestContractAlterationEnrichmentsProfiledPerGene, known.go |
| Automatic bins of an age attribute start at 18 when the data reaches below 18 and the range is wide. Java applies this to the ids `AGE`, `AGE_…` and `…_AGE_…`, but not to ids that end with `_AGE`, such as `DIAGNOSIS_AGE` or `CURRENT_AGE`. Its pattern for those has the typo `(.*_AGE&)`. | DataBinHelper.isAgeAttribute. The Java release after v7.2.8 has the pattern `(.*_AGE$)` ([cBioPortal/cbioportal#12418](https://github.com/cBioPortal/cbioportal/pull/12418)). | Fixed in go. go also starts the first bin of an attribute ending with `_AGE` at 18. | TestIsAgeAttribute, TestLinearDataBinsAgeFirstBin, known.go |
| The `/api/legacy/` study view endpoints drop a clinical data filter on an attribute that none of the asked studies has, and answer for every sample. For example, a filter `CANCER_STUDY = glioma_mskcc_2019` on glioma_mskcc_2019 and lgg_tcga_pan_can_atlas_2018 counts the samples of both studies. The newer endpoints apply the filter, so no sample matches. | legacy StudyViewFilterApplier (filters split by the attributes found) | Fixed in go. go applies the filter on both, so no sample matches. An error would break saved study view links when a study loses an attribute. | TestContractClinicalFilterOnMissingAttribute, known.go |

## Molecular data and projections

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| `POST /api/molecular-profiles/{id}/mrna-percentile/fetch` with an empty list (`[]`) or no body answers 400 (`entrezGeneIds size must be between 1 and 10000000`); it never means every gene. | MrnaPercentileController (`@Size(min = 1, max = MAX_PAGE_SIZE)`) | Copied. | TestMrnaPercentileRejectsEmptyGeneList |
| `GET /api/molecular-profiles/{id}/discrete-copy-number` has no gene parameter. An `entrezGeneId` in the address is ignored, and Java answers with the calls of every gene, which for `discreteCopyNumberEventType=ALL` can be gigabytes. | DiscreteCopyNumberController | Added in go. go reads `entrezGeneId` (one Entrez Gene ID, checked like Java's Integer parameters) and answers with that gene's calls, the same as the POST `/fetch` naming it. Without it, go answers with every gene's calls. | TestContractDiscreteCopyNumberGetGeneParam, TestAddedParamsWired, known.go |
| `variant-counts/fetch` can list several rows for one gene and keyword, with different counts. Java reads `mutation_count_by_keyword`, where the importer adds a profile's counts each time it computes them and does not remove the earlier ones. On the public portal this affects `difg_glass_2019` and `pog570_bcgsc_2020`. | VariantCountMapper; cbioportal-core DaoMutation.calculateMutationCountByKeyword | Fixed in go. go counts the profile's mutations and gives one row, the same as Java's newest one. | known.go |
| Generic assay data fails with a 500 for `projection=ID`. | GenericAssayDataController; fixtures | Fixed in go. go answers with the data. | TestGenericAssayDataProjectionID |
| Some endpoints ignore META and return the records without a total count. They are `sample-lists/fetch`, `gene-panels/fetch`, `resource-definitions/fetch`, `structural-variant/fetch`, the generic assay meta endpoints and `mutation-data-counts/fetch`. | their controllers; fixtures | Fixed in go. go returns an empty body with the total count. `treatments/sample-counts/fetch` returns its records, as Java does. | TestContractMetaWhereJavaIgnoresIt, TestContractGenericAssayMetaProjectionMeta, known.go |
| A structural-variant query on `structural-variant/fetch` whose `gene1` or `gene2` has neither an `entrezId` nor a `specialValue` (a `hugoSymbol` alone, or no second gene) fails with a 500. | StructuralVariantMapper `whereStructuralVariantQueries` reads the entrez id or special value of both genes | Fixed in go. go leaves that side unconstrained, as it does for `ANY_GENE`. | TestStructuralVariantQueryOpenGene, known.go |
| `mutations/fetch` with `sampleMolecularIdentifiers`, and `molecular-profiles/{id}/mutations/fetch` with `sampleIds`, return each sample's mutations from every mutation profile of its study, not only from the profile named. For example, asking for `glioma_msk_2018_mutations` also returns the samples' records of `glioma_msk_2018_mutations_uncalled`, and the META total count counts them. | MutationMapper (`whereInMultipleMolecularProfiles` selects the samples, not the profiles) | Fixed in go. go returns the mutations of the profiles named. | TestLiveMutationsUncalledProfile, known.go |
| META on the resource-data and resource-definitions GET endpoints gives a 501 ("not implemented"). | controllers throw UnsupportedOperationException | Copied. | TestOracleResourceMetaNotImplemented |
| `clinical-events` and `resource-data` of a patient, and `resource-data` of a sample, answer 404 for an unknown study, patient or sample ("Study not found: ...", "Patient not found in study ...: ...", "Sample not found in study ...: ..."). The same holds for the study-level `resource-data`, `resource-data-all` and `resource-definitions`, and for `projection=META` of a patient's events. | ClinicalEventServiceImpl, ResourceDataServiceImpl, ResourceDefinitionServiceImpl (`getPatientInStudy`, `getSampleInStudy`, `studyExists`) | Copied. | TestContractUnknownEntityOfEventsAndResources |
| `mutation-counts-by-position/fetch` with an empty list is a 400 ("mutationPositionIdentifiers size must be between 1 and 10000000"). | MutationCountController (`@Size(min = 1)`) | Copied. | TestContractMutationCountsByPositionEmptyList |
| `clinical-attributes/counts/fetch` wants a `sampleListId` or `sampleIdentifiers`, not both and not neither. `namespace-attributes/counts/fetch` wants both `sampleIdentifiers` and `namespaceAttributes`. A body that breaks this, or has an empty `sampleIdentifiers`, is a 400. | ClinicalAttributeCountFilter, NamespaceAttributeCountFilter (`@AssertTrue`, `@Size`) | Copied. | TestContractAttributeCountFilters, TestReadInterceptedFilters |
| `GET /api/studies/{studyId}/resource-definitions/{resourceId}` for a resource definition that does not exist is a 404 "Resource not found: ...", which names only the resource id. | GlobalExceptionHandler (ResourceDefinitionNotFoundException) | Copied. | TestContractResourceDefinitionNotFound || In `mutation-data-counts`, only SUMMARY counts samples as mutated or not mutated. ID counts by mutation type, the same as DETAILED. | ColumnarStoreStudyViewController | Copied. | TestOracleProjectionBehaviour |
| A sample's molecular data come in the order of Java's internal entity ids, not in Entrez id order. | MolecularDataServiceImpl (`genetic_alteration` key order) | Copied. | TestContractMolecularDataGeneticEntityOrder |
| `GET /api/studies/{studyId}/samples/{sampleId}/copy-number-segments` for a sample that does not exist is a 404 "Sample not found in study ...: ...", and for a study that does not exist a 404 "Study not found: ...". This also holds for `projection=META`. | CopyNumberSegmentServiceImpl (`sampleService.getSampleInStudy`) | Copied. | TestContractSegmentsUnknownSample |
| `co-expressions/fetch` needs a body with exactly one of `entrezGeneId` and `genesetId`, exactly one of `sampleListId` and `sampleIds`, and a `sampleIds` list that is not empty. Each broken rule is a 400 with its own message (for example "eitherEntrezGeneIdOrGenesetIdPresent must be true"). An empty `sampleIds` counts as present, so it also breaks the "exactly one" rule when `sampleListId` is given. A body with a property the filter lacks, a `null` body and an empty body give the malformed-payload 400. The profile parameters are checked first, then the body, then `threshold`. When several rules are broken at once, Java reports one of them at random (see Nondeterminism). | CoExpressionFilter (`@AssertTrue`, `@Size`) | Copied. | TestContractCoExpressionBody |
| `mutations` and `mutations/fetch` of a profile that holds no mutations, such as a copy-number or expression profile, answer 404 with "Molecular profile not found". Only mutation profiles (including uncalled ones) are found. A body that is wrong is answered first. | MutationServiceImpl (`validateMolecularProfile`) | Copied. | TestContractProfileTypeMismatch |
| `discrete-copy-number` and `discrete-copy-number/fetch` of a profile that is not a discrete copy-number profile answer 404 with "Molecular profile not found". A mutation profile, an expression profile and a continuous copy-number profile are all not found. A body that is wrong is answered first. | DiscreteCopyNumberServiceImpl (`validateMolecularProfile`) | Copied. | TestContractProfileTypeMismatch |
| A `sampleListId` of another study selects no mutations, no copy-number calls (the default `HOMDEL_AND_AMP` events) and no mutation spectrum, even when the list's sample ids are also samples of the profile's study. Java matches the list to the rows by its internal sample number. Molecular data and the other copy-number events read the list's sample ids instead, so there the same ids do match. | MutationMapper, DiscreteCopyNumberMapper (`sample_list_list`), MolecularDataServiceImpl | Copied. | TestContractSampleListOfAnotherStudy |
| In variant counts, a missing keyword is stored as the text `"null"`, so a search for an empty keyword never matches. A gene and keyword with no mutations get no row. | VariantCountMapper, `mutation_count_by_keyword` | Copied. | TestContractVariantCountsRows, TestOracleVariantCountsOnlyExistingKeywords |
| Generic assay entities are sorted by the number their id starts with, then by text. For example, 17-AAG comes last. | GenericAssayMapper | Copied. | TestContractGenericAssayMeta |
| `generic-assay-meta/fetch` with `searchTerm` keeps the entities whose stable id, NAME or DESCRIPTION contains the term, ignoring case. The term is trimmed first. `%` and `_` in it work as wildcards (`_` is any one character). With `projection=ID` only the stable id is searched, and the wildcards are plain characters. A page's total count counts the matches. The `/api/legacy/` alias ignores `searchTerm`. | GetGenericAssayMetaUseCase, GenericAssayMapper (`ILIKE`) | Copied. | TestGenericAssayMetaSearchTerm, TestGenericAssayMetaSearch |
| Asking for the gene set hierarchy of a profile that is not a GSVA profile gives a 500. | GenesetHierarchyServiceImpl (IllegalArgumentException) | Copied. | TestContractGenesetHierarchyBody |
| A mutation reports the genome build (NCBI build) of whichever study imported that mutation first. Java's importer shares one mutation record across studies. | the importer shares `mutation_event` across studies | Copied on a copy of production's database. go's own importer keeps each study's own build. | — |
| A correlation that cannot be computed is written as `"NaN"`. An empty violin plot's axis runs from `Infinity` to `-Infinity`. | Jackson, ViolinPlotServiceImpl | Copied. | TestOracleNonFiniteDoubles |
| Some lists come in the order of a Java `HashMap`, which looks random but is fixed. These are enrichment groups, generic assay meta properties, treatment rows, mutation spectrum samples and copy-number namespaces. | the services' HashMaps | Copied. go rebuilds the same order (`javaHashMapOrder`). | TestOracleGenericAssayMetaProperties, TestContractTreatmentsSample, TestContractMutationSpectrums, TestOracleProjectionBehaviour |

## Study view and group comparison

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| A request body without `studyViewFilter` gives a 500 (a null pointer error). So does a body missing its bin filters or its gene or attribute list, or no body at all. Clinical counts and bins for a filter that names no studies give the error "SQL exception." | ColumnarStoreStudyViewController and its binners | Copied. | TestContractStudyViewBodyWithoutFilter |
| A filter that names no studies and no samples, but has another filter, searches every study in the portal. For example, `{"clinicalDataFilters":[{"attributeId":"ONCOTREE_CODE","values":[{"value":"OS"}]}]}` to `filtered-samples/fetch` returns the osteosarcoma samples of all studies. This holds for `filtered-samples`, `mutated-genes`, `cna-genes`, the density plot, and the `studyViewFilter` of the count and bin endpoints. A filter with nothing to narrow by selects no samples. | CustomDataFilterUtil.extractInvolvedCancerStudies, ClickhouseStudyViewFilterMapper (no study condition) | Copied. go searches only the studies the user may read. | TestContractStudyViewFilterWithoutStudies, TestWithStudies |
| Some study-view endpoints check the filter first. The filter must have `studyIds` or `sampleIdentifiers`, not both, and the list must not be empty. Otherwise the answer is a 400, such as "eitherSampleIdentifiersOrStudyIdsPresent must be true". The column-store endpoints that check are `sample-lists-counts`, `molecular-profile-sample-counts`, `structuralvariant-genes`, `clinical-event-type-counts`, the violin plots and the treatment counts. The older endpoints always check, and name the filter `interceptedStudyViewFilter` in the message. They are every `/api/legacy/` study-view endpoint, `structuralvariant-counts`, `clinical-data-table` and `treatments/patient` and `treatments/sample`. | `@Valid` StudyViewFilter (`isEitherSampleIdentifiersOrStudyIdsPresent`, `@Size(min = 1)`) | Copied. | TestContractStudyViewFilterValidation, TestReadStudyViewFilter |
| A numerical filter whose bins together cover every number, such as `{"end": 0.75}, {"start": 0.75, "end": 1}, {"start": 1}`, selects the wrong samples. Without NA it also selects the samples that have no number (NA). With NA also selected it selects only the NA samples. For example, CT_SIZE on luad_mskcc_2020 gives 604 samples instead of 600, and with NA gives 4 instead of 604. Java's own `/api/legacy/` endpoints give 600 and 604. The same happens to a later genomic or generic assay data filter, even one with no bins: once an earlier filter in the list has a numerical bin, every later filter gets an empty range. A later filter of only NA then selects every sample with data. For example, a TP53 expression filter with two bins, followed by a MYC filter of only NA, gives 78 samples for `acc_tcga` instead of 0. | DataFilterUtil.mergeDataFilters keeps its `hasNumericalValue` flag from one filter to the next, and joins the bins into one range with neither start nor end. The mapper's applyNumericalDataFilter then adds no condition, and StudyViewFilterContext.isCategoricalClinicalDataFilter, seeing that empty range first, takes the filter as categorical when its last value is NA. | Fixed in go. go keeps such a filter's bins, so it selects the samples in the bins, and NA when NA is selected, as the legacy endpoints do. | TestContractFilterClinicalNumericWholeRange, TestMergeDataFilters, known.go |
| A filter value can be a bare string: `"values": ["OS"]` means `"values": [{"value": "OS"}]`. | DataFilterValue(String) constructor, used by Jackson | Copied. | TestDataFilterValueBareString |
| A clinical, genomic or generic assay data filter with no values, or with an empty list of values, selects nothing in its own right: the filter is dropped, and every sample passes. | StudyViewFilterFactory drops these filters | Copied. | TestContractFilterEmptyValuesAddNoCondition |
| A generic assay data filter on a profile type that none of the studies has adds no condition, so every sample passes. | CategorizedGenericAssayDataCountFilter keeps only the filters whose profile type belongs to a profile of the studies | Copied. | TestContractFilterGenericAssayUnknownProfileType |
| The `/api/legacy/` gene tables (`mutated-genes`, `cna-genes`, `structuralvariant-genes`) have no `numberOfAlteredCasesOnPanel`, and their `matchingGenePanelIds` lists only real gene panels. A whole-exome study lists none, where the column-store tables list `WES`. | legacy ProfiledCasesCounter | Copied. | TestLegacyGeneCounts |
| `negateFilters` is accepted and then ignored. | ColumnarStoreStudyViewController.fetchFilteredSamples | Copied. | TestContractFilteredSamplesNegateFiltersIgnored |
| `genomic-data-counts` reports one NA ("not available") count, attached to one gene. It equals the filtered samples minus that gene's counts. | ClickhouseGenomicDataMapper.getCNACounts | Copied. go attaches it to the first gene. Java picks a gene at random (see [Nondeterminism](#nondeterminism)). | TestContractGenomicDataCountsNA |
| `generic-assay-data-counts` with entity filters adds an NA row, even when its count is 0. | getGenericAssayDataCounts | Copied. | TestContractGenericAssayDataCounts |
| `mutation-data-counts` with sample ids lists "Not Mutated" and "Not Profiled" as their own items, even when they are empty. | StudyViewColumnarServiceUtil | Copied. | TestContractMutationDataCountsWithSampleIDs |
| `mutation-data-counts` with `projection=DETAILED` and `includeSampleIds=true` and a study view filter: the "Not Profiled" item. | ClickhouseGenomicDataMapper.getMutationCountsByType (the `all_samples` list is not filtered); cBioPortal/cbioportal#12543 | Fixed in go. Java lists every sample of the studies that has no mutation profile for the gene, also samples the filter left out, so the count can be far above the filtered cohort. go counts only the filtered samples, as `projection=SUMMARY` does. | TestContractMutationDataCountsNotProfiledFiltered, known.go |
| `mutation-data-counts` without `genomicDataFilters` counts every mutated gene by mutation type (DETAILED and ID). SUMMARY returns an empty list. | ClickhouseGenomicDataMapper.getMutationCountsByType (an empty gene condition) | Copied. | TestContractMutationDataCountsWithoutFilters |
| Clinical enrichments decide whether a value is a number with Java's `NumberUtils.isCreatable`. A whole number with a leading zero counts only if it is a valid octal number: `07` counts, `08` does not. | ClinicalDataEnrichmentUtil | Copied. | TestDecimalCreatable |
| `clinical-data-counts` and `clinical-data-bin-counts` count an attribute that some selected studies store per patient and others per sample (a conflicting attribute) over every sample of the selected patients. Samples outside the selection are counted too, and the NA count shrinks by as many. | ClickhouseClinicalDataMapper (`getClinicalDataCountsQueryByStudyViewFilter`, isConflicting: filtered by patient, joined to all of the patient's samples); reported as [cBioPortal/cbioportal#12509](https://github.com/cBioPortal/cbioportal/issues/12509) | Fixed in go. go counts each selected sample once: its own value, or its patient's. | TestMixedLevelAttributes, known.go |
| `/api/not-ready-yet/clinical-data-enrichments/fetch` counts a text attribute that some of the groups' studies store per patient and others per sample once for each of the patient's samples in the group, also when the value is stored per sample. A patient with three samples in the group adds each sample's value three times, so the chi-squared score is too high. | ClickhouseClinicalDataMapper (`getClinicalDataCountsForEnrichments`, isConflicting: clinical_data_derived joined to sample_derived by patient); the same mistake as [cBioPortal/cbioportal#12509](https://github.com/cBioPortal/cbioportal/issues/12509) | Fixed in go. go counts each sample's own value, or its patient's value once per sample of the group. | TestMixedLevelAttributes, known.go (no fixture study stores an attribute at both levels) |
| `clinical-data-counts` and `clinical-data-bin-counts` fail with a 500 ("SQL exception") when none of the requested attributes exists in the selected studies. With at least one existing attribute, the unknown ones are left out. | ClickhouseClinicalDataMapper (an empty attribute list in the query) | Fixed in go. go answers 200 with an empty list. | TestContractClinicalCountsOnlyUnknownAttributes |
| `/api/not-ready-yet/custom-data-bin-counts/fetch` fails with a 500 when an attribute is not a saved custom chart and is not a clinical attribute either. Java looks the ids up as custom charts; when none is found it bins them as clinical attributes, and that query fails as it does for `clinical-data-bin-counts`. | BasicDataBinner.getDataBins (the second `ClinicalDataBinCountFilter` case) | Fixed in go. go answers 200 with an empty list. | TestContractCustomDataBinCountsUnknownAttribute |
| `/api/not-ready-yet/custom-data-bin-counts/fetch` bins ids that are not saved custom charts as clinical attributes, so a clinical attribute such as `OS_MONTHS` gets its clinical bins. If at least one id is a custom chart, only the custom charts are binned. The plain `/api/custom-data-bin-counts/fetch` path does not do this. | BasicDataBinner.getDataBins (the second `ClinicalDataBinCountFilter` case) | Copied. | TestContractCustomDataBinCountsFallBackToClinical |
| The study view endpoints answer 400 ("There is an error in the JSON format of the request payload") when the body has a property that its Java class does not have. Most classes are strict: the request root (`clinical-data-counts`, the bin counts, `genomic-data-counts`, `generic-assay-data-counts`), a clinical, genomic, generic assay or custom data filter, a filter value, a sample identifier, a gene filter, a structural variant filter and its gene queries, the treatment filters, a bin filter for genes or assay entities and the bins generator config. A few classes ignore unknown properties: the study view filter itself, the alteration filter, a gene filter query, the mutation data filter and the clinical data bin filter. This holds for the column-store endpoints under `/api/` and `/api/not-ready-yet/`. Where Java reads the body in its interceptor, the `/api/legacy/` aliases and the custom data bin counts at `/api/custom-data-bin-counts/fetch`, the same bodies get an empty 200 instead. | Spring's Jackson mapper; `@JsonIgnoreProperties(ignoreUnknown = true)` on the tolerant classes | Copied. | TestContractStudyViewUnknownProperties |
| The bin counts endpoints (`clinical-data-bin-counts`, `genomic-data-bin-counts`, `generic-assay-data-bin-counts`, `custom-data-bin-counts`) answer 400 for a `dataBinMethod` that is not exactly `STATIC` or `DYNAMIC`: "Request parameter type mismatch: java.lang.IllegalArgumentException: No enum constant org.cbioportal.legacy.web.parameter.DataBinMethod.static". The parameter is checked before the body. A `binMethod` in a bin filter must be one of `MEDIAN`, `QUARTILE`, `CUSTOM` or `GENERATE`, with the same case (spaces around it are ignored, and a whole number reads as the position in that list), or the answer is the 400 "There is an error in the JSON format of the request payload". | Spring's enum conversion; Jackson's enum reader (`DataBinMethod`, `DataBinFilter.BinMethod`) | Copied. | TestContractBinMethodEnums |
| The bin counts endpoints bin dynamically when `dataBinMethod` is missing or empty, as if it were `DYNAMIC`. | ColumnarStoreStudyViewController (`@RequestParam(defaultValue = "DYNAMIC")`) | Copied. | TestContractBinMethodDefaultsToDynamic |
| A bin filter with a value of the wrong type is a 400 with the message "There is an error in the JSON format of the request payload": `customBins` that is not a list of numbers (`"20"`, `[true]`, objects), a `start`, `end`, `binSize` or `anchorValue` that is not a number or numeric text (`"x"`, `true`, a list), or a `disableLogScale` that is not a boolean. Numeric text such as `"30"` and an empty text read as a number or as absent, as Jackson reads them. This holds for the three bin counts endpoints. | Jackson's BigDecimal and Boolean readers (`DataBinFilter`, `BinsGeneratorConfig`) | Copied. | TestContractBinOptionTypes |
| `clinical-data-bin-counts` gives too large an NA count when the filtered samples have no value for an attribute that several selected studies define. Java adds an NA count for each of those studies and then sums them, so the NA count is the number of samples times the number of studies. | GetClinicalDataCountsUseCase (`addClinicalDataCountsForMissingAttributes`) | Fixed in go. go counts each sample once. | known.go |
| `clinical-data-enrichments` describes an attribute that several studies define with one study's metadata: the study imported last (the highest internal study id). Java keeps the last of `clinical_attribute_meta`'s rows, which are sorted by attribute, then internal study id. | FetchClinicalDataEnrichmentsUseCase | Copied. | TestContractClinicalDataEnrichmentsAttributeStudy |
| `genomic-data-bin-counts` with two profiles puts every gene in the first filter's profile type and adds one NA bin. | GetGenomicDataBinCountsUseCase; www | Fixed in go. go puts each gene in its own profile. | corpus `genomic-data-bin-counts-two-profiles` |
| `genomic-data-bin-counts` and `generic-assay-data-bin-counts` add one NA bin for the whole request. It goes to whichever gene or entity ClickHouse lists first, so the others get no NA bin. | StudyViewMapper (`getGenomicDataBinCounts`, `getGenericAssayDataBinCounts`) | Fixed in go. go gives each gene or entity its own NA bin. | TestBinCountsNAPerGene, known.go |
| Structural variant pair counts add gene2's panels to gene1's panel list, which later pairs share. So later pairs report extra panels and more profiled cases. | ProfiledCasesCounter.getGenePanelsForAlterationCount | Fixed in go. go reports each pair's own panels. | corpus `sv-counts-msk`, known.go |
| A numeric filter on a patient-level generic assay profile is ignored. | column-store study-view filter; fixtures | Fixed in go. go filters by patient. | TestPatientLevelGenericAssayNumericFilter |
| Categorical enrichments of a patient-level profile give a 500. | GenericAssayEnrichmentController; fixtures | Fixed in go. go answers with the enrichment. | TestContractGenericAssayCategoricalEnrichmentPatientLevelHLA |
| `survival-data/fetch` and `clinical-events-meta/fetch` with an empty `patientIdentifiers` list give a 400 ("interceptedSurvivalRequest size must be between 1 and 10000000", or the same with "interceptedClinicalEventAttributeRequest"). A survival request without an `attributeIdPrefix`, or with a `null` one, gives a 400 "interceptedSurvivalRequest must not be null". An empty prefix is allowed. When several rules are broken at once, Java reports one at random. | SurvivalRequest, ClinicalEventAttributeRequest (`@Size`, `@NotNull`) | Copied. | TestContractSurvivalRequestValidation |
| `clinical-data-enrichments` with fewer than two groups gives a 400: "interceptedGroupFilter size must be between 2 and 2147483647", or "groups size must be between 2 and 2147483647" on the column-store address `/api/not-ready-yet/`. When a group also has no samples, the two controllers disagree on which problem comes first. The legacy one reports the empty group, the column-store one the group count. | GroupFilter (`@Size(min = 2)` on its groups) | Copied. | TestContractClinicalDataEnrichmentsGroupCount |
| The `enrichmentType` parameter of `expression-enrichments`, `generic-assay-enrichments` and `alteration-enrichments` must be exactly `SAMPLE` or `PATIENT` (spaces around it are trimmed, and a blank value means `SAMPLE`). Any other value, including `sample` in lower case, gives a 400 type mismatch that names the value. Spring converts the parameter before it checks the body, so on `alteration-enrichments` the 400 also hides an unreadable or empty body. | Spring's enum conversion (EnrichmentType) | Copied. | TestContractEnrichmentTypeEnum |
| `expression-enrichments` and `generic-assay-enrichments` with an empty group list answer 404 with the empty object `{}`, because Java takes the first profile id of an empty set. `alteration-enrichments` with an empty `molecularProfileCasesGroupFilter` gives a 400 ("molecularProfileCasesGroupFilter size must be between 1 and 10000000"). | ExpressionEnrichmentController (NoSuchElementException), MolecularProfileCasesGroupAndAlterationTypeFilter | Copied. | TestContractEnrichmentsZeroGroups |
| Namespace attributes are read from one record per table and study, picked at random. | NamespaceMapper | Fixed in go. go reads every record. | TestContractNamespaceAttributes |
| A generic assay selection filter, such as `1q_status` = `Gain` of the `armlevel_cna` profile, is dropped on `clinical-data-table/fetch` and the `/api/legacy/` study view endpoints, so they answer for every sample the other filters keep. For `brca_tcga_pan_can_atlas_2018`, `1q_status` = `Loss` with a MYC mutation filter gives 3 samples, as the mutation filter alone does, instead of none. The newer endpoints, such as `clinical-data-counts/fetch`, apply it. | StudyViewFilterApplier (it has no step for `genericAssaySelectionFilters`) | Fixed in go. go applies the filter on every endpoint. | TestContractGenericAssaySelectionFilter, known.go |
| A gene filter whose query lists two or more alterations, such as `AMP` and `HOMDEL`, selects the samples with the first alteration in that gene, and also the samples with any later alteration in any gene. For `acc_tcga`, TP53 with `["AMP", "HOMDEL"]` gives 76 samples instead of 1. | ClickhouseStudyViewFilterMapper (`sampleUniqueIdsFromStudyViewFilter`, the gene filter): it writes `gene = X AND (cna = a) OR (cna = b)`, and AND binds tighter than OR | Fixed in go. go requires the gene for every alteration. | TestContractFilterGeneSeveralAlterations, known.go |
| An alteration filter that selects none of the driver options (`includeDriver`, `includeVUS` and `includeUnknownOncogenicity` all false), or none of the tiers (every tier off and `includeUnknownTier` false), is skipped for mutated genes, CNA genes and alteration enrichments unless another option is partly selected. The request then answers every row, while turning off only two of the three options filters. For `acc_tcga_pan_can_atlas_2018`, no driver, no VUS and no unknown oncogenicity in alteration enrichments of a few samples gives 3782 genes in Java and none in go. | AlterationFilterHelper (`shouldApplyMutationAlterationFilter`, `shouldApplyCnaAlterationFilter`), ClickhouseAlterationFilterMapper | Fixed in go. go always applies the flags. | TestTierClause, TestContractAlterationFilterTiers, known.go |
| In alteration enrichments, a mutation status option turned off (`includeUnknownStatus`, or `includeSomatic` with `includeGermline`) also removes copy-number events, because the mutation filter runs over every row and copy-number rows carry the status `NA`. With `includeUnknownStatus` false, Java finds no copy-number gene; go finds the same 11789 genes as without the flag. | ClickhouseAlterationMapper (`getAlterationCountByGeneGiven`), `whereMutationStatus` | Fixed in go. go applies the status only to mutation and structural variant rows. | known.go |
| An empty `tiersBooleanMap` with `includeUnknownTier` false means all tiers but no unknown tier. Java renders an empty condition, so it filters nothing and rows without a tier stay. | BaseAlterationFilter (`setTiersBooleanMap`), `whereIncludeTiers` | Fixed in go. go keeps only the rows that have a tier. | TestTierClause, known.go |
| A numerical clinical data filter that selects a range together with NA, such as `[{"start": 1, "end": 3}, {"value": "NA"}]`, fails with a 500 ("SQL exception"). | ClickhouseStudyViewFilterMapper (`numericalClinicalDataCountFilter`) | Fixed in go. go answers with the samples in the range and the samples without a number. | TestContractFilterClinicalNumericRangeAndNA |
| A case list filter matches the list name with `LIKE`, so an underscore in the name stands for any character. The name `a_l` selects the samples of `acc_tcga_all`. | ClickhouseStudyViewFilterMapper (`sl.stable_id LIKE concat('%_', list)`) | Fixed in go. go matches the name literally: a list id must end with `_` and the name. | TestContractFilterCaseListNameIsLiteral |

## Sessions and export

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| Adding or removing a user on a session that does not exist gives a 500. | SessionServiceController | Copied. | TestVirtualStudyAuthorized |
| When a study export fails, Java breaks the zip file on purpose by adding `ERROR: <error message>` to the end. | ZipOutputStreamWriterService.fail | Copied in part. go also breaks the zip, but writes `ERROR: study export failed` and puts the message in the server log. | — |
| The groups in `meta_study.txt` are upper-cased and come in a `HashSet`'s order. | cbioportal-core | Copied. | TestJavaGroups |

## Importer

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| `clinical_data_derived` gets a row for every attribute and every sample or patient, and keeps the empty values. | the derived-table script (`clickhouse.sql`) | Fixed in go. go stores only real values. A copy of production's database drops the empty values too. The API answers the same. | — |
| cBioPortal's production import loads every file whose name starts with `data_mutations` into the study's mutation profile, whatever the meta file's `data_filename` says. It skips `data_mutations_uncalled*` (a profile of its own) and files ending in `_normals.txt`. So a mutation file split into `data_mutations.txt`, `data_mutations_1.txt` and so on loads whole, and a `data_mutations_germline.txt` loads too. cbioportal-core on its own loads only the named file. | knowledgesystems/pipelines `ImporterImpl` | Copied from production's import with `--production-rules` (the hub and PR previews). Without it, go loads only the named file, as cbioportal-core does. | TestScanLoadsSplitMutationFiles, TestLiveSplitMutationFiles |
| When a study's sample file has `ONCOTREE_CODE` but no `CANCER_TYPE` or `CANCER_TYPE_DETAILED`, cBioPortal's production import adds the missing column: the code's OncoTree main type (`CHOL` gives Hepatobiliary Cancer) or name (Cholangiocarcinoma). Values already in a file are kept. An empty or unknown code gives NA, which is not stored. The attributes are named Cancer Type and Cancer Type Detailed, with priority 1. cbioportal-core on its own adds nothing. | knowledgesystems/pipelines `ImporterImpl.convertCancerTypesFromOncotree` | Copied from production's import with `--production-rules` (the hub and PR previews). Without it, go adds nothing, as cbioportal-core does. go uses a copy of OncoTree's latest stable release (`make oncotree` refreshes it), where production asks OncoTree at import time. | TestLiveCancerTypesFromOncotree |
| A file counts as a meta file when `_meta_` appears anywhere in its name. So ascn's `*_meta_cna_hg19_seg.txt` is imported. | cbioportal-core | Copied. | TestOracleMetaFileNamePattern |
| `MUTATION_COUNT` skips samples that are profiled only through the `_sequenced` case list. | cbioportal-core (`sample_profile`) | Copied. | TestOracleMutationCountSkipsCaseListOnlySamples |
| Chromosome X in a mutation file is stored and served as 23. | DaoGeneOptimized.normalizeChr | Copied. | TestOracleMutationChromosomeNormalized |
| Empty text fields of a structural variant become `"NA"`, and empty number fields become -1. | StructuralVariantUtil | Copied. | TestContractStructuralVariantImportDefaults |
| Timeline event data are keyed by the column header exactly as written, such as `Treatment_TYPE` or `ICD DESCRIPTION`. When a header appears twice, the last non-empty cell wins. | ImportTimelineData (`HashMap` per event) | Copied. The clinical-events endpoints and the study export use the same keys, so an exported timeline file has the original headers. Studies staged by an older go importer did not record headers, so go uses the upper-cased column name for them. | golden `staged/clinical_event_data_derived`, TestLiveTimelineHeaders |
| A study that sets `add_global_case_list: true` and also has a `<study>_all` case list of its own in its `case_lists` directory stops the import: the stable id is already taken. Older versions of the importer warned and kept the study's own list. | AddCaseList | Fixed in go. go keeps the study's own list, with its name and category, and adds no second copy. | TestLiveGlobalCaseListKeepsStudysOwn |
| A copy-number segment whose start is not below its end (a single-base segment) is skipped with a warning. | ImportCopyNumberSegmentData | Fixed in go. go keeps it. | import benchmark row counts |
| Timeline rows for a patient not in the study, or with more fields than the header, are dropped. | ImportTimelineData | Fixed in go. go keeps them. | — |
| A protein file keyed by `Composite.Element.REF` (an RPPA file, with values like `AKT1 AKT2 AKT3\|Akt_pS473`) is stored once for each gene named before the `\|`. When the antibody after the `\|` names a phosphorylation site such as `pS473`, the line is stored under a phosphoprotein gene such as `AKT1_PS473` instead. The importer adds that gene to the gene table when it is missing, with the next unused negative Entrez id. A line is skipped when it repeats an earlier line's antibody. | ImportTabDelimData (`parseRPPAGenes`) | Copied. The negative ids follow the order in which studies add phosphoproteins, so they can differ from production's ids for the same gene. | golden `staged/gene_key_map`, `staged_ref/gene` |
| An empty `Center`, `Mutation_Status` or `Validation_Status` in a mutation file is stored as the text `NA`, not left empty. The study view's filter for an unknown mutation status looks for `NA`. | MafUtil (`getPartString`) | Copied. | golden `staged/mutation` |
| A mutation listed more than once for the same sample (for example once per sequencing center) is stored once. The importer keeps the record with a blood normal, else the validated one, else the germline or somatic one, and joins the centers with `;`. | ImportExtendedMutationData (`mergeMutationData`) | Copied. | golden `staged/mutation_merge` |
| `MUTATION_COUNT` is computed while the mutation file loads. A sample that only a gene panel matrix adds to the mutation profile gets no count at all, not 0. | DaoMutation (`createMutationCountClinicalData`) | Copied. | golden `staged/clinical_sample_computed` |

## Nondeterminism

"Nondeterministic" means Java can give different answers to the same
request. Usually it lets the database return rows in any order. go cannot
copy an answer that changes, so these entries are "can't match". This is
not a bug in either server. When a request does not ask for a sort order,
any order is a correct answer.

The parity tool (paritydiff) handles them so they do not show up as
failures. It can compare lists without caring about order (`unordered`),
sort rows that tie (`ties=`), skip a field (`ignore=`), or mark a known
difference (`known=`). The nightly parity job sends each request to Java
twice. When Java's two answers differ, the job reports the request as
"Java nondeterministic" instead of as a go failure.

| Behaviour | Java source | go | Pinned |
|---|---|---|---|
| Sample and patient pages without `sortBy` or `keyword` have no sort order. Production can return different pages for the same request. | ClickhouseSampleMapper, PatientMapper | Can't match. go uses import order. | known.go |
| Clinical table pages without `sortBy` have no sort order. | getVisibleSampleInternalIdsForClinicalTable | Can't match. | known.go |
| Rows that tie at a page boundary can fall on either page. This happens with clinical table sort values, a study's clinical data by internal id, a profile's mutations by profile, sample and gene, a sample id used in several studies, and resource data by resource id. | ClinicalDataMapper, MutationMapper, ClickhouseSampleMapper, ResourceDataMapper | Can't match. | known.go; corpus `clinical-data-*`, `resource-data-study-all` |
| Profile-type and case-list-type labels use whichever name the database returns first. | mergeCaseListCounts, profile sample counts | Can't match. | known.go (`ignore=label`) |
| Rows from database grouping or joining come in any order (study-view counts, gene panel data). Rows that tie in a sort can swap. | ClickHouse | Can't match. | corpus `unordered` / `ties=`; fixtures (about 180 requests) |
| The single NA count or bin of a request for several genes or entities goes to a gene or entity picked at random. | ClickhouseGenomicDataMapper, generic assay counts and bins | Can't match. | corpus `genomic-data-counts-two-genes`, `generic-assay-*-two` |
| Expression and generic assay enrichments of three or more groups: Java's ANOVA subtracts nearly equal sums, so when the groups barely differ, the order in which it adds the values moves the p-value in about the 9th digit. go uses the same formula, but adds the values in another order, so a few p-values differ there. | commons-math OneWayAnova; ExpressionEnrichmentUtil | Can't match. go's p-values agree to about 6 digits. | known.go (`reltol=pValue`) |
| The clinical table's `byUniqueSampleKey` map is filled in the order the database returns rows. | StudyViewController | Can't match. | TestOracleFieldOrder (skips this field) |
| When a request breaks several validation rules at once, Java reports one of them at random. | Hibernate Validator | Can't match. go always reports the same one. | TestContractFilterValidation (one broken rule only) |
| A study's `groups` come in a `HashSet`'s order, which depends on the import. | cbioportal-core | Can't match on go's own import. A copy of production's database keeps production's order. | fixtures |
