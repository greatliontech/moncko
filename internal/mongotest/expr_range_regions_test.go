package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// rangeExprOps is $range, driven by the value-level "valid"/"invalid" ClassifierToken regions
// (docs/design/domain-algebra.md §0).
var rangeExprOps = []string{"$range"}

// genRangeOperand roams a representative single-operand domain (int/long/double/null/other) for the §8
// coverage/consistency proof of the "range" family (regionFamilies). $range is value-level: its "valid"/
// "invalid" regions are complementary closures over the whole ARGUMENT TUPLE (rangeValid / its negation), so
// a single sampled value (a 1-tuple, arity 1 ∉ {2,3}) is always "invalid" — coverage and consistency hold
// trivially by construction (the value-level guarantee is proved by the differential runs, not this meta-test).
func genRangeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rgk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rgi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rgl")))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x")
	}
}
