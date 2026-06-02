# $group $sum/$avg over double / decimal — high-precision summation

**Lands:** when $sum/$avg over double or decimal inputs is exercised by the differential

## Problem

mongo's `$sum`/`$avg` accumulators sum the **non-decimal** running total with a
`DoubleDoubleSummation` (a compensated, error-free-transformation summation —
`src/mongo/util/summation.h`) and keep a separate `Decimal128` running total for decimal inputs
(`accumulator_sum.cpp`/`accumulator_avg.cpp`). The result is therefore **more accurate than naive
left-to-right float addition**, and its last-ULP bits depend on that algorithm and the input order.

moncko's `$sum`/`$avg` currently sum via `value.AddNumeric` (the aggregation `AddState` widening),
which for **integer** inputs (int32/int64) is **exact** — int→long→double overflow widening, matching
mongo bit-for-bit — but for **double** inputs uses naive `+=` and for **decimal** inputs the per-step
`decimal128` add (value-exact, not necessarily byte-exact cohort/exponent — see
`decimal-update-bytes.md`). Naive double summation can differ from `DoubleDoubleSummation` in the last
ULP, a real value divergence the byte-exact `compareResultsLogical` would catch.

## Scope today

`TestDiffGroupRapid` restricts the `$sum`/`$avg` accumulator input field to **int32/int64** values, so
the tested path is exact. `$min`/`$max`/`$first`/`$last`/`$push`/`$count` take arbitrary scalars
(no arithmetic) and are unrestricted.

## Resolution

Implement `DoubleDoubleSummation` (Knuth 2Sum / Neumaier compensation) for the non-decimal total and a
`decimal128` running total for the decimal path in the `$sum`/`$avg` accumulators, then widen the
generator's accumulator-input field to doubles and decimals and drop this restriction. On landing,
promote this rationale into the accumulator code comment and delete this file.
