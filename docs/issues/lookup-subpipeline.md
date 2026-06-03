# $lookup sub-pipeline form (`let` / `pipeline`)

Lands: when a correlated variable scope can be threaded through a sub-pipeline's expression evaluation

## Context

`internal/command/aggregate.go` `parseLookup` implements the **equality form** of `$lookup`
(`{from, localField, foreignField, as}`) — a left outer equi-join, faithful to mongod's
`createMatchStageJoinObj` (build `{foreignField: {$eq|$in: <localValues>}}` per input document and
collect the matches into `as`).

mongod's `$lookup` has a second, **correlated sub-pipeline** form
(`{from, let: {<var>: <expr>}, pipeline: [<stage>…], as}`, optionally combined with
`localField`/`foreignField`). For each input document it:

1. evaluates each `let` expression against the input document, binding the results as `$$<var>`;
2. runs `pipeline` over the foreign collection with those variables in scope (referenced via
   `$$<var>` inside the sub-pipeline's `$match: {$expr: …}` and other expressions);
3. collects the sub-pipeline's output into `as`.

This is **correlated**: the variable bindings change per input document, so the sub-pipeline cannot be
a single pre-compiled `stageFn` evaluated once — its expressions need a per-document variable scope.

## Why deferred

moncko's pipeline stages are compiled to `stageFn func([]bson.Raw) ([]bson.Raw, error)` closures that
build their own `expr.EvalCtx{Root: doc}` internally (e.g. `query`'s `$expr` → `exprMatch.Matches`
constructs the context with no external variables). A `$$var` reference fails **at parse** today
(`expr.Parse` validates variable names and rejects an undeclared one), and even once declared there is
no channel to inject the per-input-document values into the sub-pipeline's expression evaluations.

Implementing the form faithfully requires a **variable-scope mechanism** threaded query→expr→stage
(analogous to the positional-`$` `posRecorder` threading, but for `expr.EvalCtx` variables): declare
the `let` names during sub-pipeline parse, then bind their per-document values into the `EvalCtx` the
sub-pipeline's stages evaluate against. That is a distinct cross-layer change, so the sub-pipeline form
is loud-unimplemented (`CommandNotSupported`) until the scope mechanism lands; `parseLookup` rejects a
`let` or `pipeline` argument rather than silently ignoring it.

## Demonstrated fault

`aggregate([{$lookup: {from: "other", let: {v: "$a"}, pipeline: [{$match: {$expr: {$eq: ["$b", "$$v"]}}}], as: "j"}}])`
runs on mongod (joining each input document's `a` to foreign documents whose `b` equals it) but is
`CommandNotSupported` on moncko. The equality form
(`{$lookup: {from: "other", localField: "a", foreignField: "b", as: "j"}}`) is implemented and
differentially verified (`TestDiffLookupRapid`).

## Resolution

Build the correlated variable scope, implement the `let`/`pipeline` form against it, and extend
`TestDiffLookupRapid` (or a new test) to cover the sub-pipeline form. Then promote this rationale into
the `$lookup` implementation comment and delete this issue.

### Designed mechanism (Spec-first, pending implementation)

mongod keeps the `let` bindings in a **mutable `Variables` store in the shared `ExpressionContext`**:
the names are fixed in the `VariablesParseState` at parse, and the values are re-set per input document
before each sub-pipeline execution; every expression in the sub-pipeline reads the shared store. The
faithful moncko port is a per-run variable **cell** declared at parse and re-bound per input document:

1. **`expr` package** — add `expr.Vars` (a cell holding the declared names + the current per-document
   `*scope`), `expr.ParseInScope(rv, declaredNames)` (seeds `parseCtx.vars` so `$$v` validates), and
   `(*EvalCtx).WithVars(*Vars)` (sets `EvalCtx.vars` to the cell's current scope; `$let`/`$map` still
   chain onto it). A nil cell is "no variables" (every existing call site is unchanged).
2. **`query` package** — thread a parse context carrying `*expr.Vars` through `Parse`/`parsePathless`/
   the `$and`/`$or`/`$nor` recursion (query's matcher parse is currently un-threaded free functions —
   this is the bulk of the change). The `$expr` case parses via `expr.ParseInScope` and the resulting
   `exprMatch` **captures the cell**; `exprMatch.Matches` evaluates with `EvalCtx{Root: doc}.WithVars(cell)`.
   `Matches`/`stageFn` signatures do NOT change — the cell is captured at parse, read at run.
   CAUTION: `query.Matches` is shared by find/update/delete/findAndModify — keep the nil-cell path
   byte-identical (regression risk).
3. **`command` package** — `pipeCtx.vars *expr.Vars` (nil at top level), threaded through
   `parseStage` into the expression-bearing stage parsers (`$project`/`$addFields`/`$set` reshape,
   `$group`, `$replaceRoot`/`$replaceWith`, and the `$match` matcher via `query.ParseInScope`). Each
   `&expr.EvalCtx{Root: doc}` in those stages becomes `…WithVars(pc.vars)`. A `$$v` in a stage that is
   NOT var-threaded would silently mis-evaluate, so either thread ALL expression-bearing stages or
   loud-fail (CommandNotSupported) a correlated sub-pipeline containing an un-threaded expression stage
   (bucket/facet/nested-$lookup/$unionWith) — never a silent divergence.
4. **`$lookup` let/pipeline** — parse `let` exprs against the OUTER (top-level) scope; build a `*Vars`
   cell with the `let` names; parse the sub-pipeline with `pipeCtx{…, vars: cell}`. At run, per input
   doc D: eval the `let` exprs against `EvalCtx{Root: D}`, `cell.Bind(...)`, run the sub-pipeline over
   the foreign collection, collect into `as`. Safe to mutate the cell because the sub-pipeline runs
   sequentially per input doc (moncko aggregates single-threaded — assert this assumption holds).
   Validation: `from`+`as` required; `let`/`pipeline` parse like `$unionWith`'s pipeline;
   `localField`/`foreignField` may combine with `let`/`pipeline` (an extra equi-join `$match` prepended).
