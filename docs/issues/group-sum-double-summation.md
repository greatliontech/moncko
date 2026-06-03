# $group $sum/$avg over decimal — high-precision summation

**Lands:** when $sum/$avg over decimal (or mixed decimal + non-decimal) inputs is exercised by the
differential

## Status

The **non-decimal** half is done and byte-exact: `$sum`/`$avg` sum int/long/double inputs with a faithful
port of mongo's `DoubleDoubleSummation` (Neumaier/2Sum compensated sum — `internal/value/summation.go`,
`value.DoubleDoubleSum`/`SumNonDecimalDD`), recovering int/long sums exactly via `getLong` and matching
the oracle's compensated double sum bit-for-bit. `TestDiffGroupRapid` now feeds the `$sum`/`$avg` input
field `n` int32/int64/double (magnitude-spread + random, incl. NaN/±Inf). Only the **decimal** path
below remains.

## Remaining problem (decimal)

mongo keeps a separate `Decimal128` running total for decimal inputs and, when a group mixes decimal
with non-decimal values, combines them via `nonDecimalTotal.getDecimal()` —
`Decimal128(double, kRoundTo34Digits)` — added to the decimal total (`accumulator_sum.cpp` /
`accumulator_avg.cpp`). Two pieces are not yet byte-verified:

- **Pure-decimal** sum/avg: a per-step `Decimal128.add` (and, for `$avg`, a final `divide` by the
  count). moncko's decimal `+`/`÷` are byte-exact (ericlagergren — `decimal-update-bytes.md`), so this
  is likely already matchable; it is simply not yet exercised by the differential.
- **Mixed decimal + non-decimal**: needs the `double→Decimal128` conversion rounded to **34** significant
  digits (`kRoundTo34Digits`), distinct from the 15-digit cohort `$convert` uses (convert.go). Whether
  ericlagergren reproduces Intel-BID's 34-digit rounding bit-for-bit is the open question (the same
  family as `decimal-update-bytes.md`).

## Scope today

`sumAcc`/`avgAcc` (`internal/command/group.go`) route a group containing **any** decimal input to the
existing `value.AddNumeric` path (value-exact per-step decimal128 add) and the non-decimal path to
`DoubleDoubleSummation`. `TestDiffGroupRapid` keeps `n` non-decimal, so the decimal/mixed paths are
implemented but not differentially exercised. (`$avg` over a decimal-only group currently reuses the
old `numToFloat` path, which is wrong for decimal — but it is unreachable until the generator widens.)

## Resolution

Implement the faithful decimal total + `getDecimal` (double→decimal-34) combine in `sumAcc`/`avgAcc`
(matching `AccumulatorSum`/`AccumulatorAvg`), verify pure-decimal then mixed against the oracle, then
widen `genSumInput` (differential_test.go) to draw decimals and drop this restriction. On landing,
promote the rationale into the accumulator code comment and delete this file.
