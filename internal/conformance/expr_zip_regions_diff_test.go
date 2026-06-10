//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $zip: honest per-outcome region runs (array success / null / non-array error) ---

// The three region corpora DERIVE the input field "a" from the per-region operand SOURCE (genArrayV — an array;
// genStrNullishV — null/missing; genNonArrayV — a non-array non-nullish scalar), so the corpus cannot drift from
// the region's Domain claim (domain-algebra.md §5). $zip is collapsed to a SINGLE input (inputs: [$a]), so $a
// alone drives the outcome.
func genZipSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArrayV, "a")
}
func genZipNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genZipErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayV, "a")
}

// genZipRegionSpec applies $zip to a SINGLE input [$a] — the parallel-array transpose of one array is the array
// of 1-element rows [[a0],[a1],…], so $a alone drives the outcome: an array → that byteExact transpose, nullish →
// null (the first nullish input short-circuits), a non-array → the CodeZipInputNonArray (34468) eval error.
// byteExact is sound: the elements are wrapped unchanged and the ≤4-element input gives a deterministic result.
// Serves all 3 runs.
func genZipRegionSpec(*rapid.T) bson.D {
	return bD(bE("r", bD(bE("$zip", bD(bE("inputs", bson.A{"$a"}))))))
}

// --- $zip: the agreement run's mixed corpus + spec generators ---

// genZipDoc builds {_id, a, b, c} with $zip corpus values (array of small scalars, or non-array/null/absent). It
// feeds the agreement run TestDiffZipAgreement (the multi-input / length / useLongestLength / defaults space the
// region runs hold at the single input [$a]).
func genZipDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genZipSpec builds {r: {$zip: {inputs, [useLongestLength], [defaults]}}} — 1..3 inputs, optional
// longest-length, matching/wrong-length/no defaults. It feeds the agreement run TestDiffZipAgreement, which
// asserts both backends agree on the outcome (a byteExact transpose or the same rejection code) — restoring the
// multi-input / length / defaults coverage the per-outcome region runs hold at the single input [$a] (regions ⊥
// agreement, domain-algebra.md §6).
func genZipSpec(t *rapid.T) bson.D {
	inputs := bson.A(rapid.SliceOfN(rapid.Custom(genZipInput), 1, 3).Draw(t, "ninputs"))
	ninputs := len(inputs)
	spec := bson.D{bE("inputs", inputs)}
	if rapid.Bool().Draw(t, "zHaveLongest") {
		spec = append(spec, bE("useLongestLength", rapid.Bool().Draw(t, "zLongest")))
	}
	switch rapid.IntRange(0, 4).Draw(t, "zdef") {
	case 0:
		defs := bson.A(rapid.SliceOfN(rapid.SampledFrom([]any{int32(0), nil, "d", int64(7)}), ninputs, ninputs).Draw(t, "zd"))
		spec = append(spec, bE("defaults", defs))
	case 1:
		defs := make(bson.A, ninputs+1)
		for i := range defs {
			defs[i] = int32(0)
		}
		spec = append(spec, bE("defaults", defs))
	}
	return bD(bE("r", bD(bE("$zip", spec))))
}

// TestDiffZipAgreement is $zip's agreement differential (regions ⊥ agreement, domain-algebra.md §6): the full
// multi-input / min-vs-max length / useLongestLength / defaults / parse-error space (genZipSpec) over a mixed
// array-of-scalar corpus (genZipDoc), asserting both backends agree on the outcome (a byteExact transpose or the
// same rejection code) — restoring the coverage the per-outcome region runs hold at the single input [$a].
// Compared byteExact: the transpose rows hold scalars (input elements / defaults), never constructed documents.
func TestDiffZipAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genZipDoc, genZipSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
