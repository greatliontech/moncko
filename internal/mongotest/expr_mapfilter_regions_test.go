package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// mapFilterExprOps are the array loop operators driven by the "array" region.
var mapFilterExprOps = []string{"$map", "$filter"}

// genMapFilterOperand roams the $map/$filter input region's claimed domain — an array (logicalOrdered
// success, OperandOther), an int or non-array "other" (→ argument error, rides free), and null (→ null) —
// one value of each claimed kind so the §3.1 coverage proof has teeth. The "mapFilter" family's coverage
// generator (regionFamilies). The conformance corpus + spec for this run are genArrayAccessorDoc /
// genMapFilterSpec, shared with the reshape differentials (aggregate_reshape_diff_test.go).
func genMapFilterOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "mfk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "mfi")))
	case 1:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}
