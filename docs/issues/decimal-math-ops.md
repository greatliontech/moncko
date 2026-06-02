# Decimal math operators (+ `$round`/`$trunc`)

Lands: when a decimal128 transcendental/quantize library is available

## Context

The math expressions ($abs/$ceil/$floor/$sqrt/$exp/$ln/$log10/$log/$pow and the trigonometric family
— expression.cpp, expression_trigonometric.h) are implemented over int32/int64/double in
`internal/expr/math.go`. mongod has a **separate decimal128 path** for each: `Decimal128::toAbs`
(`$abs`), `quantize` (`$ceil`/`$floor`), `squareRoot`/`exponential`/`naturalLogarithm`/`logarithm`/
`power` (`$sqrt`/`$exp`/`$ln`/`$log10`/`$log`/`$pow`), and the per-function `decimalFunc()` (`sin()`,
`cosh()`, …) for trig — producing a **decimal result** with decimal128 precision.

Go's `math` package and the BSON driver expose **no decimal128 transcendental or quantize** functions
(mongod uses Intel's RDFP library). moncko's `value.Decimal` only supports exact rational
comparison/decode (`internal/value/decimal.go`), not these operations.

## Why deferred

A decimal argument to any of these operators is **loud-unimplemented** (`mathDecimalUnimplemented` →
`CommandNotSupported`) rather than a value/double approximation, because:

- coercing decimal→double→compute→double would return a **double**, not the **decimal** mongod returns
  (a type divergence, not just precision), and
- the exact decimal results (`$abs` via sign-flip, `$ceil`/`$floor`/`$round`/`$trunc` via decimal
  quantize) would still be subject to the decimal128 cohort/exponent byte-fidelity gap already tracked
  in `decimal-update-bytes.md`.

**`$round` and `$trunc` are deferred entirely** (loud-unimplemented for all types), because mongod
computes them through decimal128 `quantize` **even for double and the precision form** (`double` →
`Decimal128(d, kRoundTo34Digits).quantize(10^-p, mode).toDouble()`, `evaluateRoundOrTrunc`); only the
no-rounding integer cases (`int`/`long`, precision ≥ 0) bypass it. Matching the double/precision cases
needs the same quantize, so they share this deferral.

The int32/int64/double paths of the other operators are implemented and differentially verified
(`TestDiffMathRapid`, `TestDiffTrigRapid`), with a relative tolerance on the transcendental results
(libm vs Go `math` differ by at most a few ULPs).

## Demonstrated fault

`aggregate([{$project: {r: {$abs: NumberDecimal("-1.5")}}}])` (or any math op over a decimal, or any
`$round`/`$trunc`) runs on mongod and is `CommandNotSupported` on moncko. The generators exclude
decimal from the math operators and do not emit `$round`/`$trunc`.

## Resolution

Add a decimal128 math facility to `internal/value` (exact toAbs + a quantize for ceil/floor/round/
trunc, and the transcendental functions — likely by wrapping a decimal library, since math/big has no
decimal128 transcendentals), wire the decimal branch of each math operator and implement `$round`/
`$trunc`, remove them from `unimplementedExprOps`, and extend the math/trig differentials to decimal
(coordinating with `decimal-update-bytes.md` for byte fidelity). Then promote this rationale into the
implementation comment and delete this issue.
