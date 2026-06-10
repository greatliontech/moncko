# date arithmetic — sub-second boundary at the int64 extreme differs by ~1 second

Lands: when moncko's date arithmetic replicates timelib's exact seconds-since-epoch at the int64
millis extreme (likely never for free — it is a timelib-internal representation detail)

## Demonstrated divergence

A reachable, in-spec input on which moncko and mongod disagree at the success/error boundary:

- Input: `{$dateAdd: {startDate: <Datetime(int64 min = -9223372036854775808)>, unit: "second", amount: 1}}`
- mongod (oracle): **fails** `5166406` (dateAdd overflowed).
- moncko: **succeeds** with `Datetime(-9223372036854775808)` (a valid, in-range result).

This is NOT the gross overflow the `dateAddUnit` / `dateDiffUnit` / `truncateDate` guards now catch
(5166406 / 159 / 5166308 / 5439000-2, `internal/expr/datemath.go`): a day-or-larger result clears the
int64 range by far more than one second, so both backends agree there. This is the *±1-second edge*: at
a Datetime within ~1 second of the int64 floor/ceiling **with a non-zero sub-second component**, the two
backends' seconds-since-epoch differ by one, so the `sse*1000` overflow boundary lands a hair apart.

## Root cause

moncko's `dateAddUnit` (`internal/expr/datemath.go`) carries the sub-second remainder as timelib does —
a floored seconds base (`floorDiv(millis, 1000)`, and `localCivil` via `time.UnixMilli`) plus a truncated
`millis % 1000` remainder. This faithfully reproduces mongod's timelib "quirk" for all normal dates (e.g.
`$dateAdd(-500, day, 0)` → `-1500` on **both** backends — verified). At the absolute int64 millis extreme,
however, timelib's internal seconds value differs from moncko's `floorDiv` by one (a boundary normalization
in timelib that Go's `time` does not reproduce), so the checked `sse*1000` (5166406) sits one second off:
moncko computes an in-range result where mongod's `sse` is one lower and overflows.

## Impact

Confined to Datetime operands within ~1 second of the int64 millis boundary (≈ year ±292 million) that
carry a sub-second millisecond component, through `$dateAdd`/`$dateSubtract`/`$dateTrunc`. Normal-range
dates — and even exact-second extremes — are unaffected (the boundaries coincide there). No silent wrap:
moncko returns a genuine in-range Datetime, it just does not raise the overflow mongod raises at the very
last second of the representable range.

## Current handling (the workaround this issue tracks)

The overflow agreement differential (`TestDiffDateArithOverflow`, `internal/conformance/`) draws its extreme
Datetime operands as **exact-second multiples** (`secs * 1000`), where `floorDiv == trunc` and the remainder
is zero, so moncko's and mongod's overflow boundary coincide and the gross-overflow guards are exercised
cleanly. The sub-second ±1-second edge is excluded from that envelope — the same curated-exclusion pattern
the tz differential uses for historical-zone divergence (`date-tz-snapshot.md`).

## On resolution

When moncko's date arithmetic computes seconds-since-epoch identically to timelib at the int64 extreme
(or the project decides to clamp/normalize the extreme to match): drop the exact-second restriction in
`genDateOverflowMillis` so the differential exercises the full sub-second boundary, promote this rationale
into the `genDateOverflowMillis` comment, then delete this issue doc.
