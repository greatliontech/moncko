# $densify — deferred bounds modes / value types

Lands: incrementally (the $densify build chunks 2–5)

## Context

`internal/command/densify.go` implements `$densify` (document_source_densify.cpp). $densify is sugar that
mongod desugars to `[$sort(partitionFields…, field), $_internalDensify]`; the internal stage generatively
fills gaps in a numeric/date `field` on a step grid, per partition. moncko materializes the stream and
emits, per partition, `realDocs ∪ {grid chain within bounds, suppressing grid points coincident
(ValueComparator) with a real doc}`, then sorts by the desugar's sort pattern. The grid is a chain of
`ExpressionAdd` increments replayed byte-exactly with `value.AddNumeric`.

The **full parse and validation** (every Location and IDL error code — 5733401/6586400/5733403/5733402/
5733409/5733406/5876900/5733405/5733410/5946800/5946802/5733404/5733408/8993000, plus the runtime
5733201/6053600/5897900) is implemented for ALL modes. **Done:** explicit INTEGER bounds (chunk 1),
`bounds: "partition"` for any non-decimal type (chunk 2 — anchored at the real min, no rangeStart
decrement, so doubles are byte-exact too), NON-partitioned `bounds: "full"` for integers (chunk 3 — the
sole partition's min IS the global min), and DATE densification with FIXED-duration units (millisecond …
week) across all three working modes (chunk 4 — fixed units are pure ms arithmetic, so the grid `dateAdd`
chain is byte-exact and the anchor is invertible). Differentially verified by `TestDiffDensify`. Only the
**execution** of the modes below remains.

## Deferred (loud-fail CommandNotSupported 115 at parse, after full validation)

- **PARTITIONED `bounds: "full"`** — has a streaming quirk the materialized grid model cannot reproduce: a
  partition first seen AFTER the global min is established is tracked at `globalMin - step` (the
  `checkFirstDocAgainstRangeStart` "between globalMin and globalMin+step" branch stores `globalMin.decrement`
  without advancing past the real doc), so the finish pass `finishDensifyingPartitionedInputHelper`
  regenerates the WHOLE global grid for it — DUPLICATING that partition's own on-grid real docs (a real doc
  and a generated doc at the same value both appear). Reproducing it byte-exactly needs a faithful
  per-partition streaming state-machine simulation, not the grid-minus-coincident-reals collapse. The
  desugar sort also drops the partition fields for full (full reorders across partitions). (chunk 3b)
- **CALENDAR-unit densification** (`unit` in {month, quarter, year}) — these have a variable-length,
  NON-invertible `dateAdd`, so the explicit/full anchor chain `increment(decrement(anchor))` diverges from
  `anchor` (same path-dependence as non-integer numeric bounds); for 'partition' bounds a calendar unit is
  byte-exact (pure increment from the real min, no decrement) but is currently loud-failed for all modes
  uniformly to keep test==ship. Implement partition-calendar first (free), then explicit/full-calendar with
  the path-exact first-grid-value distinction. The fixed-duration units (week and smaller) are done. (chunk 5)
- **Double / decimal explicit bounds** — explicit `[lo, hi]` where the type is double or decimal. The grid's
  FIRST value is path-dependent in mongod: the gap-at-front / kNeedGen path uses `increment(decrement(lo))`
  while the empty-input / all-below-lo finish path uses `lo` exactly (via the `minOverride`). For integers
  these coincide (`incr(decr(lo)) == lo`), so chunk 1 is byte-exact; for doubles they differ by up to a ULP
  and propagate through the whole chain. Decimal additionally rides decimal-math-ops.md (ericlagergren is
  1 ULP off mongod). Implement with the path-exact first-value distinction. (chunk 5)
- **Decimal in 'partition'/'full' bounds** — a decimal step (loud-failed at parse) or a decimal grid anchor
  (the partition/global min — loud-failed at runtime) would diverge by a ULP (ericlagergren, decimal-math-ops.md).
  (chunk 5, or rides decimal-math-ops.md permanently)
- **`maxDocs` boundary (5897900)** — the limit is enforced (default 500000), but the exact mongod boundary
  (it returns the (maxDocs+1)th generated document, THEN errors on the next pull) is only adversarially
  pinned in the widening pass. (chunk 5)

## Resolution

Implement each mode/type per the chunk plan; extend `TestDiffDensify` to cover it; drop the corresponding
loud-fail guard in `parseDensify`. On the last landing, promote the load-bearing rationale (the grid
characterization, the chain-A/B first-value subtlety) into `densify.go`'s doc comment and delete this file.
