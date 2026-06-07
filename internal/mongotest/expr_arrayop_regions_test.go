package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// arrayOpExprOps are the byteExact array operators driven by the "array" region.
var arrayOpExprOps = []string{"$reverseArray", "$slice", "$indexOfArray"}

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
