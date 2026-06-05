# Source-surface audit — silent accepts and registry drift

Lands: when the audited MongoDB 8.0 source-surface gaps below are either implemented or made loud, and a
source-derived scope/meta-test prevents the same class of drift

## Why this exists

An audit against the MongoDB 8.0 source checkout (`/home/nikolas/repos/github.com/mongodb/mongo`) found
that moncko's top-level feature names usually either implement behavior or fail loudly, but several
MongoDB-recognized command options, nested statement fields, and stage forms are currently reachable and
accepted without being honored. Those are correctness defects: a caller can receive `{ok: 1}` for an input
where MongoDB either changes behavior or rejects the command.

This issue preserves the audit so the next step can be decided per item: implement the behavior, or reject
the input loudly until the behavior is implemented.

## Source anchors checked

- Command fields/options: MongoDB `generic_argument.idl`, `find_command.idl`, `aggregate_command.idl`,
  `count_command.idl`, `getmore_command.idl`, and `write_ops.idl`; moncko `internal/command`.
- Aggregation stages/forms: MongoDB `document_source*.cpp`, `sort_pattern.cpp`,
  `document_source_sort.cpp`, `projection_parser.cpp`; moncko `internal/pipeline`.
- Query/operators: MongoDB `expression_parser.cpp` and expression/stage registration macros; moncko
  `internal/query`, `internal/expr`, and `internal/update`.

## Silent accepts to triage

Each item below is currently accepted by moncko without the MongoDB behavior being honored.

### Command and cursor options

- `find.singleBatch` is accepted but ignored. Reproducer:
  `db.runCommand({find: "c", batchSize: 1, singleBatch: true})` over multiple documents should close the
  cursor inline (`cursor.id: 0`), but moncko can register a live cursor.
- Cursor numeric validation is incomplete for `maxTimeMS`, `find.skip`, `find.limit`, `find.batchSize`,
  `count.skip`, and `getMore.batchSize`. Negative or otherwise invalid values can be accepted as no-op,
  unlimited, or default behavior instead of the MongoDB validation error.
- `aggregate.cursor.batchSize` is accepted but ignored. Reproducer:
  `db.runCommand({aggregate: "c", pipeline: [], cursor: {batchSize: 1}})` should limit the first batch.
- `aggregate.let` is accepted but not bound into pipeline parsing/evaluation. Reproducer:
  `db.runCommand({aggregate: "c", pipeline: [{$project: {x: "$$v"}}], cursor: {}, let: {v: 42}})`.
- `update.let` / `update.runtimeConstants`, `delete.let` / `delete.runtimeConstants`, and
  `findAndModify.let` / `findAndModify.runtimeConstants` are accepted but not bound for filters or
  update pipeline expressions.

### Nested write statement fields

- `updates[]` is not strict. Unknown fields are ignored instead of MongoDB's strict `UpdateOpEntry`
  `IDLUnknownField` behavior. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {}, u: {$set: {a: 1}}, multi: false, notAField: 1}]})`.
- `updates[].sort` is accepted but ignored, changing the single matched document selected when multiple
  documents match. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {}, u: {$set: {x: 1}}, multi: false, sort: {y: -1}}]})`.
- `updates[].collation` is accepted but ignored. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {s: "a"}, u: {$set: {hit: true}}, collation: {locale: "en", strength: 2}}]})`.
- `deletes[]` is not strict. Unknown fields are ignored instead of MongoDB's strict `DeleteOpEntry`
  `IDLUnknownField` behavior.
- `deletes[].collation` is accepted but ignored. Reproducer:
  `db.runCommand({delete: "c", deletes: [{q: {s: "a"}, limit: 1, collation: {locale: "en", strength: 2}}]})`.

### Aggregation stage forms

- `$sort: {}` is accepted as a no-op, but MongoDB rejects an empty sort specification.
- Duplicate keys in raw `$sort` specs are accepted, but MongoDB rejects duplicate sort keys.
- `$project` can accept a nested object that mixes expression-looking and projection fields as a
  subprojection. Reproducer:
  `db.c.aggregate([{$project: {a: {$add: [1, 2], b: 1}}}])` should not silently treat `$add` as a path.
- `$lookup.localField` numeric path components are documented as unhandled but accepted. Reproducer:
  `db.local.aggregate([{$lookup: {from: "foreign", localField: "a.0", foreignField: "x", as: "m"}}])`.

## Loud but misclassified registry gaps

These do fail, but as unknown rather than recognized-MongoDB-feature/unimplemented. They are less severe
than silent accepts but indicate the scope ledger is incomplete.

- Query operators: `$geoNear`, `$within`, `$sampleRate`, `$alwaysTrue`, `$alwaysFalse`.
- Pipeline stages missing from `knownStages`: `$searchBeta`, `$rankFusion`, `$operationMetrics`,
  `$querySettings`, `$listSampledQueries`, `$listClusterCatalog`, `$shardedDataDistribution`,
  `$changeStreamSplitLargeEvent`, and many `$_internal*` stages.
- Internal expression registrations such as `$_internalFleEq`, `$_internalFleBetween`,
  `$_internalFindAllValuesAtPath`, and `$_internalKeyStringValue` are currently excluded from the user
  expression ledger. If they remain excluded, the exclusion should be explicit.

## Resolution

For each silent accept, choose one of two outcomes and pin it with a test:

- Implement the MongoDB behavior exactly enough for the standalone oracle surface.
- Reject the option/form loudly as unsupported/unimplemented before it can return `{ok: 1}`.

After the list is closed, add a source-derived scope/meta-test that checks the command field sets,
nested statement parsers, stage registry, query registry, and expression registry against the MongoDB 8.0
source-derived catalogue. Then promote any still-load-bearing rationale into the relevant spec/code
comments and delete this issue.
