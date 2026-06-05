# Source-surface audit — silent accepts and registry drift

Lands: when the audited MongoDB 8.0.23 source-surface gaps below are implemented or made loud as assigned,
the already-loud registry drift is explicitly classified, and a source-derived scope/meta-test prevents
the same class of drift

## Why this exists

An audit against the MongoDB 8.0.23 source checkout (`/home/nikolas/repos/github.com/mongodb/mongo`) found
that moncko's top-level feature names usually either implement behavior or fail loudly, but several
MongoDB-recognized command options, nested statement fields, and stage forms are currently reachable and
accepted without being honored. Those are correctness defects: a caller can receive `{ok: 1}` for an input
where MongoDB either changes behavior or rejects the command.

This issue preserves the audit so the next step can be decided per item: implement the behavior, reject
the input loudly until the behavior is implemented, or classify already-loud registry drift as
recognized-unimplemented / explicitly excluded.

## Source anchors checked

Use the local MongoDB 8.0.23 source checkout at `/home/nikolas/repos/github.com/mongodb/mongo` for this
issue. Do not use web/manual references for these source-surface checks; the local checkout is the
audited reference.

- Command fields/options: MongoDB `generic_argument.idl`, `find_command.idl`, `aggregate_command.idl`,
  `count_command.idl`, `getmore_command.idl`, and `write_ops.idl`; moncko `internal/command`.
- Aggregation stages/forms: MongoDB `document_source*.cpp`, `sort_pattern.cpp`,
  `document_source_sort.cpp`, `projection_parser.cpp`; moncko `internal/pipeline`.
- Query/operators: MongoDB `expression_parser.cpp` and expression/stage registration macros; moncko
  `internal/query`, `internal/expr`, and `internal/update`.

## Decision

First pass:

- **Implement now** for parser/cursor/validation behavior that does not require a new subsystem.
- **Make loud now** for accepted inputs whose correct behavior depends on machinery moncko does not yet
  have. These must fail before returning `{ok: 1}`.
- **Classify loudly** for MongoDB-recognized names that already fail, but currently fail as unknown rather
  than recognized-unimplemented.

Every checked item below needs a regression or conformance test in the landing change set.

## Implement now

These are validation or cursor semantics that can be matched directly.

### Command and cursor validation

- [x] Honor `find.singleBatch`. Reproducer:
  `db.runCommand({find: "c", batchSize: 1, singleBatch: true})` over multiple documents should close the
  cursor inline (`cursor.id: 0`), but moncko can register a live cursor.
- [x] Honor `aggregate.cursor.batchSize`. Reproducer:
  `db.runCommand({aggregate: "c", pipeline: [], cursor: {batchSize: 1}})` should limit the first batch.
- [x] Validate generic `maxTimeMS` as MongoDB does instead of accepting invalid values by name only.
- [x] Validate `find.skip`, `find.limit`, `find.batchSize`, `count.skip`, and `getMore.batchSize` so
  invalid values cannot become no-op, unlimited, or default behavior.

### Nested write statement strictness

- [x] Make `updates[]` strict. Unknown fields should not be ignored. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {}, u: {$set: {a: 1}}, multi: false, notAField: 1}]})`.
- [x] Make `deletes[]` strict. Unknown fields should not be ignored.

### Aggregation parser validation

- [x] Reject `$sort: {}` instead of accepting it as a no-op.
- [x] Reject duplicate keys in raw `$sort` specs.
- [x] Reject `$project` objects that mix expression-looking and projection fields as a subprojection.
  Reproducer: `db.c.aggregate([{$project: {a: {$add: [1, 2], b: 1}}}])` should not silently treat `$add`
  as a path.

## Make loud now

These require machinery moncko does not have yet; until then they should return a loud unsupported /
unimplemented error instead of `{ok: 1}`.

### Command options

- [x] Loud-fail `aggregate.let` until command-level variable binding is implemented. Reproducer:
  `db.runCommand({aggregate: "c", pipeline: [{$project: {x: "$$v"}}], cursor: {}, let: {v: 42}})`.
- [x] Loud-fail `update.let` / `update.runtimeConstants`, `delete.let` / `delete.runtimeConstants`, and
  `findAndModify.let` / `findAndModify.runtimeConstants` until they are bound for filters and
  update pipeline expressions.

### Nested write statement fields

- [x] Loud-fail `updates[].sort` until sorted single-update targeting is implemented. It changes the
  single matched document selected when multiple documents match. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {}, u: {$set: {x: 1}}, multi: false, sort: {y: -1}}]})`.
- [x] Loud-fail `updates[].collation` until collation is implemented. Reproducer:
  `db.runCommand({update: "c", updates: [{q: {s: "a"}, u: {$set: {hit: true}}, collation: {locale: "en", strength: 2}}]})`.
- [x] Loud-fail `deletes[].collation` until collation is implemented. Reproducer:
  `db.runCommand({delete: "c", deletes: [{q: {s: "a"}, limit: 1, collation: {locale: "en", strength: 2}}]})`.

### Aggregation semantics requiring new support

- [x] Loud-fail `$lookup.localField` / `$lookup.foreignField` numeric path components until numeric path
  semantics are implemented.
  Reproducers:
  `db.local.aggregate([{$lookup: {from: "foreign", localField: "a.0", foreignField: "x", as: "m"}}])`.
  `db.local.aggregate([{$lookup: {from: "foreign", localField: "a", foreignField: "x.0", as: "m"}}])`.

## Classify loudly

These do fail, but as unknown rather than recognized-MongoDB-feature/unimplemented. They are less severe
than silent accepts but indicate the scope ledger is incomplete.

- [ ] Add recognized-unimplemented handling for query operators `$geoNear`, `$within`, `$sampleRate`,
  `$alwaysTrue`, and `$alwaysFalse`.
- [ ] Add recognized-unimplemented handling for pipeline stages missing from `knownStages`:
  `$searchBeta`, `$rankFusion`, `$operationMetrics`,
  `$querySettings`, `$listSampledQueries`, `$listClusterCatalog`, `$shardedDataDistribution`,
  `$changeStreamSplitLargeEvent`, and many `$_internal*` stages.
- [ ] Decide and encode the user-surface classification for internal expression registrations such as
  `$_internalFleEq`, `$_internalFleBetween`, `$_internalFindAllValuesAtPath`, and
  `$_internalKeyStringValue`. If they remain excluded, make that exclusion explicit.

## Resolution

- [ ] Every item above is implemented or made loud as assigned; every `Classify loudly` item is explicitly
  classified. Each item has a regression, conformance, or scope/meta-test.
- [ ] Add a source-derived scope/meta-test that checks the command field sets, nested statement parsers,
  stage registry, query registry, and expression registry against the MongoDB 8.0.23 source-derived
  catalogue.
- [ ] Promote any still-load-bearing rationale into the relevant spec/code comments and delete this
  issue.
