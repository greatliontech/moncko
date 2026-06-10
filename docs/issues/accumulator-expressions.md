# N-accumulator and quantile operators not exposed as aggregation expressions

Lands: when $firstN/$lastN/$minN/$maxN gain a kernel and $median/$percentile gain a byte-faithful quantile
(the t-digest), so they can bind as $project/$addFields expressions

## The gap

mongod exposes several accumulators ALSO as aggregation expressions (ExpressionFromAccumulator). moncko binds
the six whose kernels exist — `$sum`/`$avg`/`$min`/`$max`/`$stdDevPop`/`$stdDevSamp` (see `internal/expr/
accumulator_expr.go`, the `accumExpr` region runs, and `internal/accumulator`) — but these remain
recognized-but-unimplemented as expressions (`internal/catalogue/expr.go` `unimplementedGuarantees`,
`unimplementedExprNames`), so they loud-fail `115` while the oracle computes a value (the EvidenceFailLoud
oracle-OK/moncko-unsupported contract):

- `$firstN` / `$lastN` / `$minN` / `$maxN` — moncko has **no** `$group` accumulator for these either (absent from
  `newAccumulator`'s switch and `internal/accumulator`), so they need new top-N logic (pure array work, not a
  kernel reuse). Their expression form is `ExpressionFromAccumulatorN` ({n, input}), distinct from the variadic
  `ExpressionFromAccumulator` the six implemented ones use.
- `$median` / `$percentile` — mongod computes these with a **t-digest** (`method: "approximate"`); matching its
  bytes is a precision-fidelity problem in the decimal/timelib class, not low-hanging. Their expression form is
  `ExpressionFromAccumulatorQuantile`.

## On resolution

For the N operators: add the top-N kernel (shared in `internal/accumulator`, used by both `$group` and the
`ExpressionFromAccumulatorN` expression), bind the four expression parsers, add region differentials, and remove
their `unimplementedGuarantees` entries. For $median/$percentile: a byte-faithful t-digest is the blocker (rides
the decimal-fidelity work). On each landing, remove the resolved names from `unimplementedExprNames` and the
`failLoudUnimplementedExprFixtures` in `internal/mongotest/fail_loud_fixtures_test.go`, and delete this doc when
the last lands.
