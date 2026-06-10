package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// accumNExprOps are the {n, input} accumulators mongod exposes as ExpressionFromAccumulatorN: $minN/$maxN (the n
// smallest/largest) and $firstN/$lastN (the first/last n in input order). With 'n' held valid, an ARRAY input is
// the logicalOrdered success and a NON-array input (incl nullish) is the 5788200 error (catalogue.AccumNExprPartitions).
// The n-validation / spec-shape space is a regions-⊥-agreement run (TestDiffAccumNExprAgreement).
var accumNExprOps = []string{"$minN", "$maxN", "$firstN", "$lastN"}

// genAccumNNum draws a numeric element of ONE concrete type (no -0.0). All numerics in an array share this type,
// so no value-equal-but-byte-distinct or cross-type numeric tie can arise — $minN/$maxN's choice AMONG several
// value-equal instances (which type/cohort/sign it keeps, and where it lands) is non-contractual (the SBE
// $group engine and the classic expression engine differ), exactly the case the $group N-differential also
// avoids by using single-type inputs. A same-value-same-type tie is byte-identical, so it is logicalOrdered-safe.
func genAccumNNum(t *rapid.T, numType int) value.Value {
	switch numType {
	case 0:
		return value.Int32(int32(rapid.IntRange(-10, 10).Draw(t, "ani32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-10, 10).Draw(t, "ani64")))
	default:
		return value.Double(rapid.SampledFrom([]float64{0, 0.5, 1.5, -2.5, 3.25, 7, -4}).Draw(t, "and"))
	}
}

// genAccumNArrayV draws the "array" success-region operand — an array (possibly empty) whose numeric elements are
// all one concrete type, mixed with non-numerics (string/bool/null), which BSON-type-order away from the numbers
// and so never tie one. Every element is returned VERBATIM by the kernel (no computation), so the selected array
// agrees logicalOrdered.
func genAccumNArrayV(t *rapid.T) value.Value {
	numType := rapid.IntRange(0, 2).Draw(t, "annt")
	n := rapid.IntRange(0, 6).Draw(t, "anl")
	arr := make(value.Array, n)
	for k := range arr {
		switch rapid.IntRange(0, 4).Draw(t, "anek") {
		case 0, 1:
			arr[k] = genAccumNNum(t, numType)
		case 2:
			arr[k] = value.Str(rapid.SampledFrom([]string{"a", "b", "", "z"}).Draw(t, "anes"))
		case 3:
			arr[k] = value.Null{}
		default:
			arr[k] = value.Bool(rapid.Bool().Draw(t, "aneb"))
		}
	}
	return arr
}

// genAccumNNonArrayV draws the "non-array error" region operand — a non-array value (number/string/bool/null/
// document); each makes 'input' a non-array, so the expression raises 5788200. (A nullish input is this error,
// NOT a null result — there is no null region.)
func genAccumNNonArrayV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "ann") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "anni")))
	case 1:
		return value.Str(rapid.SampledFrom([]string{"x", "yy"}).Draw(t, "anns"))
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "annb"))
	case 3:
		return value.Null{}
	default:
		d := value.NewDocument()
		d.Set("k", value.Int32(1))
		return d
	}
}

// genAccumNCoverageV roams the operand domain BOTH regions claim — an array (the success region) and a non-array
// (the 5788200 error region) — so the §3.1 coverage proof has teeth on each.
func genAccumNCoverageV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "ancov") {
		return value.Array{value.Int32(1), value.Int32(2)}
	}
	return genAccumNNonArrayV(t)
}
