# $sampleRate not implemented (probabilistic match predicate)

Lands: when $sampleRate is bound (desugaring to $alwaysFalse / $alwaysTrue / $expr+$rand) — rides the
landed $alwaysTrue/$alwaysFalse constant predicates (internal/query, alwaysBoolParser)

## The gap

`internal/catalogue/query.go:119` declares `$sampleRate` as `failLoud` ("sample rate"): the oracle ACCEPTS
`{$sampleRate: <p>}` in a find filter (matching each document with probability p) while moncko loud-fails `115`.

## mongod semantics (evidence)

`src/mongo/db/matcher/expression_parser.cpp:498` `parseSampleRate`:
- top-level only (`$sampleRate can only be applied to the top-level document`);
- the argument must be numeric (`BadValue` otherwise) and in `[0, 1]` (`BadValue` otherwise; NaN rejected);
- it SIMPLIFIES the boundaries: `0.0` → `$alwaysFalse`, `1.0` → `$alwaysTrue`; for `0 < p < 1` it is the
  probabilistic predicate `{$expr: {$lt: [{$rand: {}}, p]}}` evaluated per document.

## Why unblocked (but non-deterministic)

No hard blocker. The boundary cases (`0.0`/`1.0`) are deterministic constant predicates (the landed
$alwaysTrue/$alwaysFalse in internal/query). The `0 < p < 1` case is per-document RNG — moncko already models `$rand`'s
non-determinism with a dedicated evidence runner (NOT a value compare; see how `$rand` is handled in
`internal/expr` / the rand evidence in `internal/mongotest`), so the differential approach already exists.

## On resolution

Parse `{$sampleRate: <num>}` → validate numeric ∧ `[0,1]` (BadValue codes) → desugar (0 → $alwaysFalse,
1 → $alwaysTrue, else reuse the `$expr`/`$rand` path). Cover the boundary cases with a region differential and the
probabilistic case with the `$rand` non-determinism evidence approach; move it off `failLoud`; delete this doc.
