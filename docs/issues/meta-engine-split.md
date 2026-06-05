# $meta source-backed metadata — loud-unimplemented

Lands: when moncko models the query-execution metadata sources ($text / $search / $vectorSearch /
$geoNear / sortKey / recordId) and the remaining SBE-vs-classic unavailable-metadata split

## What $meta is

`{$meta: "<type>"}` (ExpressionMeta, expression.cpp) reads a per-document metadata field that pipeline
stages or query execution attach to a document — it has no operand of its own, only a string naming one
of 16 metadata types (document_metadata_fields.cpp `kMetaNameToMetaType`). Each evaluates
`root.metadata().get<type>()`, returning the value if the metadata is present or **missing** if not.

## Implemented matchable subset

11 of the 16 types are individually matchable with moncko's single engine and are implemented directly:

- The 9 no-source metadata names (`vectorSearchScore`, `indexKey`, `randVal`, `searchHighlights`,
  `searchScore`, `searchScoreDetails`, `searchSequenceToken`, `timeseriesBucketMinTime`,
  `timeseriesBucketMaxTime`) evaluate to **missing**, matching both engines when no upstream source has
  attached metadata.
- `score`/`scoreDetails` reject at parse with `FailedToParse` (9), matching stock MongoDB 8.0.23 where
  `featureFlagRankFusionFull` defaults off.
- Non-string arguments and unknown names follow MongoDB's parser errors (17307 / 17308).

This partial is intentionally source-free: moncko does not synthesize query-execution metadata.

## Remaining blocker — the engine split

The behaviour for an *unavailable* metadata field is **not the same across mongod's two execution
engines**, which is the fatal problem for moncko's single engine. Probed against the pinned oracle
(mongo:8.0.23), projecting `{$project: {r: {$meta: T}}}` (SBE) vs. evaluating the same in a classic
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
`TestDiffAggregateSwitchNoDefaultCodes`; the remaining `$meta` blocker is the unavailable-field behavior
and metadata values for the 5 source-backed names.

## Remaining blocker — unmodeled metadata sources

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

The 5 blocked types (`textScore`, `geoNearDistance`, `geoNearPoint`, `sortKey`, `recordId`) carry the
engine split and the unmodeled-metadata problem, so moncko keeps them loud-failed and curated out of the
differential until their source feature exists.

## Handling

`$meta` is an expression operator for the matchable subset above. Source-backed names parse to loud
`Unimplemented` (code 115, the recognized-but-unimplemented marker), never a guessed missing/value. No
differential exercises the 5 blocked names because the oracle would error 40218 / return a
sortKey/recordId value where moncko deliberately returns 115.

## Resolution

Implement the source-feature-backed types as those features land ($sort sortKey metadata,
`$text`/`$search`/`$geoNear`, storage record ids). On completion add the differential for those names and
delete this issue.
