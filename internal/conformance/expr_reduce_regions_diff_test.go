//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $reduce: honest per-outcome region runs (array success / null / non-array error) ---

// The three region corpora DERIVE the input field "a" from the per-region operand SOURCE (genArrayV — an array;
// genStrNullishV — null/missing; genNonArrayV — a non-array non-nullish scalar), so the corpus cannot drift from
// the region's Domain claim (domain-algebra.md §5). The initialValue / in (fold logic) are held at the rebuild
// fold (below), so $a alone drives the outcome.
func genReduceSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArrayV, "a")
}
func genReduceNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genReduceErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayV, "a")
}

// genReduceRegionSpec applies $reduce to the input field $a with a held-constant fold that REBUILDS the input
// array (initialValue [], in: $$value ++ [$$this]) — a never-erroring identity-like fold (it accepts any element
// type, unlike $add which errors on a string), so $a alone drives the outcome: an array → the byteExact rebuilt
// array, nullish → null (short-circuited before initialValue/in), a non-array → the CodeReduceInputNotArray eval
// error. byteExact is sound: the rebuilt array equals the ≤4-element input on both backends. Serves all 3 runs.
func genReduceRegionSpec(*rapid.T) bson.D {
	return bD(bE("r", bD(bE("$reduce", bD(
		bE("input", "$a"),
		bE("initialValue", bson.A{}),
		bE("in", bD(bE("$concatArrays", bson.A{"$$value", bson.A{"$$this"}}))),
	)))))
}

// --- $reduce: the agreement run's mixed corpus + spec generators ---

// genReduceDoc builds {_id, a, b} where a is the fold-input field (array / nullish / non-array scalar) and b
// is a spare element used as an initialValue / element. It feeds the agreement run TestDiffReduceAgreement (the
// fold-logic / initialValue / input-shape space the region runs hold at the rebuild fold).
func genReduceDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genReduceField(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	d.Set("b", genReduceElem(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genReduceSpec builds {r: {$reduce: {input, initialValue, in}}}. input is usually the array field, sometimes
// a constant non-array/array; in folds $$value/$$this across the identity/last/sum/collect/max space (incl.
// folds that error on a type clash); a non-array input → 40080, nullish → null. It feeds the agreement run
// TestDiffReduceAgreement, which asserts both backends agree on the outcome (a byteExact fold result or the same
// rejection code) — restoring the fold-logic / initialValue / input-shape coverage the per-outcome region runs
// hold at the rebuild fold (regions ⊥ agreement, domain-algebra.md §6).
func genReduceSpec(t *rapid.T) bson.D {
	var input any = "$a"
	switch rapid.IntRange(0, 4).Draw(t, "rinput") {
	case 0:
		input = genSetScalarB(t) // constant non-array / null
	case 1:
		input = genSetScalarArrayB(t, "ricn")
	}
	initial := rapid.SampledFrom([]any{int32(0), int32(1), bson.A{}, "$b"}).Draw(t, "rinit")
	return bD(bE("r", bD(bE("$reduce", bD(bE("input", input), bE("initialValue", initial), bE("in", genReduceIn(t)))))))
}

// TestDiffReduceAgreement is $reduce's agreement differential (regions ⊥ agreement, domain-algebra.md §6): the
// full fold-logic / initialValue / input-shape space (genReduceSpec) over a mixed array-of-scalar corpus
// (genReduceField), asserting both backends agree on the outcome (a byteExact fold result or the same rejection
// code) — restoring the fold coverage the per-outcome region runs hold at the rebuild fold. Compared byteExact:
// the folds produce scalars or arrays-of-scalars (no constructed documents), so the result is byte-deterministic.
func TestDiffReduceAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genReduceDoc, genReduceSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
