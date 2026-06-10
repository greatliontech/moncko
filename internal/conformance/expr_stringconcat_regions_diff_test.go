//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The string-required per-region corpora derive from the per-region sources via regionFieldDoc (so the corpus
// cannot drift from each region's Domain). $concat is variadic (success over all-string operands; null/error
// single-operand) with an order-dependent agreement run; $strLen* are unary.

// --- $concat (variadic, null-propagating) ---

func genConcatStringDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStringV, "a", "b", "c")
}
func genConcatNullDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genStrNullishV, "a") }
func genConcatErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genConcatNonStringV, "a")
}

// genConcatStringSpec concatenates three string fields → an all-string success. genConcatSingleSpec applies
// $concat to the single operand $a (the null and error runs, whose outcome holds on one operand).
func genConcatStringSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$concat", bson.A{"$a", "$b", "$c"}))))
}
func genConcatSingleSpec(t *rapid.T) bson.D { return bD(bE("r", bD(bE("$concat", bson.A{"$a"})))) }

// --- $strLenBytes / $strLenCP (unary) ---

func genStrLenStringDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genStringV, "a") }
func genStrLenErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrLenNonStringV, "a")
}

func genStrLenSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$strLenBytes", "$strLenCP"}).Draw(t, "slop")
	return bD(bE("r", bD(bE(op, "$a"))))
}

// --- $concat MIXED agreement run (regions ⊥ agreement, domain-algebra.md §6) ---

// genConcatMixedField draws a $concat corpus field across all string-family kinds: a string (operable), an int /
// bool / array (→ 16702), and null or missing (→ the first-nullish short-circuit to null). The mixed kinds and
// their left-to-right evaluation order are the point — the space the homogeneous region runs avoid.
func genConcatMixedField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "cmf") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "cmi")))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "cmb"))
	case 4:
		return value.Array{value.Int32(1)}
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "日本語"}).Draw(t, "cms"))
	}
}

func genConcatMixedDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genConcatMixedField(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genConcatMixedSpec applies $concat to 0..3 MIXED operands (field paths + string/non-string/nullish constants)
// → {r: {$concat: [...]}}; outcome-agnostic, both backends must agree (the first-nullish-null vs
// first-non-string-error order is the order-dependent space).
func genConcatMixedSpec(t *rapid.T) bson.D {
	ops := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		switch rapid.IntRange(0, 3).Draw(t, "cmo") {
		case 0, 1:
			return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "cmfp")
		case 2:
			return rapid.SampledFrom([]any{"x", "", "日本語"}).Draw(t, "cmcs")
		default:
			return rapid.SampledFrom([]any{int32(3), true, nil}).Draw(t, "cmcbad")
		}
	}), 0, 3).Draw(t, "cmn")
	return bD(bE("r", bD(bE("$concat", bson.A(ops)))))
}

// TestDiffConcatMixedAgreement is $concat's agreement differential (regions ⊥ agreement, domain-algebra.md §6):
// mixed multi-operand $concat over an arbitrary-kind corpus, asserting both backends agree on the outcome
// (byte-equal success strings, or the same rejection code) — restoring the order-dependent mixed coverage the
// per-outcome region split narrows away.
func TestDiffConcatMixedAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genConcatMixedDoc, genConcatMixedSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
