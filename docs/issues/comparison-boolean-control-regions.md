# Comparison / boolean / control operators — region declaration

Lands: when the bucket-3 attribution question (below) is decided. **Buckets 1 + 2 are LANDED** — comparison
(`$eq/$ne/$lt/$lte/$gt/$gte/$cmp`) and boolean (`$and/$or/$not`) are now a single byteExact "any type"
region (`catalogue.ComparisonBooleanPartitions`) driven by `TestDiffComparisonRegions` /
`TestDiffBooleanRegions`, conformance-green at 1000 checks. Only bucket 3 (control/`$expr` stay tree-covered)
and its attribution sub-question remain.

These expr operators are currently **bare** (`exprAtom` with no guarantee rows) — they had no standalone
`TestDiffXRapid` to migrate in §11.5, so they fell outside the partition migration. They are exercised
today only as sub-nodes of the genExpr **expression-tree** differentials
(`TestDiffExprRapid`/`TestDiffExprErrorsRapid`). The §3.1 surface ideally declares a guarantee for every
implemented atom; this issue records how each group should be handled (they do **not** all fit the
region model the same way — the split is by whether the guarantee is *value-kind-shaped* or *structural*).

## Bucket 1 — comparison (`$eq/$ne/$lt/$lte/$gt/$gte/$cmp`): author, single byteExact "any type" region

**Total** operators — MongoDB compares any two BSON values via the canonical type-order; they never error
on operand kind (only on arity), and null is a value in the order, not a null-result. Uniform byteExact
bool / `-1,0,1` → **one** region (no strength layering; not a multi-region case). The value is in the
**generator**: a 2-operand **type-pair matrix** (`left-kind × right-kind` across the full BSON order —
cross-type, NaN, MinKey/MaxKey, array/object). A dedicated differential pins that subtle total-order
contract far more systematically than random genExpr trees landing a comparison node on two interesting
types. Highest-value group to author.

## Bucket 2 — boolean (`$and/$or/$not`): author, single byteExact "any type" region

Also total — truthiness coercion (`false/null/missing/0/undefined → false`, short-circuit) → byteExact
bool. One region, a falsy/truthy-roaming corpus. Lower-drama than comparison but a real contract; reuses
the same template.

## Bucket 3 — control (`$cond/$ifNull/$switch/$let/$literal/$const`) + `$expr`: stay tree-covered (bare)

**Combinators, not value transformers** — `$cond` returns its `then`/`else` verbatim, `$literal`/`$const`
return their arg unevaluated, `$let` binds, `$switch` branches. The result kind is the *branch's*, so there
is **no operand-kind to partition** — a per-atom region would model structure that does not exist
(over-engineering). Their correctness ("select/bind/return the right sub-expression faithfully") is exactly
what the genExpr tree differential tests by construction. `$expr` is the find/`$match` aggregation-expression
wrapper, covered by every `$expr` test. Keep these bare; the tree differential is the correct shape.

Open sub-question (decide at land time): whether the surface should still *attribute* tree-coverage for the
bucket-3 atoms (a lightweight "structural / tree-covered" evidence marker) so §3.1's "total guarantee
function" has no silent bare atoms — vs. accepting genExpr-tree coverage as their declared evidence without
a per-atom row.

## Resolution

Author buckets 1 + 2 as single-region parity families using the established per-family `TestDiffXRegions`
template (spine partition + bespoke driver + the three hermetic meta-tests — the generic driver later
absorbs them); resolve the bucket-3 attribution sub-question; promote the lasting rationale into
`docs/design/surface.md` (§3 trichotomy / §3.1) and delete this issue.
