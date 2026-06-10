package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// typeOpExprOps are the type-inspection operators driven by the "any type" region (the family's operator
// set; the spine owns the region, conformance owns the generators — docs/design/surface.md §3.1). $binarySize/
// $bsonSize are NOT here — they reject the kinds they cannot size, so they carry honest per-outcome covers of
// their own (expr_typeopsize_regions_test.go).
var typeOpExprOps = []string{"$type", "$isArray", "$isNumber"}

// genAnyTypeOperand roams an "any type" region's claimed operand domain — one value of each OperandKind
// (int/long/double/decimal/nullish/other) drawn uniformly so the §3.1 coverage proof has teeth on every
// kind. The shared coverage generator for every byteExact "any type" family (type-op, comparison/boolean,
// hashed, round/trunc, convert, string-case, get/set-field); the "other" arm stands in for every
// non-numeric, non-nullish BSON type.
func genAnyTypeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "tk") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "ti"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "tl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "td")
	case 4:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"x", "abc", ""}).Draw(t, "ts")) // an "other" (non-numeric) kind
	}
}
