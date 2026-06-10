# $median / $percentile not exposed as aggregation expressions

Lands: when $median/$percentile gain a byte-faithful quantile (the t-digest), so they can bind as $project/
$addFields expressions

## The gap

mongod exposes the quantile accumulators ALSO as aggregation expressions (ExpressionFromAccumulatorQuantile).
moncko binds every other accumulator expression — the variadic six ($sum/$avg/$min/$max/$stdDevPop/$stdDevSamp,
`internal/expr/accumulator_expr.go` `accumExpr`) and the {n, input} four ($minN/$maxN/$firstN/$lastN, the same file's
`accumNExpr`, reusing the shared `internal/accumulator` kernels) — but `$median`/`$percentile` remain
recognized-but-unimplemented as expressions (`internal/catalogue/expr.go` `unimplementedGuarantees`,
`unimplementedExprNames`), so they loud-fail `115` while the oracle computes a value (the EvidenceFailLoud
oracle-OK/moncko-unsupported contract).

The blocker is the kernel, not the expression plumbing: mongod computes `$median`/`$percentile` with a **t-digest**
(`method: "approximate"`), and matching its bytes is a precision-fidelity problem in the decimal/timelib class. (For
the small inputs a `$group` sees, no centroid is compacted and the result is the exact nearest-rank percentile —
see `internal/pipeline/group.go` `percentileAcc` — but a faithful general t-digest is the open problem; this rides
the decimal-fidelity work.)

## On resolution

Once a byte-faithful quantile kernel exists, hoist it to `internal/accumulator`, bind the
`ExpressionFromAccumulatorQuantile` parsers ({input, p, method} for $percentile; {input, method} for $median),
add region differentials, remove the two `unimplementedGuarantees`/`unimplementedExprNames` entries and the two
`failLoudUnimplementedExprFixtures` (`internal/conformance/fail_loud_fixtures_test.go`), and delete this doc.
