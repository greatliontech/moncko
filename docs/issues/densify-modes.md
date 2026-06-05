# $densify — deferred NumberDecimal grids

Lands: when decimal densify arithmetic can match mongod's Intel-BID rounding (rides decimal-math-ops.md)

## Context

`internal/command/densify.go` implements `$densify` (document_source_densify.cpp) as a faithful materialized
port of mongod's `$_internalDensify` streaming state machine (`stage` sorts the input by the desugar's sort
pattern, walks it maintaining a per-partition last-value table, runs `checkFirstDocAgainstRangeStart` /
`handleNeedGen` per document, then `handleSourceExhausted`). Because the table-advancement — not an explicit
coincidence check — is what suppresses a generated point at an on-step real, the port reproduces mongod's
data-dependent anchor chain and its quirks (e.g. the partitioned-`full` duplicate) byte-for-byte.

**Done** (differentially verified by `TestDiffDensify` against mongo:8.0.23 at rapid @2000): every bounds mode
(explicit / partition / full, partitioned or not, including the partitioned-`full` duplicate quirk); every
numeric type (int32 / int64 / double, including the fractional-double anchor chain); date densification with
both fixed-duration (ms…week) and calendar (month/quarter/year) units; and full parse/validation of every
Location and IDL error code (5733401/6586400/5733403/5733402/5733409/5733406/5876900/5733405/5733410/
5946800/5946802/5733404/5733408/8993000, plus runtime 5733201/6053600/5897900).

## Deferred (loud-fail CommandNotSupported 115)

- **NumberDecimal grids** — a decimal step, decimal explicit bounds, or a decimal `partition`/`full` grid
  anchor. The grid increment is `value.AddNumeric` (ericlagergren), which is a ULP off mongod's Intel-BID
  `ExpressionAdd` for decimal128 (the same gap tracked in `decimal-math-ops.md`), so a decimal grid would
  diverge. A decimal value merely passing THROUGH an integer/double grid (explicit bounds) is fine — it is
  not a grid anchor. Lands when the decimal arithmetic backend matches Intel-BID rounding (decimal-math-ops.md).

- **`maxDocs` boundary (5897900)** — the limit is enforced (default 500000) and loud-fails once a grid would
  exceed it, but the exact mongod boundary (it returns the (maxDocs+1)th generated document, then errors on
  the next pull) is not adversarially pinned; the corpus keeps grids well under the limit. A small widening
  follow-up, not a correctness gap.

## Resolution

When decimal +/− can match Intel-BID rounding (decimal-math-ops.md), drop the decimal guards in
`parseDensify`/`stage` and extend `TestDiffDensify` with a decimal corpus. At that point promote any
load-bearing rationale into `densify.go`'s doc comment and delete this file.
