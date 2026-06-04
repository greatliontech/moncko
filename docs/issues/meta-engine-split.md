# $meta — loud-unimplemented (SBE-vs-classic engine split + unmodeled query metadata)

Lands: when moncko models mongod's SBE-vs-classic engine split (likely never) AND the query-execution
metadata sources ($text / $search / $vectorSearch / $geoNear / sortKey / recordId) are implemented

## What $meta is

`{$meta: "<type>"}` (ExpressionMeta, expression.cpp) reads a per-document metadata field that pipeline
stages or query execution attach to a document — it has no operand of its own, only a string naming one
of 16 metadata types (document_metadata_fields.cpp `kMetaNameToMetaType`). Each evaluates
`root.metadata().get<type>()`, returning the value if the metadata is present or **missing** if not.

## Why it is not implemented — the engine split

The behaviour for an *unavailable* metadata field is **not the same across mongod's two execution
engines**, which is the fatal problem for moncko's single engine. Probed against the pinned oracle
(mongo:8.0), projecting `{$project: {r: {$meta: T}}}` (SBE) vs. evaluating the same in a classic
`{$expr: …}` (find/$match) gives, for the *same* `{$meta: T}`:

| type(s) | SBE (`$project`) | classic (`$expr`) |
|---|---|---|
| `textScore`, `geoNearDistance`, `geoNearPoint` | **error 40218** (metadata not available) | ok → **missing** |
| `sortKey` | **error 2** (BadValue) with no `$sort`; the sort-key value **after** a `$sort` | ok → missing |
| `recordId` | the storage **record id** (a `$numberLong`) with no `$sort`; **missing** after a `$sort` | ok → missing |
| `score`, `scoreDetails` | **error 9** (FailedToParse: `featureFlagRankFusionFull` off) | error 9 |
| `vectorSearchScore`, `indexKey`, `randVal`, `searchHighlights`, `searchScore`, `searchScoreDetails`, `searchSequenceToken`, `timeseriesBucketMinTime`, `timeseriesBucketMaxTime` | missing | missing |
| `<bad name>` | error 17308 | error 17308 |
| non-string argument | error 17307 | error 17307 |

A single engine cannot reproduce both the SBE eval-time error (40218 / BadValue) **and** classic's
silent-missing for `textScore`/`geoNear*`/`sortKey`. The narrower observable engine splits that do not
require metadata sources are modeled directly and pinned by `TestDiffCountDocumentsSBEMissingMinKey` and
`TestDiffAggregateSwitchNoDefaultCodes`; `$meta` remains deferred because its unavailable-field errors
and metadata values depend on per-document query-execution metadata moncko does not carry.

## Why it is not implemented — unmodeled metadata sources

Even setting the engine split aside, the values themselves come from features moncko does not model:

- `textScore` ← `$text` full-text search; `searchScore`/`searchHighlights`/`searchScoreDetails`/
  `searchSequenceToken` ← Atlas `$search`; `vectorSearchScore` ← `$vectorSearch`.
- `geoNearDistance`/`geoNearPoint` ← `$geoNear`.
- `score`/`scoreDetails` ← hybrid scoring (`$score`/rank-fusion), gated behind
  `featureFlagRankFusionFull` (off on stock 8.0 → FailedToParse).
- `sortKey` ← `$sort` metadata propagation; `recordId` ← storage-engine record ids;
  `indexKey` ← index-scan key metadata; `timeseriesBucket{Min,Max}Time` ← time-series unpacking.

`recordId` in particular exposes a storage-engine internal (a per-scan record id) that has no faithful
analogue in moncko's in-memory store.

## The matchable subset (for a future partial)

11 of the 16 types *are* individually matchable with a single engine, if a partial is ever wanted:

- The 9 always-missing types (`vectorSearchScore`, `indexKey`, `randVal`, `searchHighlights`,
  `searchScore`, `searchScoreDetails`, `searchSequenceToken`, `timeseriesBucketMinTime`,
  `timeseriesBucketMaxTime`) → moncko returns missing, matching both engines.
- `score`/`scoreDetails` → reject at parse with FailedToParse (9), matching the FF-off oracle (this is
  FCV/feature-flag-dependent, so it is pinned to the stock-8.0 default).

The 5 blocked types (`textScore`, `geoNearDistance`, `geoNearPoint`, `sortKey`, `recordId`) carry the
engine split and the unmodeled-metadata problem and would have to stay loud-failed and curated out of
the differential. Because the value of a partial $meta is marginal (these metas are meaningful only in
their source-feature context, which moncko lacks) and the parse-success-then-loud-fail shape would
itself diverge from the oracle for the 5 blocked types, $meta is deferred **whole** rather than shipped
as a fragile partial.

## Handling (until/unless this lands)

`$meta` stays in `unimplementedExprOps` (operators.go) → it parses/evaluates to a loud `Unimplemented`
(code 115, the recognized-but-unimplemented marker), never a wrong result. No differential exercises it
(the oracle would error 40218 / return a sortKey/recordId value where moncko returns 115 — the
deliberate unimplemented-loud state, not a silent divergence).

## Resolution

If/when moncko models the SBE-vs-classic engine split, implement the always-missing subset and the
FF-gated parse rejects first (the matchable 11), then the source-feature-backed types as those features
land ($sort sortKey metadata, $text/$search/$geoNear, storage record ids). On completion remove `meta`
from `unimplementedExprOps`, add the differential, and delete this issue.
