# Pipeline updates over duplicate-field-name documents

Lands: when duplicate-field-name update fidelity is required — would need porting mongod's mutablebson update-apply path; likely never (duplicate field names are MongoDB-undefined)

## Context

`internal/command/updatepipeline.go` + `internal/update/update.go` implement pipeline-style updates
(the `[{$set: …}, …]` array form of `u`): the matched / upsert-seed document is run through the six
allowed `SingleDocumentTransformation` stages, chained as `value.Document`s, and replaced by the single
output document. The `nModified` / noop rule ports `ObjectReplaceExecutor` (object_replace_executor.cpp),
the `_id` reconciliation matches `transformedDoc.hasField`, and an output whose oplog v2 delta would
record a field name twice is rejected with `7693400` (the SERVER-76934 fix). `TestDiffUpdatePipeline*`
verifies all of this byte/outcome-exact against the mongo r8.0.23 oracle.

The differential corpus is the DISTINCT-key `genReshapeDoc` (no duplicate field names), matching the
reshape differential's existing convention (`genReshapeValue` — a reshape over a document with duplicate
field names is MongoDB-undefined; duplicate field names are unsupported). Over distinct-key inputs the
feature is fully faithful.

## Deferred

A pipeline update whose **input** (stored) document contains a duplicate field name at some level is
not validated against the oracle, and moncko does not match mongod there. moncko computes the output
document by simple reshape (reading first occurrences) and decides the `7693400` rejection from the
oplog diff of (original → output). That is a deterministic function of the input/output **documents**.

mongod's result on such inputs is **not** a function of the input/output documents — it depends on the
internal mutablebson modification *path* (`update_stage.cpp`'s mutablebson damage tracking + the v2
delta builder + the size heuristics in `document_diff_calculator.cpp`), which is not reconstructible
from the document images. Matching it would require porting that machinery (modifier tree + mutablebson
+ delta diff with the damage toggle), and even then it reproduces behaviour MongoDB documents as
undefined. So the corpus excludes the corner rather than ship a partial that silently disagrees.

Read-driven materialization (an expression reading a path through a duplicate-key sub-document — which
mongod's lazy `DocumentStorage` collapses to the first occurrence) is deterministic and **was** modelled
faithfully during development, but it is inseparable from the same update path at the diff/`7693400`
boundary, so it is deferred with the rest rather than kept as untested machinery.

## Demonstrated fault

Stored document `{_id: 0, a: 1, b: {y: {}, x: {}, x: {}}}` (duplicate `x` in `b`). Two pipeline updates
whose aggregation **output document is byte-identical** (`{_id: 0, a: 1, b: {y: 0}}`) produce **different**
results on mongod r8.0.23:

- `[{$set: {b: {y: 0}}}]` → accepted, stored `{_id: 0, a: 1, b: {y: 0, x: {}, x: {}}}` (`nModified: 1`).
  The delta could not delete the duplicate `x`s, so mongod kept them — the stored document differs from
  the pipeline's output document.
- `[{$set: {"b.y": 0}}, {$unset: "b.x"}]` → rejected with `7693400` ("Document already has a field named
  'x'"), document unchanged (`nModified: 0`).

Same output document, different stored result and different success/failure — the outcome rides the
modification path, not the document semantics. moncko (deciding from the output document alone) cannot
reproduce both: it computes one well-defined answer per output document.

The well-defined sibling — a duplicate introduced in the **output** via a `$literal` object on a
distinct-key input — IS matched (`TestDiffUpdatePipelineDupField`, mirroring
`pipeline_executor_test.cpp`); only duplicate-field-name **inputs** are deferred.

## Resolution

Either (a) accept this as permanent — duplicate field names are MongoDB-undefined and the differential
corpus stays distinct-key — or (b) port mongod's mutablebson update-apply path (modifier tree +
mutablebson damage tracking + the v2 delta builder) so the path-dependent result is reproduced, then
extend the corpus to duplicate-field-name inputs and drop the `genReshapeDoc` restriction in
`TestDiffUpdatePipelineRapid`. On landing, promote any load-bearing rationale into the relevant code
comment and delete this file.
