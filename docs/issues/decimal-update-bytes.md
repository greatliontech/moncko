# Byte-exact decimal128 results for stored/output contexts ($inc/$mul, $project)

Lands: when a decimal128 result is stored or returned (byte-observable) — i.e. when $inc/$mul over a
decimal field, or $project/aggregate emitting a computed decimal, is implemented

## Context

`internal/value/decimal_arith.go` reproduces mongod's decimal128 arithmetic on the **value** (the
big.Rat comparison): `decFromRat` rounds an exact rational to 34 significant digits round-ties-to-even
and encodes it via `bson.ParseDecimal128`. That is exactly right for `$expr` arithmetic, which is only
ever **comparison-observable** (the result feeds a `$eq`/`$lt`/… and is compared by value).

It is NOT byte-exact. mongod's Intel BID library produces a result with a specific IEEE-754-2008
**cohort/exponent** (the "preferred exponent" per operation): e.g. `1.0 + 2` is stored as `3.0`
(coefficient 30, exponent −1), whereas `decFromRat(3)` produces the normalized 34-digit form
(coefficient 3·10³³, exponent −33) — the same value, different bytes.

## Why it matters for $inc/$mul (and $project)

Those operators STORE (or output) the decimal result, and the differential compares the stored
decimal128 **bytes**. So decimal `$inc`/`$mul` would diverge on the cohort even though the value is
correct. Hence `TestDiffUpdateArithRapid` keeps decimal out of its corpus; `$inc`/`$mul` are implemented
and verified byte-exact for int/long/double only.

## When resolved

Implement decimal128 arithmetic on the (sign, coefficient, exponent) representation with the IEEE
preferred-exponent rules per operation (a port of the BID semantics on `math/big.Int` coefficients), so
the encoded result matches mongod byte-for-byte; then include decimal in the `$inc`/`$mul` (and
`$project`) generators. Promote the rationale into `expr.md` and delete this file.

## References

- `internal/value/decimal_arith.go` (`decFromRat` — value-exact, not cohort-exact).
- `internal/update/apply.go` (`$inc`/`$mul`).
- mongo v8.0 `src/mongo/platform/decimal128.cpp` (Intel BID; preferred-exponent behavior).
