# $group $sum/$avg over decimal — double-derived NaN payload boundary

**Lands:** when the double-derived decimal NaN payload byte boundary is closed

## Resolved: decimal accumulator state

`$group` `$sum`/`$avg` now match MongoDB's accumulator state shape:

- non-decimal inputs accumulate in `DoubleDoubleSummation` (`value.SumNonDecimalDD`), preserving the
  existing byte-exact int/long/double behavior;
- decimal inputs accumulate in a separate Decimal128 total;
- when any decimal input is present, the result is `decimalTotal + nonDecimalTotal.getDecimal()`; `$avg`
  divides that Decimal128 by the count.

Coverage:

- `TestDecimalAccumulatorTotals` pins MongoDB's `accumulator_test.cpp` examples for pure decimal,
  decimal+int/long, and finite decimal+double sums/averages.
- `TestDiffGroupDecimalAccumulators` checks the same examples against the live oracle.
- `TestDiffGroupRapid` has a group-only finite decimal mode, while keeping the original non-decimal
  NaN/±Inf mode.

## Remaining problem

Mixed decimal + a **double-derived NaN** reaches `DoubleDoubleSummation::getDecimal()` and converts that
NaN to Decimal128. This includes an explicit double NaN input and `+Inf`/`-Inf` cancellation in the
non-decimal total (`_special` becomes NaN). MongoDB's Intel BID codec assigns payload bytes that are not
reproduced by moncko's pure-Go decimal backend. The values both render as `NumberDecimal("NaN")`, but the
raw decimal bytes differ, so the byte-exact differential keeps this case out of the decimal-mode group
generator.

## References

- `internal/value/summation.go` (`DoubleDoubleSum.GetDecimal`, `SumDecimalDD`, `AvgDecimalDD`).
- `internal/command/group.go` (`sumAcc`/`avgAcc`).
- `internal/conformance/differential_test.go` (`TestDiffGroupDecimalAccumulators`, `TestDiffGroupRapid`).
- `docs/issues/decimal-update-bytes.md` (double→decimal NaN payload/cohort boundary).
