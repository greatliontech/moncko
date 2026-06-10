# bulkWrite command not implemented

Lands: when the bulkWrite command is implemented over the existing insert/update/delete machinery

## The gap

`internal/catalogue/command.go:51` declares `bulkwrite` as `commandFailLoud("bulkWrite", "recognized command")`
and `internal/command/unimplemented.go:15` is its stub: the oracle ACCEPTS `bulkWrite` (the MongoDB 8.0 unified
write command) while moncko loud-fails `115` (CommandNotSupported).

## mongod semantics (evidence)

`bulkWrite` is 8.0's single unified write command (`src/mongo/db/commands/bulk_write*.cpp`,
`src/mongo/db/bulk_write_crud_op.cpp`): one command carrying an `ops` array of insert/update/delete/replace
operations against the namespaces in an `nsInfo` array, with `ordered` (default true) / unordered execution, a
cursor reply of per-operation results (`{ok, idx, n, nModified, …}`), aggregated write errors, and the usual
`writeConcern`/`let`/`bypassDocumentValidation` knobs.

## Why unblocked

The per-operation logic already exists — moncko implements insert/update/delete (and replace, via update) in
`internal/command/{insert,update,delete}.go`, reusing `internal/query` + `internal/update` + `internal/store`.
`bulkWrite` is the ORCHESTRATION: parse the `ops`/`nsInfo` arrays, run them ordered/unordered over the existing
appliers, and assemble the cursor reply + write-error model. No decimal/timelib/geo/fts/js/sharding blocker for the
standalone single-node case.

## On resolution

Add the `bulkWrite` parser + handler, reusing the insert/update/delete appliers; build the per-op results cursor
and the ordered/unordered + write-error semantics; differential it against the oracle (mixed ops, ordered vs
unordered, error short-circuiting, multi-namespace) and delete this doc. The reply shape and error model — not the
per-op logic — are the bulk of the work.
