package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// arrayOpExprOps are the byteExact array-input operators driven by the per-outcome regions (array / null /
// non-array error).
var arrayOpExprOps = []string{"$reverseArray", "$slice", "$indexOfArray"}

// isArrayVal reports whether a value is a BSON array — the value-level classifier the "array" success region's
// Domain (ClassifierToken "isArray") and the non-array error closure ("nonArray") are built on (an array is
// OperandOther, which operandKind cannot single out from a string/bool).
func isArrayVal(v value.Value) bool {
	_, ok := v.(value.Array)
	return ok
}

// The array per-region operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and asserted
// in-Domain by the generator⊆Domain honesty meta-test (domain-algebra.md §5). Self-contained (no conformance-
// tagged helpers): the null region reuses genStrNullishV (a null or a missing field).

// genArrayElemV draws a small non-array scalar for an array's contents (also the non-array error operand).
func genArrayElemV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "aev") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "aei")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "ael")))
	case 2:
		return value.Double(float64(rapid.IntRange(-3, 3).Draw(t, "aed")))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "aeb"))
	default:
		return value.Str(rapid.SampledFrom([]string{"a", "b", "c", ""}).Draw(t, "aes"))
	}
}

// genArrayV draws the "array" success region operand — an array (possibly empty) of small cross-type scalars.
func genArrayV(t *rapid.T) value.Value {
	n := rapid.IntRange(0, 4).Draw(t, "alen")
	arr := make(value.Array, n)
	for i := range arr {
		arr[i] = genArrayElemV(t)
	}
	return arr
}

// genNonArrayV draws the "non-array error" region operand — a bare scalar (int/long/double/bool/string), which
// is non-array AND non-nullish, so every op rejects it (34435/28724/40090).
func genNonArrayV(t *rapid.T) value.Value { return genArrayElemV(t) }

// genArrayOpOperand roams the array region's claimed operand domain — an array (byteExact success, lands in
// OperandOther), int/long/double and a non-array "other" (→ error, ride free), and null (→ null) — one value
// of each numericKind drawn so the §3.1 coverage proof has teeth on every claimed kind. The "arrayOp" family's
// coverage generator (regionFamilies); decimal is deliberately absent (the corpus emits none).
func genArrayOpOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "aok") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "aoi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "aol")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "aod")))
	case 3:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}
