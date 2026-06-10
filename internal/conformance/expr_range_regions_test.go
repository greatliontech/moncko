package conformance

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

// The $range valid/invalid runs generate an argument TUPLE as []value.Value — the single SOURCE the conformance
// differential lowers to a constant $project spec (rangeArgsSpec) AND the generator⊆Domain honesty meta-test
// (TestRegionRunGeneratorsHonest) asserts regionPred over. Sourcing the tuple once (rather than building a bson
// spec the honesty check would have to re-parse) means the differential's input and the region's Domain claim
// cannot drift (docs/design/domain-algebra.md §5; the Structural-enforcement collapse). Field-path / runtime-
// determined args are NOT here — they are the agreement run's space (regions ⊥ agreement, §6).

// genRangeValidBoundV draws a small integral $range bound — an int32, a small int64, or an integral double
// (e.g. 3.0) in [-8, 8]. Always a valid bound (numeric, int32-representable).
func genRangeValidBoundV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "rvb") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rvbi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rvbl")))
	default:
		return value.Double(float64(rapid.IntRange(-8, 8).Draw(t, "rvbd"))) // integral double → success
	}
}

// genRangeValidStepV draws a valid (NON-ZERO) step — an int or integral double of magnitude 1..3, so the
// resulting sequence stays small (never over-large).
func genRangeValidStepV(t *rapid.T) value.Value {
	m := int32(rapid.IntRange(1, 3).Draw(t, "rvsm"))
	if rapid.Bool().Draw(t, "rvss") {
		m = -m
	}
	if rapid.Bool().Draw(t, "rvsd") {
		return value.Double(float64(m))
	}
	return value.Int32(m)
}

// genRangeValidTuple draws a $range argument tuple that is always rangeValid: arity 2 or 3, every bound a small
// integral value, a non-zero step, a small result. (Asserted by TestRegionRunGeneratorsHonest.)
func genRangeValidTuple(t *rapid.T) []value.Value {
	tup := []value.Value{genRangeValidBoundV(t), genRangeValidBoundV(t)}
	if rapid.Bool().Draw(t, "rv3") {
		tup = append(tup, genRangeValidStepV(t))
	}
	return tup
}

// genRangeBadV draws a value that is always an INVALID $range bound: non-numeric (string/bool), nullish (null),
// non-integral (1.5), or out-of-int32-range (a huge long) — each makes rangeInt error (34443/34444/34445/34446,
// position-dependent).
func genRangeBadV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rbv") {
	case 0:
		return value.Str("x")
	case 1:
		return value.Bool(true)
	case 2:
		return value.Null{}
	case 3:
		return value.Double(1.5)
	default:
		return value.Int64(5000000000)
	}
}

// genRangeInvalidTuple draws a $range argument tuple that is always rangeInvalid: arity 2 or 3 with exactly one
// GUARANTEED-bad position (a bad value, or a zero step when that position is the step), the rest valid fillers.
// One bad arg ⇒ rangeInt errors ⇒ ¬rangeValid. (Asserted by TestRegionRunGeneratorsHonest.)
func genRangeInvalidTuple(t *rapid.T) []value.Value {
	n := 2
	if rapid.Bool().Draw(t, "ri3") {
		n = 3
	}
	badPos := rapid.IntRange(0, n-1).Draw(t, "ribp")
	tup := make([]value.Value, n)
	for i := 0; i < n; i++ {
		switch {
		case i == badPos && i == 2 && rapid.Bool().Draw(t, "rizero"):
			tup[i] = value.Int32(0) // step == 0 → 34449
		case i == badPos:
			tup[i] = genRangeBadV(t)
		case i == 2:
			tup[i] = genRangeValidStepV(t) // a valid non-zero step filler
		default:
			tup[i] = value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rifill")))
		}
	}
	return tup
}
