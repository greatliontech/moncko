# $lookup correlated sub-pipeline — un-threaded expression stages

Lands: when a nested-sub-pipeline / desugaring stage needs the enclosing $lookup's correlated variables

## Context

`internal/command/aggregate.go` implements `$lookup`'s correlated sub-pipeline form (`let`/`pipeline`,
including the combined `localField`/`foreignField`+`pipeline` form): per input document the `let`
expressions are evaluated against that document, bound into an `expr.Vars` cell (the faithful
single-threaded collapse of mongod's mutable `ExpressionContext` `Variables`, re-set per input doc by
`resolveLetVariables`), and the sub-pipeline runs over the foreign collection with those `$$vars` in
scope. The cell is threaded — at parse via `expr.ParseWith` / `query.ParseInScope`, at eval via
`(*expr.EvalCtx).WithVars` — through the expression-bearing stages that evaluate it directly:
`$match` (`$expr`), `$project`/`$addFields`/`$set`, `$replaceRoot`/`$replaceWith`, and `$group`
(including the N/`$top`/`$bottom`/`$percentile` accumulator arguments and the per-group `n`).
Differentially verified against mongo:8.0 by `TestDiffLookupPipelineRapid`.

## Deferred

The remaining expression-bearing stages do NOT yet thread the cell. Inside a correlated sub-pipeline
(`pc.vars != nil`) they loud-fail `CommandNotSupported` (115) — `parseStage`'s `correlatedUnsupported`
guard — rather than build an `EvalCtx` without the cell and resolve `$$var` to Missing (a silent
divergence the invariant forbids). At the top level (`pc.vars == nil`) every one of them runs
normally; only their *correlated* variant is deferred:

- **`$unionWith` / `$facet` / nested `$lookup` / `$graphLookup`** — these embed their own child
  sub-pipeline or traversal. Faithful correlation requires the outer `let` vars to remain visible inside
  the nested context (mongod's scopes nest), i.e. threading the cell through `parseUnionWith`/
  `parseFacet`/`parseLookup` into their recursive `parsePipeline` and through `parseGraphLookup`'s
  `startWith` (`expr.ParseWith(.., pc.vars)`) + `restrictSearchWithMatch` (`query.ParseInScope`), plus
  deciding how a nested `$lookup`'s own `let` composes with the outer scope. A distinct nested-scope
  feature, not a one-line thread.
- **`$bucket` / `$bucketAuto`** — `$bucket` desugars to a `$group` over a `$switch` (`parseBucket`
  builds a value tree, then `parseGroup`); `$bucketAuto` evaluates `groupBy` and the output
  accumulators directly. Threading the cell through their bespoke desugar/accumulator construction is
  separable work.
- **`$fill`** — desugars to a `$setWindowFields` (method fields) plus an `$addFields` (value fields);
  `parseFill` builds the two spec objects and delegates. The `$addFields` half already threads the cell
  (`parseAddFields(.., pc.vars)`), but `parseSetWindowFields` does not, so a `$$outerVar` in a `$fill`
  `partitionBy` or `value` expression would resolve to Missing in the window half. Threading requires
  `$setWindowFields` to accept and thread the cell first; until then the whole stage loud-fails inside a
  correlated sub-pipeline.
- **`$redact`** — parses its expression with its OWN `expr.Vars` cell (the `$$DESCEND`/`$$PRUNE`/
  `$$KEEP` sentinels). Correlation would require composing the outer `let` cell with that redact cell;
  until then a `$$outerVar` in a redact expression would fail parse (17276), so the whole stage
  loud-fails inside a correlated sub-pipeline.

The no-expression stages (`$sort`/`$limit`/`$skip`/`$count`/`$unset`/`$unwind`) cannot reference
`$$var`, so they are unaffected and run normally in a correlated sub-pipeline.

## Demonstrated fault

`aggregate([{$lookup: {from: "f", let: {v: "$a"}, pipeline: [{$bucket: {groupBy: "$$v", boundaries: [0,5,10]}}], as: "j"}}])`
runs on mongod (bucketing the foreign documents by the per-input-document value of `$$v`) but is
`CommandNotSupported` (115) on moncko. The threaded forms — e.g.
`pipeline: [{$group: {_id: "$$v", n: {$sum: 1}}}]` or `[{$match: {$expr: {$eq: ["$b", "$$v"]}}}]` —
are implemented and differentially verified.

## Resolution

Thread the `expr.Vars` cell through the nested-sub-pipeline stages (`$unionWith`/`$facet`/`$lookup`,
resolving nested-scope composition) and the desugaring stages (`$bucket`/`$bucketAuto`/`$fill` — the
last via threading `parseSetWindowFields`), then extend
`TestDiffLookupPipelineRapid` to cover them and drop them from `correlatedUnsupported`. On landing,
promote any load-bearing rationale into the relevant stage's code comment and delete this file.
