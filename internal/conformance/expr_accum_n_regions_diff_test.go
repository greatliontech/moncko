//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- accumNExpr region runs: {$op: {n: 2, input: "$a"}} with 'n' held valid; input array (success) / non-array
// (5788200 error). The two regions DERIVE the input field "a" from genAccumNArrayV / genAccumNNonArrayV. ---

func genAccumNArrayDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genAccumNArrayV, "a")
}
func genAccumNNonArrayDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genAccumNNonArrayV, "a")
}

// genAccumNRegionSpec applies a sampled N-accumulator with a HELD valid n=2 to the input field $a — so $a alone
// drives the outcome: an array → the selected/sorted array (logicalOrdered), a non-array → 5788200.
func genAccumNRegionSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(accumNExprOps).Draw(t, "anop")
	return bD(bE("r", bD(bE(op, bD(bE("n", int32(2)), bE("input", "$a"))))))
}

// --- accumNExpr agreement run: the {n, input} arg-shape and the n-validation space the region run holds fixed. ---

// genAccumNAgreeDoc provides the fields the agreement spec reads: "a" an array, "b" a non-array, "k" a candidate
// n (valid int, fractional, non-positive, or non-numeric) — each present ~4/5.
func genAccumNAgreeDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.IntRange(0, 4).Draw(t, "anga") != 0 {
		d.Set("a", genAccumNArrayV(t))
	}
	if rapid.IntRange(0, 4).Draw(t, "angb") != 0 {
		d.Set("b", genAccumNNonArrayV(t))
	}
	if rapid.IntRange(0, 4).Draw(t, "angk") != 0 {
		d.Set("k", rapid.SampledFrom([]value.Value{
			value.Int32(1), value.Int32(2), value.Int64(3), value.Int32(0), value.Int32(-1),
			value.Double(1.5), value.Double(2), value.Str("x"), value.Null{},
		}).Draw(t, "angkv"))
	}
	return mustRawDoc(d)
}

// genAccumNAgreeSpec builds {r: {$op: <shape>}} — exercising the n-validation codes (5787902/5787903/5787908),
// the non-array input (5788200), and the {n, input} spec-shape parse errors (non-object 5787900/5787801, unknown
// 5787901, missing n 5787906, missing input 5787907), plus the valid path. Both backends agree on the outcome.
func genAccumNAgreeSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(accumNExprOps).Draw(t, "angop")
	var spec any
	switch rapid.IntRange(0, 6).Draw(t, "angshape") {
	case 0:
		spec = rapid.SampledFrom([]any{int32(5), "str", nil}).Draw(t, "angnonobj") // non-object spec
	case 1:
		spec = bD(bE("input", "$a")) // missing 'n'
	case 2:
		spec = bD(bE("n", int32(2))) // missing 'input'
	case 3:
		spec = bD(bE("n", int32(2)), bE("input", "$a"), bE("x", int32(1))) // unknown field
	default:
		nArg := rapid.SampledFrom([]any{"$k", int32(2), int32(0), int32(-1), 1.5, "str"}).Draw(t, "angn")
		inputArg := rapid.SampledFrom([]any{"$a", "$b", "$nope", bson.A{int32(3), int32(1), int32(2)}}).Draw(t, "anginput")
		spec = bD(bE("n", nArg), bE("input", inputArg))
	}
	return bD(bE("r", bD(bE(op, spec))))
}

// TestDiffAccumNExprAgreement is the accumNExpr regions-⊥-agreement run (domain-algebra.md §6): the {n, input}
// arg-shape, the n-validation (5787902/5787903/5787908), the non-array input (5788200), and the spec-shape parse
// errors — over a mixed array/non-array/n corpus, asserting both backends agree (a logicalOrdered result array or
// the same rejection code).
func TestDiffAccumNExprAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genAccumNAgreeDoc, genAccumNAgreeSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
