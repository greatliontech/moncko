# date arithmetic — overflow not detected ($dateAdd / $dateSubtract / $dateTrunc / $dateDiff)

Lands: when moncko's date arithmetic enforces mongod's representable-date-range guard
(error 5166406 on a result that overflows the date range), instead of silently wrapping

## Demonstrated fault

A reachable, in-spec input produces a wrong result:

- Input: `{$dateSubtract: {startDate: <Datetime(int64 min = -9223372036854775808)>, unit: "day", amount: 1}}`
- mongod (oracle): **fails** with code `5166406` (date arithmetic result out of range).
- moncko: **succeeds** (code 0) with a silently-wrapped Datetime.

Surfaced by the `dateValue` per-outcome region differential (region-outcome-split): the
honest "date" success region's generator drew the full int64 `Datetime` range, and the
date-arithmetic atoms diverged at the extreme.

## Root cause

`dateAddUnit` (`internal/expr/datemath.go`) computes the result as `newSse*1000 + usRemMs`
(and intermediate civil-time conversions) with **no overflow guard**. For an extreme input
millis the `int64` multiply/add wraps silently (Go does not trap integer overflow), so
moncko returns a wrapped Datetime where mongod detects the out-of-range result and errors
`5166406`. The same gap affects `$dateTrunc` (via `dateAddUnit` for the bin reference) and
`$dateDiff` (an extreme-difference result).

## Impact

A user performing date arithmetic on a Datetime near the `int64` extremes gets a wrong
(wrapped) date from moncko instead of the `5166406` error mongod raises. Normal-range dates
(the overwhelming majority of real data) are unaffected — the divergence is confined to
operands within ~a day of the `int64` millis boundary (≈ year ±292 million).

## Current handling (the workaround this issue tracks)

The `dateValue` success region's operand generator (`genDateValueDateV`, bounded by
`dateValueSafeMin`/`dateValueSafeMax` ≈ 1990–2200) and the `dateMath` agreement corpus
(`genDateMathDoc`, the same window) restrict the Datetime operand to the **non-overflowing
range**, so the differential does not exercise the overflow. This is the date-arithmetic
success region's §3.1 *true edge* given the bug: byteExact holds on non-overflowing dates.
`$dateToParts` and the `dateExtract` component extractors are unaffected (extraction never
overflows), so they keep the full-range source (`genDateCoercibleV`).

## On resolution

When `dateAddUnit` (and the `$dateDiff`/`$dateTrunc` paths) gain the representable-range
guard and raise `5166406` on overflow:

1. The overflow case becomes a *both-backends-error* outcome — add it as an error region (or
   agreement coverage), removing the `dateValueSafeMin/Max` bound on `genDateValueDateV` and
   widening the `dateMath` agreement corpus.
2. Promote this rationale into the `genDateValueDateV` / `dateValuePartition` comments (the
   kept-current artifacts), then delete this issue doc.
