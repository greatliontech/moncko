package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// reduceExprOps is the $reduce fold operator driven by the honest array / null / non-array-error cover.
var reduceExprOps = []string{"$reduce"}

// genReduceOperand roams the $reduce input region's claimed operand domain across all three honest regions — an
// array (byteExact success, OperandOther), an int/long/double or non-array "other" (the non-array-error region,
// CodeReduceInputNotArray), and null (the null region) — one value of each numericKind so the §3.1 coverage
// proof has teeth on every claimed region. The "reduce" family's coverage generator (regionFamilies).
func genReduceOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rok") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "roi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "rol")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "rod")))
	case 3:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}
