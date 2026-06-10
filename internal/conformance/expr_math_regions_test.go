package conformance

import (
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// operandKind classifies a value by the BSON-type class a region's input characterization splits on
// (docs/design/surface.md §3.1) — the generic, type-based half of the §3.1 classifier, shared by every
// family's coverage proof (checkPartitionCoverage). Value-level splits (a negative operand, a divergent
// double) are NOT kinds; they are absorbed by the region's outcome-aware compare and tightened by the
// widening pass.
func operandKind(v value.Value) surface.OperandKind {
	switch v.(type) {
	case value.Int32:
		return surface.OperandInt
	case value.Int64:
		return surface.OperandLong
	case value.Double:
		return surface.OperandDouble
	case value.Decimal:
		return surface.OperandDecimal
	case value.Null, value.Missing, value.Undefined, nil:
		return surface.OperandNullish // null/missing/undefined all resolve nullish, mirroring prod isNullish (internal/expr/operators.go)
	default:
		return surface.OperandOther
	}
}

// genMathOperand roams the WHOLE math input domain (the §11.5 widening pass): int32 / int64 / double /
// decimal / null / non-numeric. It is the "math" family's coverage generator (regionFamilies): the §3.1
// coverage meta-test asserts every sample is claimed by some region of the math partition — decimal → the
// decimal region; everything else → the "int/long/double" region (whose claimed kinds widen to include
// nullish/other since its generator roams them and compareResults realizes the per-outcome guarantee).
// Widening this to a kind no region claims would (correctly) fail coverage.
func genMathOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "mk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "i")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-1000, 1000).Draw(t, "l")))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "d")
	case 4:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"x", "5", "nope"}).Draw(t, "s"))
	}
}
