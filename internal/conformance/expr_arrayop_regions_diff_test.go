//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- arrayOp: honest per-outcome region runs (array success / null / non-array error) ---

// The three region corpora DERIVE the input field "a" from the per-region operand SOURCE (genArrayV — an array;
// genStrNullishV — null/missing; genNonArrayV — a non-array non-nullish scalar), so the corpus cannot drift from
// the region's Domain claim (domain-algebra.md §5). The positional index/count/search args are held at valid
// constants so the INPUT operand $a alone drives the outcome.
func genArrayOpSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArrayV, "a")
}
func genArrayOpNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genArrayOpErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayV, "a")
}

// genArrayOpRegionSpec applies one of the three array operators to the input field $a with VALID constant
// positional args — so $a alone drives the outcome: an array → the byteExact result, nullish → null, a non-array
// → the per-op eval error. The same spec serves all three region runs.
func genArrayOpRegionSpec(t *rapid.T) bson.D {
	switch rapid.SampledFrom(arrayOpExprOps).Draw(t, "aor") {
	case "$reverseArray":
		return bD(bE("r", bD(bE("$reverseArray", "$a"))))
	case "$slice":
		return bD(bE("r", bD(bE("$slice", bson.A{"$a", int32(1)}))))
	default: // $indexOfArray — search for the value 1 (a hit → its index, a miss → -1, both success)
		return bD(bE("r", bD(bE("$indexOfArray", bson.A{"$a", int32(1)}))))
	}
}

// --- arrayOp: the agreement run's mixed corpus + spec generators ---

// genArrayOpDoc builds {_id, a, b, c} where each field is an array-op corpus value (usually an array of small
// cross-type scalars, sometimes a bare scalar/null/absent to exercise the non-array/null paths). It feeds the
// agreement run TestDiffArrayOpAgreement (the positional index/count/search space the region runs hold constant).
func genArrayOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genArrayOpSpec applies one of $reverseArray/$slice/$indexOfArray to a MIXED operand (+ the op's index/count/
// search args, themselves drawn across the valid/non-numeric/non-integral/negative space) → {r: expr}. It feeds
// the agreement run TestDiffArrayOpAgreement, which asserts both backends agree on the outcome (a byteExact
// result or the same rejection code) — restoring the positional / arg-shape coverage the per-outcome region runs
// hold at a valid constant (regions ⊥ agreement, domain-algebra.md §6).
func genArrayOpSpec(t *rapid.T) bson.D {
	var expr bson.D
	switch rapid.SampledFrom(arrayOpExprOps).Draw(t, "aop") {
	case "$reverseArray":
		expr = bD(bE("$reverseArray", genArrayOperandB(t)))
	case "$slice":
		args := bson.A{genArrayOperandB(t), genSliceIntArg(t)}
		if rapid.Bool().Draw(t, "slice3") {
			args = append(args, genSliceIntArg(t))
		}
		expr = bD(bE("$slice", args))
	default: // $indexOfArray
		args := bson.A{genArrayOperandB(t), genSetScalarB(t)}
		if rapid.Bool().Draw(t, "idxStart") {
			args = append(args, genIdxArg(t))
			if rapid.Bool().Draw(t, "idxEnd") {
				args = append(args, genIdxArg(t))
			}
		}
		expr = bD(bE("$indexOfArray", args))
	}
	return bD(bE("r", expr))
}

// TestDiffArrayOpAgreement is the array-input operators' agreement differential (regions ⊥ agreement,
// domain-algebra.md §6): mixed $reverseArray/$slice/$indexOfArray over an arbitrary-kind corpus with mixed
// positional args, asserting both backends agree on the outcome (a byteExact result — array / int — or the same
// rejection code). It restores the positional / arg-shape coverage (a non-numeric/negative index, a non-positive
// count) the per-outcome region runs narrow away by holding the index/count/search args valid. The leading $sort
// (projectPipeline) fixes the stream so a first-error code is deterministic.
func TestDiffArrayOpAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genArrayOpDoc, genArrayOpSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
