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
5733201/6053600/5897900) is implemented for ALL modes; only the **execution** of the modes below is
deferred. Differentially verified for explicit integer bounds by `TestDiffDensify`.

## Deferred (loud-fail CommandNotSupported 115 at parse, after full validation)

- **`bounds: "partition"`** — densify each partition over its own [min, max). The per-partition min/max is
  the only delta over the explicit machinery. (chunk 2)
- **`bounds: "full"`** — densify every partition over the GLOBAL [min, max] (max inclusive), grid anchored
  at the global min; the desugar sort drops the partition fields (full reorders across partitions), so the
  output is globally densify-ordered with partitions interleaved. (chunk 3)
- **Date (`unit`) densification** — `range.unit` present (a date field/bounds): the grid increments by
  calendar `dateAdd` (value.DateAddMillis) instead of `AddNumeric`, and `DensifyValue` carries a Date vs a
  number. Spans all three bounds modes. (chunk 4)
- **Double / decimal explicit bounds** — explicit `[lo, hi]` where the type is double or decimal. The grid's
  FIRST value is path-dependent in mongod: the gap-at-front / kNeedGen path uses `increment(decrement(lo))`
  while the empty-input / all-below-lo finish path uses `lo` exactly (via the `minOverride`). For integers
  these coincide (`incr(decr(lo)) == lo`), so chunk 1 is byte-exact; for doubles they differ by up to a ULP
  and propagate through the whole chain. Decimal additionally rides decimal-math-ops.md (ericlagergren is
  1 ULP off mongod). Implement with the path-exact first-value distinction. (chunk 5)
- **`maxDocs` boundary (5897900)** — the limit is enforced (default 500000), but the exact mongod boundary
  (it returns the (maxDocs+1)th generated document, THEN errors on the next pull) is only adversarially
  pinned in the widening pass. (chunk 5)

## Resolution

Implement each mode/type per the chunk plan; extend `TestDiffDensify` to cover it; drop the corresponding
loud-fail guard in `parseDensify`. On the last landing, promote the load-bearing rationale (the grid
characterization, the chain-A/B first-value subtlety) into `densify.go`'s doc comment and delete this file.
