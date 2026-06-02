# Issue docs — tracked follow-ups

Deferrals from the build, each with a `Lands:` trigger (a chunk number, or a condition).
The load-bearing rationale lives in the issue doc until it lands; on resolution the
rationale is promoted inline (into the spec or a kept-current artifact) and the issue file
is deleted (git holds the history). Authoritative docs and production code therefore never
cite an issue doc — only kept-current artifacts.

| Issue | Lands | Summary |
|---|---|---|
| [store-lock-granularity](store-lock-granularity.md) | when profiling shows store-lock contention | Revisit per-collection locking; today one global RWMutex (correctness-first — lock granularity is perf, not parity) |
| [decimal-update-bytes](decimal-update-bytes.md) | when the residual decimal byte/semantics gaps are closed | Decimal +−×÷ are now byte-exact (ericlagergren backend, $project/$inc/$mul); residual: $mod cohort (math/big value-exact), double→decimal coercion (non-contractual NaN payload / 15-digit cohort), and decimal $inc/$mul modified-count (Identical treats decimal NaN as unchanged) |
| [sort-parallel-arrays](sort-parallel-arrays.md) | when a sort error path can be threaded through the comparator | find/sort multikey sort keys (min/max element, empty→undefined, missing→null) are implemented; mongod's "cannot sort with parallel arrays" error (a compound sort with ≥2 array fields in one doc) is deferred — the bool comparator can't raise it. Sort differentials use a single array field + scalar _id |
| [group-sum-double-summation](group-sum-double-summation.md) | when $group $sum/$avg over double/decimal is exercised | $sum/$avg sum via AddNumeric (exact for int/long); mongod uses DoubleDoubleSummation for doubles + a decimal128 total. Generator restricts the $sum/$avg input to int32/int64 |
| [unique-index-multikey](unique-index-multikey.md) | when a unique index over an array (multikey) field is exercised | indexKeyTuple takes an array field as a single key; mongod keys per element (uniqueness across all). Unique-index tests use scalar fields |
| [lookup-subpipeline](lookup-subpipeline.md) | when a correlated variable scope can be threaded through a sub-pipeline | $lookup's equality form ({from,localField,foreignField,as}) is implemented; the correlated let/pipeline form needs $$var bindings threaded query→expr→stage and is loud-unimplemented |
| [aggregate-switch-sbe-code](aggregate-switch-sbe-code.md) | when an explicit no-default $switch in an aggregate $group/$project/$addFields is exercised | mongod's SBE reports 7158303 for a no-match $switch in aggregate vs the classic 40066; moncko's single engine emits 40066. $bucket remaps to 7158303 (its no-default case); explicit aggregate $switch is untested/latent |
| [bucketauto-granularity](bucketauto-granularity.md) | when the preferred-number granularity rounder is implemented | $bucketAuto's core data-dependent bucketing is implemented; the optional 'granularity' (R5/E-series/POWERSOF2 boundary rounding) is loud-unimplemented |
| [convert-expr](convert-expr.md) | when the $convert type-conversion engine is implemented | $convert and the $to* shorthands (toString/toInt/toLong/toDouble/toDecimal/toBool/toDate/toObjectId) are a large conversion matrix (+ string↔date parsing, number parsing, BinData format/subtype); loud-unimplemented rather than a partial matrix that silently disagrees |
| [decimal-math-ops](decimal-math-ops.md) | when decimal transcendentals can match Intel-BID rounding | Decimal $abs/$ceil/$floor/$sqrt/$round/$trunc are now byte-exact (ericlagergren); the decimal transcendentals ($exp/$ln/$log10/$pow/$log) and trig stay loud-unimplemented (ericlagergren is 1 ULP off mongod) |
| [countdocuments-sbe-missing-minkey](countdocuments-sbe-missing-minkey.md) | when moncko models mongod's SBE-vs-classic engine split (likely never) | mongod's CountDocuments ($match→$group, SBE) sorts a missing operand below MinKey, so $lt(missing,MinKey)=true there but false on its own count/find/$project paths and moncko (classic order: EOO=0 > MinKey=-1). The count differential cross-checks against the classic-correct raw count |
