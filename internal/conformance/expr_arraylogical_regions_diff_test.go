//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- arrayLogical: honest per-outcome region runs (single-operand: the array $a, other args held valid) ---

// The region corpora DERIVE the array input field "a" from the per-region source (genArrayV / genStrNullishV /
// genNonArrayV / genNonArrayInclNullishV), so the corpus cannot drift from the region's Domain claim
// (domain-algebra.md §5). The other args (the $arrayElemAt index, the $in search value) are held at valid
// constants so the INPUT array operand $a alone drives the outcome.
func genArrLogArrayDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genArrayV, "a") }
func genArrLogNullDoc(t *rapid.T, id int) bson.Raw  { return regionFieldDoc(t, id, genStrNullishV, "a") }
func genArrLogErrDoc(t *rapid.T, id int) bson.Raw   { return regionFieldDoc(t, id, genNonArrayV, "a") }
func genArrLogStrictErrDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayInclNullishV, "a")
}

// genArrLogNullPropSpec applies a null-propagating array operator to $a: an array → the result, nullish → null,
// non-array → eval error. $arrayElemAt holds a valid index 0; $concatArrays takes the single array $a.
func genArrLogNullPropSpec(t *rapid.T) bson.D {
	switch rapid.SampledFrom(arrayLogicalNullPropExprOps).Draw(t, "alnp") {
	case "$arrayElemAt":
		return bD(bE("r", bD(bE("$arrayElemAt", bson.A{"$a", int32(0)}))))
	case "$first":
		return bD(bE("r", bD(bE("$first", "$a"))))
	case "$last":
		return bD(bE("r", bD(bE("$last", "$a"))))
	default: // $concatArrays of the single array $a
		return bD(bE("r", bD(bE("$concatArrays", bson.A{"$a"}))))
	}
}

// genArrLogStrictSpec applies a null-erroring array operator to $a: an array → the result, ANY non-array
// (incl nullish) → eval error. $in holds a valid search value; $a is the array operand.
func genArrLogStrictSpec(t *rapid.T) bson.D {
	switch rapid.SampledFrom(arrayLogicalStrictExprOps).Draw(t, "alst") {
	case "$size":
		return bD(bE("r", bD(bE("$size", "$a"))))
	case "$in":
		return bD(bE("r", bD(bE("$in", bson.A{int32(1), "$a"}))))
	case "$anyElementTrue":
		return bD(bE("r", bD(bE("$anyElementTrue", "$a"))))
	default: // $allElementsTrue
		return bD(bE("r", bD(bE("$allElementsTrue", "$a"))))
	}
}

// --- arrayLogical: the agreement runs (regions ⊥ agreement, domain-algebra.md §6) ---

// TestDiffArrayAccessorAgreement / TestDiffArraySetAgreement assert both backends agree on the outcome over the
// mixed positional / variadic / arity space the per-outcome region runs hold at valid constants — the
// $arrayElemAt index (in/out of range, non-integral), the $in search value, the $concatArrays variadic operands,
// and the 16020 arity malformations — restoring the coverage the region split narrows away. Compared with the
// logical compare (an accessed element may be a document). The old "accessor"/"setArray" region gens, verbatim.
func TestDiffArrayAccessorAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genArrayAccessorDoc, genArrayAccessorSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}

func TestDiffArraySetAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genSetArrayDoc, genSetArraySpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
