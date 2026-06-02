# Aggregate `$switch`/`$cond` no-match SBE error code (7158303 vs classic 40066)

Lands: when an explicit no-default `$switch` in an aggregate $group/$project/$addFields is exercised

## Context

mongod has two expression engines: the classic interpreter and SBE. A `$switch` (or `$cond`,
structurally identical) that finds no matching branch and has no default reports **different error
codes** depending on which engine evaluates it:

- classic interpreter (match-context `$expr` in find/delete/update): **40066**
  (`expression.cpp` `ExpressionSwitch`).
- SBE (aggregate pipeline expressions — `$group`/`$project`/`$addFields`/…): **7158303**
  (`sbe_stage_builder_expression.cpp` `visitConditionalExpression`).

moncko has a single expression engine (`internal/expr`), whose `$switch` emits **40066** everywhere
(`internal/expr/operators.go`). That matches mongod on the match path (verified on the delete path),
but diverges from mongod's SBE path inside an aggregate pipeline, where mongod reports 7158303.

## Handled today

`$bucket` desugars to a `$group` over a `$switch` on the boundaries; its common no-`default`
out-of-range case hits this. `internal/command/aggregate.go` `parseBucket` therefore remaps the group
stage's 40066 to 7158303 (the SBE code), so `$bucket` matches mongod
(`TestDiffBucketRapid`).

## Demonstrated fault (untested, pre-existing)

An **explicit** no-default `$switch` in an aggregate stage other than `$bucket`, e.g.
`aggregate([{$project: {x: {$switch: {branches: [{case: false, then: 1}]}}}}])` or a `$group` whose
`_id`/accumulator uses such a `$switch`, reports 40066 on moncko but **7158303** on mongod. The
existing $switch differential corpus avoids this by always supplying a `default`, so it is not
currently exercised.

## Resolution

Distinguish the engine context at the `$switch` no-match site — thread an "aggregate/SBE" flag through
`expr.EvalCtx` (set by the aggregate stages, left unset by the match path) so `switchExpr.Eval` reports
7158303 in the aggregate path and 40066 in the match path — then drop the `parseBucket` remap (fold its
rationale into the `$switch` code) and extend the `$switch` corpus to a no-default case inside
`$project`/`$group`. Until then, the only aggregate path that reaches a no-match `$switch` is `$bucket`,
which is handled.
