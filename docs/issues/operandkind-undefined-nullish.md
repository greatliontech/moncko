# operandKind misclassifies value.Undefined as OperandOther, not nullish

Lands: when a value-level region family's corpus includes `value.Undefined`

## The gap

The test-side classifier `operandKind` (`internal/mongotest/expr_math_regions_test.go`) maps
`value.Null`, `value.Missing`, and `nil` to `OperandNullish`, but `value.Undefined` falls through
to `OperandOther`. Production `isNullish` (`internal/expr/operators.go`) treats **Undefined as
nullish** (null/missing/undefined all short-circuit to a null result).

So for a value-level region family that splits success / null / error around nullishness, an
`Undefined` operand is misclassified:

- the **null** region (`KindSet{nullish}`) would NOT claim an Undefined operand, and
- a value-level **error** closure that excludes nullish via `operandKind(v) != OperandNullish`
  (e.g. ts's `tsError`, `classifierPred` in `expr_regions_helpers_test.go`) would WRONGLY claim
  an Undefined operand as error —

while prod returns **null** on Undefined. A run whose generator emitted an Undefined operand into
such a partition would then fail honesty/consistency (or, worse, drive the wrong differential trial).

## Why deferred (not reachable today)

No region generator currently emits `value.Undefined`. The ts family (the first value-level split,
`region-outcome-split`) draws Timestamp / null / Missing / int / string / bool / array / Datetime /
document — never Undefined — so the predicate is never exercised on it. The fault is latent: the
cause-line is the pre-existing `operandKind`, and it reproduces only once a value-level family's
corpus includes Undefined.

## The fix when it lands

Map `value.Undefined → OperandNullish` in `operandKind` (one line, the same alignment the
`Missing → OperandNullish` fix made), so the test-side nullish classification matches prod
`isNullish`. Add a regression: a value-level family whose source emits Undefined must land it in the
null region (not error), and the honesty/consistency meta-tests must pass. Until then, value-level
error closures must NOT be fed Undefined operands.
