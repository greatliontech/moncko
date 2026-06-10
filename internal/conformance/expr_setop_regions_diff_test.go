//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- setOp: honest per-outcome region runs (single-operand: the array $a, other operand a valid const array) ---

// The region corpora DERIVE the array input field "a" from the per-region source (genArrayV / genStrNullishV /
// genNonArrayV / genNonArrayInclNullishV), so the corpus cannot drift from the region's Domain claim
// (domain-algebra.md §5). The other set operand is a valid constant array so the INPUT $a alone drives the outcome.
func genSetArrSuccessDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genArrayV, "a") }
func genSetArrNullDoc(t *rapid.T, id int) bson.Raw    { return regionFieldDoc(t, id, genStrNullishV, "a") }
func genSetArrErrDoc(t *rapid.T, id int) bson.Raw     { return regionFieldDoc(t, id, genNonArrayV, "a") }
func genSetArrStrictErrDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayInclNullishV, "a")
}

// genSetNullPropSpec applies a null-propagating set op ($setUnion/$setIntersection/$setDifference) to [$a,
// const-array]: an array → the byteExact set result, nullish → null, non-array → eval error.
func genSetNullPropSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(setOpNullPropExprOps).Draw(t, "snp")
	return bD(bE("r", bD(bE(op, bson.A{"$a", bson.A{int32(1), int32(2)}}))))
}

// genSetStrictSpec applies a null-erroring set op ($setEquals/$setIsSubset) to [$a, const-array]: an array →
// the byteExact bool, ANY non-array (incl nullish) → eval error.
func genSetStrictSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(setOpStrictExprOps).Draw(t, "sst")
	return bD(bE("r", bD(bE(op, bson.A{"$a", bson.A{int32(1), int32(2)}}))))
}

// --- setOp: the variadic agreement run (regions ⊥ agreement, domain-algebra.md §6) ---

// genSetOpDoc builds {_id, a, b, c} with set-expression corpus values (array of small cross-type scalars, or
// a non-array scalar/null/absent to exercise the error/null paths). It feeds the agreement run
// TestDiffSetOpAgreement — the variadic multi-operand space the per-outcome region runs hold at a valid constant.
func genSetOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genSetOpSpec applies a set expression to its MIXED multi-operand tuple (arity per op, operands from
// genSetOperand — field paths / const arrays / non-array / nullish) → {r: {op: operands}}. It feeds the
// agreement run TestDiffSetOpAgreement, which asserts both backends agree on the outcome (a byteExact set/bool
// or the same rejection code) — restoring the variadic multi-operand coverage the per-outcome region runs (which
// hold the other operand at a valid constant) narrow away (regions ⊥ agreement, domain-algebra.md §6).
func genSetOpSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(setOpExprOps).Draw(t, "setop")
	var nops int
	switch op {
	case "$setDifference", "$setIsSubset":
		nops = 2
	case "$setEquals":
		nops = rapid.IntRange(2, 3).Draw(t, "nops")
	default:
		nops = rapid.IntRange(1, 3).Draw(t, "nops")
	}
	operands := bson.A(rapid.SliceOfN(rapid.Custom(genSetOperand), nops, nops).Draw(t, "operands"))
	return bD(bE("r", bD(bE(op, operands))))
}

func TestDiffSetOpAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genSetOpDoc, genSetOpSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
