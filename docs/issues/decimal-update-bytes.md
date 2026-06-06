# Residual decimal128 byte gaps (double→decimal coercion)

Lands: when the remaining decimal byte gaps below are closed

## Resolved: +, −, ×, ÷ are byte-exact

`internal/value/decimal_arith.go` now computes decimal `+ − × ÷` via
`github.com/ericlagergren/decimal` under `Context128`, converting at the `Decimal{H,L}` boundary
through the bson BID codec (string round-trip). ericlagergren preserves mongod's Intel-BID result
cohort (coefficient AND exponent) for those four, with one rescue: division re-quantizes an exact
quotient up to the IEEE preferred scale (`exp(a)−exp(b)`), since ericlagergren reduces to the shortest
form (e.g. `1.50/1` → `"1.50"`, not `"1.5"`). `TestDiffArithRegions` (the byteExact `decimal+int/long`
region run) byte-verifies this in `$project` over decimal/int operands. `$inc`/`$mul` reuse the same `SafeAdd`/`SafeMul`→`decBinAdd`/
`decBinMul`, so their stored result bytes are byte-exact too.

## Resolved: decimal `$inc`/`$mul` modified-count

`value.Identical` now mirrors `SafeNum::isIdentical` for Decimal128: same decimal type, numeric equality
by value/cohort-insensitive compare, and NaN not identical to itself. `TestDiffUpdateArithDecimalRapid`
byte-verifies decimal/int/long `$inc`/`$mul` results and `nModified` against the oracle while still
excluding the double→decimal coercion gap below.

## Resolved: `$mod` cohort

`decBinMod` remains on `math/big` for the quotient/remainder value because ericlagergren's `Context.Rem`
is the GDA remainder, which signals `DivisionImpossible`→NaN when the integer quotient exceeds 34 digits
(for example, `1e34 mod 1`), while mongod's `bid128_fmod` is exact at any magnitude. The encoder now
matches the vendored Intel BID source: finite remainders are rendered at
`min(exponent(lhsDecimal), exponent(rhsDecimal))` with the dividend sign, and an infinite divisor returns
the already decimal-coerced dividend. `TestDiffArithRegions` byte-verifies `$mod` with the
other decimal arithmetic operators for decimal/int/long operands.

## Remaining gaps

1. **double→decimal coercion.** A double operand mixed into an expression/update decimal op is coerced
   at 15 significant digits; `$group`'s decimal combine uses `DoubleDoubleSummation::getDecimal()` at 34
   digits. Finite `$group` cases are byte-exact, but mongod's Intel BID assigns a **non-contractual NaN
   payload** (`…0800000000000000`) when converting a double-derived NaN (an explicit double NaN, or
   `DoubleDoubleSummation`'s `_special` becoming NaN after `+Inf`/`-Inf` cancellation). So double⊕decimal
   expression/update results and mixed decimal + double-derived-NaN `$group` results are not
   byte-compared (their VALUE is covered by non-byte differentials); the byte tests use decimal/int/long
   operands or finite / one-sided infinite doubles only.

## References

- `internal/value/decimal_arith.go` (ericlagergren `+−×÷`; exact `decBinMod` value plus `bid128_fmod` cohort encoder).
- `internal/value/codec.go` (`Identical` — SafeNum identity, including Decimal128).
- mongo r8.0.23 `src/mongo/platform/decimal128.cpp` (Intel BID; preferred-exponent + fmod).
