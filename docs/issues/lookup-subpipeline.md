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
