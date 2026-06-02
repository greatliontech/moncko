# Decimal128 arithmetic ($add/$subtract/$multiply/$divide/$mod, $inc/$mul)

Lands: when a Decimal128 arithmetic implementation (IEEE-754-2008 decimal128 add/subtract/multiply/divide/modulo with correct rounding) is available

## Context

`internal/value/arith.go` implements the int32/int64/double arithmetic mongod uses
(`expression.cpp` AddState / MultiplyState / Subtract / Divide / Mod), shared by the
expression operators ($add/$subtract/$multiply/$divide/$mod) and — when they land — the
update modifiers ($inc/$mul). It does **not** implement Decimal128 arithmetic.

## Why deferred

The Go driver's `bson.Decimal128` is an opaque `{H, L uint64}` carrier with **no
arithmetic** (only parse/`GetBytes`/`String`). moncko's value layer can compare decimals
exactly via `big.Rat` (`decimal.go`), but *arithmetic* requires producing a Decimal128
**result**, i.e. encoding a result back into decimal128 with the IEEE-754-2008 rounding
mongod uses (round-to-nearest-even, 34 significant digits, the cohort/exponent rules). A
`big.Rat`-based result would be exact for +/-/* of small magnitudes but would diverge from
mongod on rounding (notably /, and any result exceeding 34 significant digits), and there
is no stdlib decimal128. Adding a third-party decimal128 dependency needs sign-off
(CLAUDE.md Dependencies). So decimal arithmetic is a self-contained follow-up, not folded
into the int/long/double chunk.

## Current behavior (loud, never silently wrong)

- Expression operators ($add/$subtract/$multiply/$divide/$mod) return a loud
  `Unimplemented` (CommandNotSupported) when **any operand is a Decimal128** — never a
  silent wrong result.
- The arithmetic differential generator (`TestDiffArithmeticRapid`) excludes decimal (and
  date) operands, so the differential stays on the implemented int/long/double surface — a
  divergence there is a real bug, not this known gap.

## When resolved

- Implement decimal128 add/subtract/multiply/divide/modulo with mongod's rounding (a
  stdlib-only encoder, or an approved dependency).
- Drop the decimal guards in `internal/expr/arith.go`; include decimal operands in the
  arithmetic generator (and fold the arithmetic operators into the main `genExpr`).
- Promote this rationale into `expr.md` (the arithmetic section) and delete this file.

## References

- `internal/value/arith.go` (int/long/double arithmetic; the decimal-guard contract).
- `internal/expr/arith.go` (the per-operand decimal guards).
- mongo v8.0 `src/mongo/db/pipeline/expression.cpp` (AddState/MultiplyState/Subtract/Divide/Mod).
