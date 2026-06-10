# $alwaysTrue / $alwaysFalse not implemented as match operators

Lands: when $alwaysTrue/$alwaysFalse are bound as top-level match operators (unblocked — pure logic)

## The gap

`internal/catalogue/query.go:117-118` declares `$alwaysFalse`/`$alwaysTrue` as `failLoud` ("constant predicate"):
the standalone oracle ACCEPTS them in a find filter while moncko loud-fails `115` (the EvidenceFailLoud
oracle-OK/moncko-unsupported contract). They are constant predicates — `$alwaysTrue` matches every document,
`$alwaysFalse` matches none.

## mongod semantics (evidence)

- `src/mongo/db/matcher/expression_always_boolean.h` — the `AlwaysTrueMatchExpression` / `AlwaysFalseMatchExpression`
  nodes (constant true/false, no path, no operands).
- `src/mongo/db/matcher/expression_parser.cpp:2247-2248` registers `{"alwaysFalse", parseAlwaysBoolean<AlwaysFalse…>}`
  and `{"alwaysTrue", parseAlwaysBoolean<AlwaysTrue…>}` in the top-level operator map. The argument MUST be the
  integer `1` (otherwise `FailedToParse`); they are top-level operators (not nested inside a field predicate).

## Why unblocked

Pure logic — a constant match node returning true/false, no data dependency, no decimal/timelib/geo/fts/js
blocker. It reuses moncko's `internal/query` pathless-operator registry (`internal/query/surface.go`); a new
constant `MatchExpr` whose `Matches` returns the constant.

## On resolution

Add the two pathless parsers (validate the argument is `1`, else `FailedToParse`) and a constant match node, move
`$alwaysFalse`/`$alwaysTrue` from `failLoud` to a bound matcher-tree row in `internal/catalogue/query.go`, add a
region differential, and delete this doc.
