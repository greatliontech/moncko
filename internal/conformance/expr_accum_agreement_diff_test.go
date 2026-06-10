//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genAccumAgreeDoc provides the fields the agreement spec's field-path arguments read — an int32, a string, null,
// or an int32 array, each present ~4/5. Numerics are int32 ONLY (a single numeric type), so a field value can
// never value-equal-cross-type-tie an int32 literal for $min/$max (the non-contractual keep-first/keep-last edge).
func genAccumAgreeDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		switch rapid.IntRange(0, 4).Draw(t, "agf_"+f) {
		case 0:
			// omit → a missing field path
		case 1:
			d.Set(f, value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "agi_"+f))))
		case 2:
			d.Set(f, value.Str(rapid.SampledFrom([]string{"x", "yy", ""}).Draw(t, "ags_"+f)))
		case 3:
			d.Set(f, value.Null{})
		default:
			n := rapid.IntRange(0, 4).Draw(t, "agl_"+f)
			arr := make(value.Array, n)
			for k := range arr {
				arr[k] = value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "aga_"+f)))
			}
			d.Set(f, arr)
		}
	}
	return mustRawDoc(d)
}

// genAccumAgreeArg draws one argument — a field path (incl. a missing "$nope"), an int32 literal, or a string /
// null literal. All numeric literals are int32 (a single numeric type), so no cross-type numeric tie arises.
func genAccumAgreeArg(t *rapid.T) any {
	switch rapid.IntRange(0, 3).Draw(t, "aga") {
	case 0, 1:
		return rapid.SampledFrom([]any{"$a", "$b", "$c", "$nope"}).Draw(t, "agfp")
	case 2:
		return int32(rapid.IntRange(-50, 50).Draw(t, "agil"))
	default:
		return rapid.SampledFrom([]any{"s", nil}).Draw(t, "agsl") // string / null literal
	}
}

// genAccumAgreeSpec builds {r: {$op: <arg-shape>}} — exercising the three ExpressionFromAccumulator feeding paths
// the single-operand region run holds fixed: a single field/scalar argument, a MULTI-argument list (processed
// each), and a single ARRAY-literal argument (the 1-arg path folds over its elements).
func genAccumAgreeSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(accumExprOps).Draw(t, "agop")
	var arg any
	switch rapid.IntRange(0, 3).Draw(t, "agshape") {
	case 0:
		arg = genAccumAgreeArg(t) // single field / scalar argument
	case 1, 2:
		n := rapid.IntRange(0, 4).Draw(t, "agn")
		args := make(bson.A, n)
		for k := range args {
			args[k] = genAccumAgreeArg(t)
		}
		arg = args // multi-argument list (n may be 0 or 1)
	default:
		n := rapid.IntRange(0, 4).Draw(t, "agan")
		inner := make(bson.A, n)
		for k := range inner {
			inner[k] = int32(rapid.IntRange(-50, 50).Draw(t, "agav"))
		}
		arg = bson.A{inner} // {$op: [[...]]} — a single array-literal argument
	}
	return bD(bE("r", bD(bE(op, arg))))
}

// TestDiffAccumExprAgreement is the accumExpr regions-⊥-agreement run (domain-algebra.md §6): the multi-argument
// / arg-shape space the single-operand region run holds fixed — a single field/scalar argument, a multi-argument
// list, and a 1-arg array literal — over an int32/string/null/int32-array corpus, asserting both backends agree
// byteExact. int32-only numerics avoid the non-contractual $min/$max cross-type tie; constant literals keep the
// oracle on the success path.
func TestDiffAccumExprAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genAccumAgreeDoc, genAccumAgreeSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
