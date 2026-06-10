package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// $round/$trunc, a §3.1-honest per-outcome cover over the VALUE operand (region-outcome-split): int/long/decimal
// success is EXACT (logicalOrdered), a double success is BOUNDED-APPROX (it routes through the ericlagergren
// decimal backend, ~1 ULP off mongod's Intel-BID at non-trivial precision — the ericlagergren↔Intel-BID gap,
// docs/issues/decimal-math-ops.md), a nullish value yields null, a non-numeric value errors (51081). The
// PRECISION arg (Pos-1) is a
// positional concern covered by an agreement run (regions ⊥ agreement), not a value-operand region.
var roundTruncExprOps = []string{"$round", "$trunc"}

// genRoundTruncOperand roams the family's whole VALUE-operand domain for the §8 coverage proof — int/long/decimal
// (the exact region), a double (the bounded-approx region), null (the null region), and a non-numeric string (the
// error region) — so every sampled operand is claimed by exactly one region.
func genRoundTruncOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rto") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "rtoi")))
	case 1:
		return genDecMathNum(t)
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x")
	}
}

// The $round/$trunc per-region VALUE-operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and
// asserted in-Domain by the generator⊆Domain honesty meta-test (docs/design/domain-algebra.md §5).

// genRoundExactV draws a value whose $round/$trunc result is EXACT — an int, a long, or a decimal (byte-exact
// within the curated precision range; an extreme precision over-extends a decimal past 34 significant digits
// where the backends diverge, so the spec keeps precision modest).
func genRoundExactV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "rev") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-100000, 100000).Draw(t, "rei")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "rel")))
	case 2:
		// Int32 just below the int32 ceiling: a negative precision rounds the result PAST MaxInt32, so the
		// result must promote int32→int64 (mongod evaluateRoundOrTrunc returns a long when the rounded value
		// overflows int, value.RoundTrunc mirrors it). The overflow value is not int32-representable, so even
		// the logical region compare pins it (a wrong-type result would be a wrong, wrapped value).
		return rapid.SampledFrom([]value.Value{
			value.Int32(2147483647), value.Int32(2147483646), value.Int32(2147483645),
			value.Int64(2147483648), value.Int64(2147483647),
		}).Draw(t, "rebound")
	default:
		return genDecMathNum(t)
	}
}

// genRoundDoubleV draws a double value — the bounded-approx region (its quantize rides the ericlagergren backend).
func genRoundDoubleV(t *rapid.T) value.Value {
	return value.Double(genFloat(t))
}

// genRoundNullishV draws the "null" region's value — an explicit null or a missing value (regionFieldDoc drops a
// Missing field), both yielding a null result.
func genRoundNullishV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "rnull") {
		return value.Null{}
	}
	return value.Missing{}
}
