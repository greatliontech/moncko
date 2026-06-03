# $merge — update-pipeline whenMatched and non-_id 'on'

Lands: when an update-pipeline executor (with $$new) and a unique-index model exist

## Status

`internal/command/writestage.go` `parseMerge` implements $merge (document_source_merge.cpp) for the
common case: `into` (string / {db,coll}), the default and explicit `on: ["_id"]`, the string
`whenMatched` modes (`replace` / `keepExisting` / `merge` / `fail`), all `whenNotMatched` modes
(`insert` / `discard` / `fail`), and the full parse/validation surface (51178/5786800/5786801,
51186/51134/51187/31465, 51191 + BadValue enum, 51199, 51189, 13113, duplicate-key on `fail`). The
`on=_id` case maps directly onto the store's match + upsert; differentially verified by `TestDiffMerge`.

Two sub-features loud-fail (`CommandNotSupported`, 115) rather than silently diverge:

- **`whenMatched` update-pipeline (array) form**, e.g. `whenMatched: [{$set: {...}}]`, with its `let`
  variables and the `$$new` document. mongod applies the pipeline to the matched document with
  `$$ROOT` = the existing document and `$$new` = the incoming document (default `let: {new: "$$ROOT"}`).
  This needs an update-pipeline executor threading a per-document `$$new` binding — distinct machinery
  from the value-overlay/replace the string modes use. A `let` argument (only meaningful with this
  form) currently rides 51199.
- **Non-`_id` `on` fields.** mongod requires the `on` fields to be backed by a unique index and errors
  at plan time if absent; with `on=_id` this is intrinsic. moncko does not model unique secondary
  indexes for the merge-key uniqueness contract, so a non-_id `on` loud-fails. The `on` SYNTAX
  (string / array / duplicate) is still validated.

## Demonstrated fault

`aggregate([{$merge: {into: "t", on: ["k"], whenMatched: [{$set: {seen: true}}]}}])` runs on mongod
(custom update pipeline keyed on a unique-indexed `k`) but is `CommandNotSupported` on moncko. The
string-mode `on=_id` forms — e.g. `{$merge: {into: "t", whenMatched: "replace"}}` — are implemented and
differentially verified.

## Resolution

Build the update-pipeline executor (binding `$$new`/`let` per input document) and a unique-index model
for non-_id `on`, implement both against them, extend `TestDiffMerge`, then promote the rationale into
`parseMerge`'s comment and delete this file.
