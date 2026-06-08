//go:build conformance

package mongotest

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genMathNumericDoc seeds the narrowed success regions ("int/long/double" for exact/transcendental/trig): $n
// and $m are both int/long/double — never decimal, null, or non-numeric, which are their own regions now
// (docs/design/surface.md §3.1). $m is the second operand for the binary ops ($pow/$log/$atan2).
func genMathNumericDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genMathNum(t))
	d.Set("m", genMathNum(t))
	return mustRawDoc(d)
}

// genTrigNum draws a CURATED numeric trig operand: boundary doubles (±1/1, ±Inf, NaN, -0, a few moderate
// values), int32, int64. Arbitrary large doubles are excluded because libm and Go's math diverge under trig
// argument reduction (sin/cos) / near asymptotes (tan) — a non-contractual low-bit gap, not a correctness one.
func genTrigNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "tk") {
	case 0:
		return value.Double(rapid.SampledFrom([]float64{
			math.Inf(1), math.Inf(-1), math.NaN(), math.Copysign(0, -1),
			-2.5, -1.5, -1, -0.5, 0, 0.5, 1, 1.5, 2.5, 10,
		}).Draw(t, "td"))
	case 1:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "ti")))
	default:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "tl")))
	}
}

// genTrigNumericDoc seeds the trig "int/long/double" success region with CURATED numeric operands (genTrigNum)
// — the trig analog of genMathNumericDoc, which uses arbitrary doubles the trig differential must avoid.
func genTrigNumericDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genTrigNum(t))
	d.Set("m", genTrigNum(t))
	return mustRawDoc(d)
}

// genMathNullDoc seeds the "null" region: $n is null or missing, so every math op returns null (compared
// byte-exact — both backends produce the same null).
func genMathNullDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.Bool().Draw(t, "nullNotMissing") {
		d.Set("n", value.Null{})
	} // else $n is missing (also nullish)
	return mustRawDoc(d)
}

// genMathErrorDoc seeds the "non-numeric error" region: $n is a non-numeric operand (genNonNumeric — string,
// bool, or array, spanning the {other} kind the region claims), so every math op raises an eval-time type
// error and both backends reject with the same code (aggBothFailProbe).
func genMathErrorDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genNonNumeric(t))
	return mustRawDoc(d)
}

// genNonNumeric draws a non-numeric, non-nullish operand (the {other} kind) — a string, bool, or array — each
// of which makes a math op raise an eval-time type error. Exercises more of the error region's {other} claim
// than a string alone (the widening discipline, surface.md §8).
func genNonNumeric(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "nnk") {
	case 0:
		return value.Str(rapid.SampledFrom([]string{"x", "5", "nope"}).Draw(t, "nns"))
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "nnb"))
	default:
		return value.Array{value.Int32(1)}
	}
}

// genMathSpecAny applies a random math atom to $n — unary ($op: $n), or [$n, <numeric literal>] for the binary
// ops ($log/$pow/$atan2) so the outcome is driven entirely by $n. The null and error region runs use it because
// their guarantee (null result / eval error) is identical across every math atom.
func genMathSpecAny(t *rapid.T) bson.D {
	switch op := rapid.SampledFrom(exprAllMathOps).Draw(t, "anyop"); op {
	case "$log", "$pow", "$atan2":
		return bD(bE("r", bD(bE(op, bson.A{"$n", int32(2)}))))
	default:
		return bD(bE("r", bD(bE(op, "$n"))))
	}
}

// genDecMathDoc builds {_id, n} with a decimal operand for the math "decimal" region — the corpus generator
// the regionRunGens registry binds to the math "exact decimal" run (TestDiffRegions).
func genDecMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genDecMathNum(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}
