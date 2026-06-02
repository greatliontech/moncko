# CountDocuments (SBE `$match`→`$group`) sorts a missing operand below MinKey

Lands: when moncko deliberately models mongod's SBE-vs-classic engine split (likely never — this is a
mongod-internal inconsistency, not a documented contract)

## Demonstrated fault

For a corpus where some document has a field path that resolves to **missing** and another to a
**MinKey** value, an `$expr` comparison places them differently depending on the *trailing pipeline
stage* on mongod:

```
docs: {_id:0, m: MinKey}            // field `a` is absent → $a is missing
filter / expr: {$expr: {$lt: ["$a", "$m"]}}   // missing  <  MinKey ?

mongod (oracle):
  count command           n = 0    (no match)   ← classic
  find                    n = 0    (no match)   ← classic
  aggregate $match→$project n = 0  (no match)   ← classic
  CountDocuments          n = 1    (MATCH!)     ← SBE $match→$group  ← DIVERGES
moncko (single classic engine):  all paths n = 0
```

`db.coll.countDocuments({$expr:{$lt:["$a","$m"]}})` returns **1** on mongod and **0** on moncko, while
*every other* command shape agrees at 0. Surfaced by `TestDiffCountDocumentsRapid` (oracle=2, moncko=1
on a 5-doc corpus whose only divergent doc is `$lt(missing, MinKey)`).

## Root cause

The driver's `CountDocuments` is an aggregation `[{$match: filter}, {$group: {_id:1, n:{$sum:1}}}]`
pipeline. The `$group` makes the whole pipeline SBE-eligible, so the `$match`'s `$expr` is evaluated by
**SBE**, whereas the count command / find / `aggregate`+`$project` paths evaluate it under the **classic**
engine.

MongoDB's documented comparison order (`src/mongo/bson/bsontypes.h` `canonicalizeBSONType`, v8.0) is:

```
MinKey → MinKey (-1)
EOO / Undefined (missing) → 0
jstNULL → 5
... numbers(10) < string(15) < object(20) < array(25) < ... < MaxKey
```

So the classic order is `MinKey(-1) < missing(0) < null(5) < …`, making `$lt(missing, MinKey)` **false**
(missing > MinKey) — moncko's answer, and mongod's on every classic path. SBE's value comparison has a
special path for `Nothing` (the SBE encoding of missing) in hash-table (`$group`) and sort comparison
(`src/mongo/db/exec/sbe/values/value.cpp` ~line 748), and the SBE `$match`→`$group` count pipeline ends
up ordering a missing operand **below** MinKey, flipping `$lt(missing, MinKey)` to **true**. This is a
mongod-internal SBE-vs-classic inconsistency: mongod itself disagrees with mongod on the same filter and
data depending on the pipeline shape.

Only the `missing` vs `MinKey` corner diverges — `missing` vs MaxKey / null / numbers and `null` vs
MinKey all agree across engines (verified). moncko has a single classic comparator and is internally
consistent and aligned with the documented order; it cannot reproduce the SBE-group-only flip without
either (a) a second SBE-faithful engine or (b) breaking the classic paths it currently matches.

## Handling (until/unless this lands)

`TestDiffCountDocumentsRapid` no longer compares moncko's `CountDocuments` against mongod's
`CountDocuments` byte-for-byte. On a count divergence it re-derives the **classic-correct** count via the
raw `count` command (which `TestDiffCountRapid` pins moncko↔oracle) and fails only if moncko disagrees
with *that*. This keeps the test strong (any real moncko count bug still fails) while tolerating exactly
the demonstrated mongod SBE-group inconsistency. No other differential test is affected — `CountDocuments`
is the only `$match`→`$group` shape in the suite.

## Resolution

If moncko ever models the SBE/classic split intentionally (unlikely), reproduce the SBE group/sort
`Nothing`-below-MinKey ordering for the count path, restore the direct `CountDocuments` parity assertion,
promote this rationale into the count-path comments, and delete this issue. Otherwise this stays a
documented, tolerated mongod-internal inconsistency.
