# Decimal transcendental math ops, decimal trig, and `$round`/`$trunc`

Lands: when decimal transcendentals can match mongod's Intel-BID rounding (and $round/$trunc land)

## Resolved: decimal $abs/$ceil/$floor/$sqrt are byte-exact

The math operators are implemented over int32/int64/double (`internal/expr/math.go`,
`internal/expr/trig.go`). For **decimal**, the EXACT/correctly-rounded ops now go through the
ericlagergren backend (`internal/value/decimal_math.go`) and are byte-identical to mongod
(`TestDiffDecimalMathRapid`):

- `$abs` (exact), `$ceil`/`$floor` (quantize to exponent 0, directional rounding — `quantize(NaN/±Inf)`
  → NaN, as mongod), and `$sqrt` (IEEE correctly-rounded; the cohort is restored to mongod's — an exact
  root to `floor(opExp/2)`, an inexact root padded to 34 significant digits — using a high-precision
  re-square to detect exactness, since ericlagergren's `Inexact` flag is unreliable for near-squares).

## Why the rest stay loud-unimplemented for decimal

The transcendentals — `$exp`, `$ln`, `$log10`, `$pow`, `$log` (arbitrary base) — and the trigonometric
family (`$sin`…`$atan2`) are **1 ULP off** mongod's Intel-BID rounding in ericlagergren (e.g.
`$exp(16.00)` → `…781450` vs mongod `…781451`; `$sin(1)` → `…302990` vs `…302991`), and computing at
higher precision then rounding does NOT fix it (verified). A 1-ULP-wrong decimal is a wrong result, not
just a cohort nicety, so these raise `CommandNotSupported` for a decimal argument rather than ship a
wrong value. The hyperbolics (`$sinh`…`$atanh`) are additionally absent from ericlagergren. No pure-Go
decimal library reproduces Intel RDFP's transcendental rounding; only Intel's own library (cgo) would.

## `$round`/`$trunc` (deferred for all types)

mongod computes `$round`/`$trunc` through decimal128 `quantize` **even for double and the precision
form** (`evaluateRoundOrTrunc`); only the no-rounding integer cases bypass it. They are loud-unimplemented
for every type pending that quantize path (the decimal128 quantize machinery now exists in
`decimal_math.go`, so this is mostly a wiring + double-path task).

## Demonstrated fault

`aggregate([{$project: {r: {$exp: NumberDecimal("16.00")}}}])` (or `$ln`/`$log10`/`$pow`/`$log`/any trig
over a decimal, or any `$round`/`$trunc`) runs on mongod and is `CommandNotSupported` on moncko. The
decimal-math generator covers only `$abs`/`$ceil`/`$floor`/`$sqrt`.

## Resolution

For the transcendentals/trig: either bind Intel's libbid (cgo) for byte-exact decimal, or accept a
documented value-approximate decimal mode. For `$round`/`$trunc`: wire the existing decimal128 quantize
through the double/precision paths. Then promote this rationale into the implementation comments and
delete this issue.
