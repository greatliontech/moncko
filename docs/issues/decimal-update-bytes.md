# Residual decimal128 byte gaps ($mod cohort, double→decimal coercion, $inc/$mul modified-count)

Lands: when the remaining decimal byte/semantics gaps below are closed

## Resolved: +, −, ×, ÷ are byte-exact

`internal/value/decimal_arith.go` now computes decimal `+ − × ÷` via
`github.com/ericlagergren/decimal` under `Context128`, converting at the `Decimal{H,L}` boundary
through the bson BID codec (string round-trip). ericlagergren preserves mongod's Intel-BID result
cohort (coefficient AND exponent) for those four, with one rescue: division re-quantizes an exact
quotient up to the IEEE preferred scale (`exp(a)−exp(b)`), since ericlagergren reduces to the shortest
form (e.g. `1.50/1` → `"1.50"`, not `"1.5"`). `TestDiffDecimalArithBytesRapid` byte-verifies this in
`$project` over decimal/int operands. `$inc`/`$mul` reuse the same `SafeAdd`/`SafeMul`→`decBinAdd`/
`decBinMul`, so their stored result bytes are byte-exact too.

## Remaining gaps

1. **`$mod` cohort.** `decBinMod` stays on `math/big` (ericlagergren's `Context.Rem` is the GDA
   remainder, which signals `DivisionImpossible`→NaN when the integer quotient exceeds 34 digits, e.g.
   `1e34 mod 1`, whereas mongod's `bid128_fmod` is exact at any magnitude). The remainder is
   value-exact but encoded via `decFromRat`'s normalized 34-digit cohort, which does not match mongod's
   fmod cohort. (To close: derive fmod's preferred exponent and re-quantize, like division.)

2. **double→decimal coercion.** A double operand mixed into a decimal op is coerced at 15 significant
   digits; mongod's Intel BID assigns a **non-contractual NaN payload** (`…0800000000000000`) when
   converting a double NaN, and a specific 15-digit cohort. So double⊕decimal results are not
   byte-compared (their VALUE is covered by `TestDiffArithmeticRapid`); the byte tests use decimal/int
   operands only.

3. **decimal `$inc`/`$mul` modified-count.** `value.Identical` (codec.go) falls back to byte equality
   for decimal, so a decimal-NaN `$inc 0` is reported unmodified (`nModified=0`), but mongod's
   `SafeNum::isIdentical` treats NaN as non-identical → modified. (Pre-existing; surfaced when decimal
   is allowed through `$inc`/`$mul`. To close: make `Identical` treat decimal NaN as non-identical, like
   double, then add decimal to the `$inc`/`$mul` byte generator.)

## References

- `internal/value/decimal_arith.go` (ericlagergren `+−×÷`; `decBinMod`/`decFromRat` on math/big).
- `internal/value/codec.go` (`Identical` — decimal modified-count fallback).
- mongo v8.0 `src/mongo/platform/decimal128.cpp` (Intel BID; preferred-exponent + fmod).
