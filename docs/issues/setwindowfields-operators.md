# $setWindowFields — residual decimal window math/interpolation

Lands: when remaining decimal window math/interpolation is implemented.

## Resolved

`$setWindowFields` decimal `$sum`/`$avg` now uses the same RemovableSum state shape as MongoDB:

- finite int/long/double inputs accumulate in `DoubleDoubleSummation`;
- finite Decimal128 inputs accumulate in a separate Decimal128 total;
- NaN/±Inf counts decide non-finite results, returning Decimal128 non-finites when a decimal is present;
- bounded/removable windows narrow result types after decimals leave the window, matching
  `window_function_sum.cpp` / `window_function_avg.h`.

Coverage lives in `TestDiffWindowDecimalSumAvg` and the decimal mode in `TestDiffWindowFields`.

## Deferred Surface

1. **Decimal `$expMovingAvg`.** Mongod carries the EMA recurrence in Decimal128 and returns a Decimal128
   when a decimal input is present. Moncko's implemented path replays the recurrence in float64 for
   int/long/double and compares with a relative tolerance; a decimal input loud-fails instead of silently
   approximating the Decimal128 recurrence.

2. **Decimal `$linearFill`.** Decimal fill or sortBy values require Decimal128 interpolation. Moncko's
   implemented path is float64 interpolation for numeric/date values and loud-fails on decimal fill/sortBy
   instead of silently approximating.

## Notes Kept In Code/Tests

- Cross-type tie-break of window `$min`/`$max` is executor-dependent when two inputs are value-equal but
  byte-different; the differential corpus avoids such ties.
- The pinned MongoDB oracle has a `p == 1.0` `$percentile` UB bug, so percentile generators draw `p < 1`.
