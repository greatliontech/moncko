# ValidateN double-coerces 'n' instead of mirroring coerceToLong (out-of-int64-range / >2^53 edges)

Lands: when `accumulator.ValidateN` validates 'n' with mongod's type-aware `coerceToLong` semantics
(accumulator_multi.cpp AccumulatorN::validateN) instead of `int64(value.CoerceToDouble(n))`

## The gap

`internal/accumulator/ValidateN` (shared by the N-accumulator expressions $minN/$maxN/$firstN/$lastN and by
`$setWindowFields`'s window N / top-bottom functions — `internal/pipeline/window.go` `validateWindowN` delegates
to it) checks 'n' as:

```go
f := value.CoerceToDouble(v)
n := int64(f)
if float64(n) != f { return CodeNAccNNotIntegral /* 5787903 */ }
```

mongod's `validateN` instead calls `input.coerceToLong()` (with the integral cross-check `n == coerceToDouble()`).
`coerceToLong` is **type-aware** and range-checked, so it diverges from `int64(CoerceToDouble(v))` at two edges:

- **Out of int64 range** — `n = Double(1e19)`: mongod's `coerceToLong` raises **31109** ("Can't coerce out of
  range value … to long"); moncko's `int64(1e19)` saturates (Go-implementation-defined), then `float64(n) != f`
  → returns **5787903**. Divergent error code.
- **Long past 2^53** — `n = NumberLong(9007199254740993)` (2^53+1): mongod keeps it as the exact long; moncko
  routes through `CoerceToDouble` (→ 9007199254740992.0) and accepts an off-by-one 'n'. Both accept; the result
  differs only if that off-by-one lands on an array-length boundary (for the typical n ≫ len case, identical).

This is **pre-existing** — the body is byte-identical to the hoisted `validateWindowN` (it reproduces on the
window path at HEAD), not introduced by the N-expression binding, and the N-expression differential does not
generate these magnitudes (its 'n' candidates are small).

## On resolution

Give `internal/value` a `CoerceToLong` that mirrors mongod's range-checked `coerceToLong` (raising the
out-of-range condition the caller maps to 31109), and have `ValidateN` use it: numeric → CoerceToLong (31109 on
overflow) → cross-check `n == coerceToDouble` (5787903) → `n > 0` (5787908). Add the out-of-range / >2^53 cases to
the N-expression agreement run and the window N differential, then delete this doc.
