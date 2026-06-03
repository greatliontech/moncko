# Decimal transcendental math ops and decimal trig

Lands: when decimal transcendentals can match mongod's Intel-BID rounding

## Resolved: decimal $abs/$ceil/$floor/$sqrt/$round/$trunc are byte-exact

The math operators are implemented over int32/int64/double (`internal/expr/math.go`,
`internal/expr/trig.go`). For **decimal**, the EXACT/correctly-rounded ops now go through the
ericlagergren backend (`internal/value/decimal_math.go`) and are byte-identical to mongod
(`TestDiffDecimalMathRapid`):

- `$abs` (exact), `$ceil`/`$floor` (quantize to exponent 0, directional rounding — `quantize(NaN/±Inf)`
  → NaN, as mongod), and `$sqrt` (IEEE correctly-rounded; the cohort is restored to mongod's — an exact
  root to `floor(opExp/2)`, an inexact root padded to 34 significant digits — using a high-precision
  re-square to detect exactness, since ericlagergren's `Inexact` flag is unreliable for near-squares).
- `$round`/`$trunc` (all types) go through decimal128 `quantize` exactly as mongod's `evaluateRoundOrTrunc`
  (`value.RoundTrunc`): a `precision`-place quantize with ties-to-even (`$round`) or toward-zero
  (`$trunc`) rounding. int/long with precision≥0 pass through; an int32 result that overflows int32
  becomes a long; a double/decimal that is too coarse to express at `-precision` (quantize would overflow
  34 digits) or is ±Inf is returned unchanged; NaN → NaN. int/long and **double** results are byte-exact
  (`TestDiffRoundTruncRapid`, `compareResultsLogical` — mongod rounds a double as
  `Decimal128(double,34).quantize().toDouble()` and moncko mirrors it; quantize and the decimal↔double
  conversions are correctly-rounded, so the backends agree, and a double result doesn't carry a decimal
  exponent). **Decimal results are byte-exact only when the quantize stays within 34 significant digits**:
  an *over-precision* quantize (a large `precision` relative to the value's natural scale, e.g.
  `round(NumberDecimal("1"), 34)`) needs >34 digits, and eric vs Intel-BID then disagree on the
  trailing-zero EXPONENT (eric collapses to `"1"`, mongod expands to `"1.000…0"`) — a representation
  divergence (numerically equal), the same backend boundary as the transcendentals below. So
  `TestDiffRoundTruncRapid` bounds the precision corpus to `[-12,12]`, where every decimal value quantizes
  within 34 digits.

## Why the rest stay loud-unimplemented for decimal

The transcendentals — `$exp`, `$ln`, `$log10`, `$pow`, `$log` (arbitrary base) — and the trigonometric
family (`$sin`…`$atan2`) are **1 ULP off** mongod's Intel-BID rounding in ericlagergren (e.g.
`$exp(16.00)` → `…781450` vs mongod `…781451`; `$sin(1)` → `…302990` vs `…302991`), and computing at
higher precision then rounding does NOT fix it (verified). A 1-ULP-wrong decimal is a wrong result, not
just a cohort nicety, so these raise `CommandNotSupported` for a decimal argument rather than ship a
wrong value. The hyperbolics (`$sinh`…`$atanh`) are additionally absent from ericlagergren. No pure-Go
decimal library reproduces Intel RDFP's transcendental rounding; only Intel's own library (cgo) would.

## Demonstrated fault

`aggregate([{$project: {r: {$exp: NumberDecimal("16.00")}}}])` (or `$ln`/`$log10`/`$pow`/`$log`/any trig
over a decimal) runs on mongod and is `CommandNotSupported` on moncko. The decimal-math generator covers
only `$abs`/`$ceil`/`$floor`/`$sqrt` (and `$round`/`$trunc` via `TestDiffRoundTruncRapid`).

## Resolution

For the transcendentals/trig: either bind Intel's libbid (cgo) for byte-exact decimal, or accept a
documented value-approximate decimal mode. Then promote this rationale into the implementation comments
and delete this issue.
