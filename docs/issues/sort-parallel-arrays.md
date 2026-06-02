# Sort over parallel arrays — the "cannot sort with parallel arrays" error

**Lands:** when a sort error path can be threaded through the comparator (find / aggregate $sort / the
store's findAndModify min/max selection)

## Context

find/sort now generates mongod's multikey sort key (`multikeySortKey`, `internal/command/find.go`): an
array-valued sort field contributes its min element (ascending) / max (descending), an empty array is
undefined, a missing field is null. What is NOT yet implemented is mongod's **parallel-array rejection**:
when a single document has **two or more array-valued fields** in a *compound* sort
(`{a: 1, b: 1}` with `a` and `b` both arrays in one document), mongod cannot generate a single sort key
and fails the query with `BadValue` — "cannot sort with keys that are parallel arrays". moncko's
comparator instead compares the per-field min/max keys and returns *some* order.

## Why deferred

`sortLess` returns a `func(a, b bson.Raw) bool` comparator; an error cannot be raised from inside a bool
comparator. The comparator is consumed in three places — `sortDocs` (find), the aggregate `$sort` stage
closure, and (passed into the store layer) `findAndModify`'s min/max selection. A faithful, *uniform*
parallel-array error needs a pre-pass that inspects the candidate documents and can return an error
before sorting; threading that through all three call sites — including `store.FindAndModify`, which
consumes the comparator internally — is the work this defers. Implementing it for only some paths would
make the error fire inconsistently across commands, which is worse than a uniform deferral.

## Scope today

`TestDiffFindSortArrayRapid` sorts by a single array-capable field plus `_id:1` (a scalar), so at most
one sort field is ever an array — the parallel-array case is never generated. The findAndModify and
aggregate sort differentials sort by `_id` only.

## Resolution

Add a pre-pass that generates each candidate document's sort key with the multikey rule and rejects a
document with ≥2 array-valued (multikey) sort fields (`BadValue`, "cannot sort with keys that are
parallel arrays"), wired through find / aggregate $sort / `store.FindAndModify`. Widen the sort
differentials to compound sorts over multiple array fields. On landing, promote this rationale into the
`multikeySortKey` comment and delete this file.
