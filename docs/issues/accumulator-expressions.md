# Accumulator operators not exposed as aggregation expressions

Lands: when the accumulator-spelled operators ($sum/$avg/$min/$max/$stdDevPop/$stdDevSamp) are bound as
$project/$addFields expressions (reusing the $group accumulator kernels)

## The gap

`internal/catalogue/expr.go:1262` ($sum) and `:1266-1271` ($avg/$min/$max/$stdDevPop/$stdDevSamp/$median/
$percentile/$firstN/$lastN/$maxN/$minN) declare these names recognized-but-**unimplemented as expressions**:
moncko binds no expression parser, so they loud-fail `115` (the `EvidenceFailLoud` oracle-OK/moncko-unsupported
contract) — while mongod **computes a value** for `{$project: {x: {$sum: "$arr"}}}` / `{$sum: [1,2,3]}`. These
operators work in moncko today only as `$group` accumulators, not as `$project`/`$addFields` expressions.

This is the largest cluster of recognized-but-unimplemented atoms with **no decimal/timelib/geo/fts/js blocker**.

## The reusable kernels already exist

`internal/accumulator` (`Sum`/`Avg`/`Min`/`Max`/`StdDevPop`/`StdDevSamp`) holds the accumulator math moncko would
reuse — the kernels the `$group` stage already drives: `sumAcc` (mongo's split `DoubleDoubleSummation` —
int/long/double byte-exact, plus the finite-decimal split state, per `group-sum-double-summation.md`), `avgAcc`,
`minMaxAcc` (BSON total-order min/max), and `stdDevAcc` (population/sample). So the expression forms add an
expression node that folds the existing kernel over a single array/scalar operand — no new math.

## The clean subset (this issue) vs out of scope

**In scope — kernel exists, no blocker:** `$sum`, `$avg`, `$min`, `$max`, `$stdDevPop`, `$stdDevSamp`.

**Out of scope (stay loud-`115`):**
- `$firstN`, `$lastN`, `$minN`, `$maxN` — moncko has **no** `$group` accumulator for these either
  (absent from `newAccumulator`'s switch), so they need new top-N logic (pure array work, but not a kernel reuse).
- `$median`, `$percentile` — mongod computes these with a **t-digest** (`method: "approximate"`); matching its
  bytes is a precision-fidelity problem in the decimal/timelib class, not low-hanging. Leave declared loud.

## What implementing the in-scope subset requires

1. **Spec-first** — read mongod's `ExpressionFromAccumulator` / the expression-context accumulator semantics
   (`expression.cpp`, r8.0.23) before cutting. The expression form differs from the group form: `{$op: <expr>}`
   evaluates the operand and, if it is an **array**, folds the kernel over the numeric elements; a scalar number
   passes through (`$sum`/`$avg`); a non-numeric/empty yields the op's identity (`$sum`→`0`, `$avg`/`$min`/`$max`/
   stddev→`null`); `{$op: [e1,e2,…]}` is the array-literal multi-arg form. Confirm each op's exact
   empty/non-numeric/single-value behaviour against the oracle.
2. **Bind** the six expression parsers in `internal/expr` (reusing the shared `internal/accumulator` kernels —
   `Sum`/`Avg`/`Min`/`Max`/`StdDevPop`/`StdDevSamp`, the leaf package both `pipeline` and `expr` import), and remove
   their `unimplementedGuarantees` entries in `catalogue/expr.go`.
3. **Region differential** — each becomes a spine `Partition` + a per-region run on the generic `TestDiffRegions`
   driver (the region-outcome-split mechanism): a numeric-array success region (logicalOrdered/byteExact per op),
   the non-numeric/empty edges, nullish. `$sum`/`$avg`/stddev with decimal operands ride the existing accumulator's
   finite-decimal byte-exactness; the non-finite/NaN-payload decimal edge stays the agreement run's concern
   (`decimal-update-bytes.md`), not a new blocker.

## On resolution

Bind the six, drop their `unimplementedExprNames`/`unimplementedGuarantees` entries, add the region differentials,
and delete this issue doc (promoting any lasting per-op semantic rationale into the op's region comment). The
remaining `$firstN/$lastN/$minN/$maxN` and `$median/$percentile` stay declared loud and keep their own deferral.
