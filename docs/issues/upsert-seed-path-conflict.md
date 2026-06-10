# Upsert query-seeding does not reject prefix-conflicting equalities

Lands: when upsert insert-seeding detects conflicting equality paths (the query-side analogue of the
update-modifier path-conflict check)

## The gap

For an upsert that inserts (no document matched), MongoDB 8.0 builds the new document from the query's
equalities (`internal/command/update.go` `equalitySeed` → `seedEqualities`, mirroring mongod's `UpdateDriver`
equality extraction). mongod additionally rejects a filter that pins both a path and its prefix — e.g.
`{_id: 9999, a: 1, "a.b": 2}`, where `a` cannot be both the scalar `1` and the object `{b: 2}` — with its
path-conflict code (40181).

moncko's `setDottedSeed` silently overwrites instead: seeding `a: 1` then `a.b: 2` produces `a: {b: 2}`, so
an upsert with such a filter inserts `{_id: 9999, a: {b: 2}}` where mongod errors 40181 and inserts nothing.

This is a real divergence reachable by a client, but the conformance generator's `appendSeedEquality`
(`internal/conformance/update_pipeline_diff_test.go`) only emits dedicated, non-overlapping seed fields, so it
is not currently exercised. It is pre-existing in spirit: before `equalitySeed` recursed, dotted keys were
skipped entirely, so the conflict was likewise never detected (the old code inserted `{a: 1}`, also wrong).

The same conflict class is already enforced on the *update-modifier* side (`parseOperators` `pathConflict`,
`fix(update): reject conflicting update operators`); this is the missing *query-equality* dual.

## On resolution

Thread an error return through `equalitySeed` / `seedEqualities` / `setDottedSeed`: when a seed path descends
through a non-document leaf (a prefix conflict) or sets a leaf where a sub-document already exists, return
mongod's path-conflict code (40181). Add a conformance case to `appendSeedEquality` that emits an overlapping
pair (`{a: 1, "a.b": 2}`) and assert both backends error 40181. Then promote this rationale into the
`seedEqualities` doc comment and delete this file.
