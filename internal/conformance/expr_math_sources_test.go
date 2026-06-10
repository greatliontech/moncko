package conformance

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The math family's per-region operand SOURCES — hermetic so the conformance differential (genDoc, derived via
// regionFieldDoc) AND the generator⊆Domain honesty meta-test (TestRegionRunGeneratorsHonest) read the same
// source. Each is registered against its region in kindRegionRuns; the honesty test asserts it stays inside that
// region's Domain (docs/design/surface.md §3.1, domain-algebra.md §5).

// genMathNum draws an int/long/double operand for the math "int/long/double" success region — boundary ints
// (MinInt32/Min-MaxInt64), arbitrary doubles (incl NaN/±Inf/-0 via genFloat), and small/half-integer values.
func genMathNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "mk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-100, 100).Draw(t, "mi")))
	case 1:
		return value.Int32(math.MinInt32)
	case 2:
		return value.Int64(int64(rapid.IntRange(-100, 100).Draw(t, "ml")))
	case 3:
		return value.Int64(math.MinInt64) // $abs → 28680
	case 4:
		return value.Int64(math.MaxInt64)
	case 5:
		return value.Double(genFloat(t)) // incl NaN/±Inf/-0
	case 6:
		return value.Double(float64(rapid.IntRange(-50, 50).Draw(t, "mf")) + 0.5)
	case 7:
		return value.Double(float64(rapid.IntRange(1, 20).Draw(t, "mp"))) // positive
	default:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "ms")))
	}
}

// genTrigNum draws a CURATED numeric trig operand for the trig "int/long/double" region: boundary doubles
// (±1/1, ±Inf, NaN, -0, a few moderate values), int32, int64. Arbitrary large doubles are excluded because libm
// and Go's math diverge under trig argument reduction (sin/cos) / near asymptotes (tan) — a non-contractual
// low-bit gap, not a correctness one.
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

// genMathNullishV draws the math "null" region's operand — an explicit null or a missing value (regionFieldDoc
// drops a Missing field, so the field path resolves to missing); both are nullish, both yield a null result.
func genMathNullishV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "nullNotMissing") {
		return value.Null{}
	}
	return value.Missing{}
}

// genNonNumeric draws a non-numeric, non-nullish operand (the {other} kind) for the math "non-numeric error"
// region — a string, bool, or array — each making a math op raise an eval-time type error. Exercises more of
// the error region's {other} claim than a string alone (the widening discipline, surface.md §8).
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

// genDecMathNum draws a decimal operand for the math "decimal" byteExact region — the curated IEEE cohort
// (coefficient and exponent) the decimal arithmetic differential compares byte-for-byte.
func genDecMathNum(t *rapid.T) value.Value {
	fixed := []value.Value{
		dmDec("0"), dmDec("1"), dmDec("2"), dmDec("3"), dmDec("4"), dmDec("16.00"), dmDec("2.25"),
		dmDec("1.44"), dmDec("100"), dmDec("0.25"), dmDec("10"), dmDec("2.5"), dmDec("0.5"),
		dmDec("-1"), dmDec("-2.5"), dmDec("625.0000"), dmDec("1.5"), dmDec("1000"),
	}
	if rapid.IntRange(0, 2).Draw(t, "dmsrc") == 0 {
		return rapid.SampledFrom(decimalSamples).Draw(t, "dms")
	}
	return rapid.SampledFrom(fixed).Draw(t, "dmf")
}

// dmDec parses a Decimal128 literal into a value.Decimal (a decimal corpus helper, shared across families).
func dmDec(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("dmDec " + s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}
