# $setWindowFields — decimal sums (residual deferral)

Lands: "when window $sum/$avg over decimal (or mixed) is exercised" — the decimal gap, which resolves
with `docs/issues/group-sum-double-summation.md`. Every v8.0 window operator and window form is now
implemented; this issue's only open deferral is decimal `$sum`/`$avg`.

## Context

`internal/command/window.go` (`parseSetWindowFields`) implements `$setWindowFields`: the stage spec
(strict IDL partitionBy/sortBy/output), partition + within-partition sort, the **documents-based-window**
accumulators `$sum`/`$avg`/`$min`/`$max`/`$count`/`$push`, the window endpoints `$first`/`$last`, the
positional `$shift`, the rank functions `$rank`/`$denseRank`/`$documentNumber`,
`$stdDevPop`/`$stdDevSamp` (the non-removable Welford recompute over left-unbounded windows, and the
faithful removable add/remove m2 slide over bounded windows so the degenerate-zero `NumberInt 0` —
distinct from the non-removable `Double 0.0` — reproduces, `window_function_stddev.h`), the N / top-bottom
family
`$minN`/`$maxN`/`$firstN`/`$lastN`/`$top`/`$bottom`/`$topN`/`$bottomN` (reusing the `$group`
accumulator machinery, with window functions' classic `validateN` codes), and
`$covariancePop`/`$covarianceSamp` (all window forms — covariance's `getValue` is shared by both
executors and always Double), the carry-forward fill `$locf` (a non-removable left-unbounded
`[unbounded, current]` accumulator that rejects an explicit `window`, returning the last non-nullish
input — `accumulator_locf.cpp`), and the interpolating fill `$linearFill` (a whole-partition scan that
rejects an explicit `window` and requires a single-element top-level sortBy, linearly interpolating
nullish fill values between the bracketing known points over a numeric or Date sortBy —
`window_function_exec_linear_fill.cpp`), and the set-valued `$addToSet` (distinct non-missing values,
dedup by canonical value equality, null kept — `accumulator_add_to_set.cpp` /
`window_function_add_to_set.h`; its result order is non-contractual — the non-removable executor uses a
hash set, the removable a ValueComparator multiset — so it is compared order-insensitively, and a missing
input is dropped on serialization in both, making skip-missing faithful) — over both **documents-based and
numeric range-based windows** (every op is driven off the per-document window index span; range bounds
select the span by sortBy value), plus the exact nearest-rank `$percentile`/`$median` (the `{input, p,
method}` body reuses the `$group` accumulator parse; both executors share `computeTrueRank` over a sorted
multiset, so the selected input value — coerced to double — is byte-exact and bounded windows are
supported — `window_function_percentile.h`), and the left-unbounded `$expMovingAvg` (the `{input, N |
alpha}` recurrence over `[unbounded, current]`, rejecting an explicit `window` and requiring a sortBy;
mongod carries the running value in Decimal128 and rounds the result to double, so moncko's float64 replay
is compared with a relative tolerance and a decimal input is deferred — `accumulator_exp_moving_avg.cpp`), and
the time-rate `$integral` (trapezoidal-rule area) and `$derivative` (endpoint slope), each over a numeric or
Date sortBy with an optional week-or-smaller time `unit` ($derivative requires explicit window bounds; a
single-document no-unit `$integral` is the exact `NumberInt 0` per `RemovableSum`'s empty getValue, all other
results are doubles compared with a relative tolerance — `window_function_integral.cpp` /
`window_function_exec_derivative.cpp`) — over documents-based, numeric range-based, AND **time `unit`
range** windows (whose boundaries are computed with calendar `dateAdd` over a Date sortBy in UTC —
`partition_iterator.cpp`; the per-document sortBy type is checked: a unit range needs a Date (5429513), a
unitless range a numeric value (5429413/5429414)). Faithful
to mongod's `document_source_set_window_fields.cpp` desugar + `window_function/` executors, byte-exact for
the floating sums via the replayed add-then-remove slide (`removableSum`; the document and range
removable executors reduce to one diff over the span). Differentially verified by `TestDiffWindowFields`,
`TestDiffWindowRange`, `TestDiffWindowRank`, `TestDiffWindowStdDev`, `TestDiffWindowN`,
`TestDiffWindowTopBottom`, `TestDiffWindowCovariance`, `TestDiffWindowLocf`,
`TestDiffWindowLinearFill`, `TestDiffWindowAddToSet`, `TestDiffWindowPercentile`,
`TestDiffWindowExpMovingAvg`, `TestDiffWindowIntegralDerivative`, `TestDiffWindowRangeUnit`, and
`TestDiffWindowStdDevBounded`.

## Deferred surface (loud-fail CommandNotSupported 115 — never a silent approximation)

All v8.0 window operators and both window forms (documents and range, including the time-`unit` range)
are now implemented; the only loud-fail (115) surface is decimal `$sum`/`$avg`. (A name outside
`validWindowOps` — e.g. `$mergeObjects`, which is not a v8.0 window function — is mongod's FailedToParse 9
"Unrecognized window function", matched exactly.)

1. **Decimal window `$sum`/`$avg`.** A decimal input reaching `$sum`/`$avg` loud-fails 115
   (`guardNoDecimal`), as `$group`'s decimal summation is deferred
   (`docs/issues/group-sum-double-summation.md`). The non-decimal int/long/double total is byte-exact.

2. **Cross-type tie-break of window `$min`/`$max` (latent, untested).** When two window inputs are
   value-equal but byte-different (e.g. `Int32(5)` vs `Int64(5)`), the kept representative is
   executor-dependent: the removable (bounded) executor's `std::multiset` keeps `$min`=first /
   `$max`=last inserted, while the non-removable (left-unbounded) executor's classic `AccumulatorMinMax`
   keeps the first on a non-strict tie for both. `TestDiffWindowFields`'s `genWindowScalar` keeps int32
   as its only finite numeric type, so no cross-type tie is generated and the implemented rule (min
   keep-first, max keep-last) is not differentially pinned for that case (it is immaterial whenever
   value-equality implies byte-equality).

3. **`$percentile` with `p == 1.0` (oracle bug, excluded from the differential — `$group` AND window).**
   moncko returns the spec-correct maximum for `p == 1.0` (`percentileRank`: `p>=1 → n-1`). The pinned
   `mongo:8.0` release (digest `b3f7ad20…`) computes percentiles via `computeTrueRank` **without** the
   `p>=1.0 → n-1` guard that landed later on the `v8.0` branch, so `p == 1.0` advances one past the end of
   its sorted values and returns `DBL_MIN` garbage (non-deterministic UB). This affects **both** the
   window `$percentile` and `$group`'s `$percentile` — the latter was masked while the `$group` test used a
   relative-tolerance compare (`DBL_MIN ≈ 0`), and surfaced when it was tightened to exact. Because the
   oracle's result there is UB, not a contract, both `TestDiffWindowPercentile`'s `genWindowPercentileField`
   and `TestDiffGroupPercentileRapid`'s `genPercentileSpec` draw percentiles strictly in `[0, 1)`; every
   other `p` is byte-exact (`compareResultsLogical`).

## Demonstrated fault

A `$sum`/`$avg` over a `NumberDecimal` field runs on mongod but is CommandNotSupported (115) on moncko —
the only remaining loud-fail surface (it rides `docs/issues/group-sum-double-summation.md`). Every
implemented operator and window form is verified by the `TestDiffWindow*` differentials.

## Resolution

All operators and window forms have landed (each in `implementedWindowOps` with its executor, verified by
a `TestDiffWindow*` differential). The sole remaining deferral — decimal window `$sum`/`$avg` — resolves
with `group-sum-double-summation.md`: when that lands, drop `guardNoDecimal` and delete this issue (the
cross-type tie-break and the `p == 1.0` oracle-bug notes are latent-test observations, not loud-fails, and
move to a code comment if this file is deleted before the decimal gap closes).
