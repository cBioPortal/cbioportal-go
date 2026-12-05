# The rewrite

cbioportal-go replaces cBioPortal's Java backend (the REST API and the
importer). These pages explain how the rewrite was done, how closely go
matches Java, where go fixes Java's bugs, and how the two compare in speed
and cost. Once go has replaced Java, these pages are a record of how the
switch was made.

The tools themselves are in the [rewrite/](../../rewrite/) folder.

| Page | What it covers |
|---|---|
| [Method](method.md) | How the rewrite was built and checked against Java. |
| [Parity with Java](parity.md) | The tools that compare go's answers with Java's, including the nightly job. |
| [Java-schema copy](java-schema.md) | Writing a go import in Java's database schema, so Java cBioPortal can serve it. |
| [Java quirks](java-quirks.md) | Odd or buggy Java behaviour: what go copies, what it fixes, and what it cannot match. |
| [API coverage](api-coverage.md) | Every Java endpoint, whether go serves it, and which tests cover it. |
| [Benchmark](benchmark.md) | Speed, memory and cost of go compared with Java, for both the API and the importer. |

## Before switching api.cbioportal.org to go

- **Nightly parity.** The nightly job must report no unexplained difference
  for seven nights in a row. Its results are in the GitHub issue labelled
  `parity`.
- **Paging and sorting.** go honours every paging and sorting parameter an
  endpoint accepts, including where Java ignores it. The fixes are listed in
  [Java quirks](java-quirks.md#what-go-fixes). This is done. Endpoints that
  take no paging parameters still return whole lists.
