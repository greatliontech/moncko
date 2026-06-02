# $bucketAuto `granularity` (preferred-number boundary rounding)

Lands: when the preferred-number granularity rounder is implemented

## Context

`internal/command/aggregate.go` `parseBucketAuto` implements `$bucketAuto`'s data-dependent bucketing
(sort by `groupBy`, ≈ even distribution, emit `{_id: {min, max}, …output}`), faithful to mongod's
`document_source_bucket_auto.cpp`.

mongod's optional `granularity` argument rounds the computed bucket boundaries to the next value in a
**preferred-number series** (`GranularityRounder`, `granularity_rounder*.cpp`): `R5`/`R10`/`R20`/`R40`/
`R80` (Renard), `1-2-5`, `E6`/`E12`/`E24`/`E48`/`E96`/`E192` (E-series), and `POWERSOF2`. With a
granularity, a boundary is `roundUp`'d, equal/in-range values are absorbed, the min of a bucket is the
previous bucket's rounded max, and groupBy must be a non-negative non-NaN number (40258/40259/40260).

## Why deferred

The rounder is a self-contained but non-trivial subsystem (each series is a sorted base set scaled by
powers of its base, with `roundUp`/`roundDown` searching the series, plus the special "max rounds to 0"
boundary handling). It is independent of the core bucketing, so `parseBucketAuto` rejects a
`granularity` argument with `CommandNotSupported` rather than computing un-rounded boundaries (which
would silently disagree with mongod).

## Demonstrated fault

`aggregate([{$bucketAuto: {groupBy: "$x", buckets: 2, granularity: "R5"}}])` runs on mongod (rounding
the boundaries to the R5 series) but is `CommandNotSupported` on moncko. The no-granularity form is
implemented and differentially verified (`TestDiffBucketAutoRapid`).

## Resolution

Implement `GranularityRounder` (the preferred-number series + roundUp/roundDown), wire it into
`parseBucketAuto`'s boundary computation (the granularity branch of mongod's
`adjustBoundariesAndGetMinForNextBucket` and `populateNextBucket`), add the 40258/40259/40260 numeric
validation, and extend `TestDiffBucketAutoRapid` to the granularity forms. Then promote this rationale
into the implementation comment and delete this issue.
