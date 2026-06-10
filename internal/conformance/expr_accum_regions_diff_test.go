//go:build conformance

package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genAccumFieldV draws the accumExpr operand field "a" — a byteExact-safe value for EVERY accumExpr op (the run
// applies all six to the same operand). The numeric space is FINITE: a non-finite NaN/±Inf operand is EXCLUDED
// from this byteExact corpus because the $sum/$avg/$stdDev result then carries non-contractual NaN-payload /
// ±Inf-cancellation bytes — the SAME boundary already deferred for the $group accumulators (group-sum-double-
// summation.md for double NaN/±Inf, decimal-update-bytes.md for the decimal NaN payload); this region rides those
// deferrals rather than re-asserting byteExact where it is known not to hold. All FINITE numeric types fold
// byteExact — incl. decimals, which $stdDev coerces to double (the kernel's value.CoerceToDouble, matching
// mongod's input.coerceToDouble). A value-equal tie that differs in bytes (0.0/-0.0, a Decimal128 cohort, or a
// cross-type Int32/Double pair) is byteExact because the expression $min/$max keep the FIRST occurrence (MinExpr/
// MaxExpr), exactly as mongod's classic engine does. A non-numeric / nullish operand is a SUCCESS (skipped → 0
// for $sum, null otherwise), never an error — so there is no error or null region, only this byteExact total region.
func genAccumFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "afv") {
	case 0, 1:
		return genFiniteNum(t) // a finite numeric scalar
	case 2:
		return rapid.SampledFrom([]value.Value{value.Str("x"), value.Str(""), value.Str("zzz"), value.Bool(true)}).Draw(t, "afs")
	case 3:
		return value.Null{}
	case 4:
		return value.Array{} // empty fold → $sum 0, others null
	case 5:
		return genAccumNumArray(t)
	default:
		return genAccumMixedArray(t)
	}
}

// genFiniteNum draws one finite numeric value of an independently-chosen type — int32 / int64 / finite double
// (incl. -0.0) / finite Decimal128 (incl. cohorts like "1.5"/"1.50"). Mixed within an array, these exercise the
// cross-type fold AND the value-equal-byte-distinct ties the keep-first $min/$max resolves.
func genFiniteNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "anty") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-100, 100).Draw(t, "an32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "an64")))
	case 2:
		return value.Double(rapid.SampledFrom(sumFiniteDoubles).Draw(t, "and"))
	default:
		return genFiniteDecimal(t)
	}
}

// genAccumNumArray draws an array of finite numeric values, each an independently-chosen type — exercising the
// fold over many values, cross-type summation, and (for $min/$max) keep-first ties across types and cohorts.
func genAccumNumArray(t *rapid.T) value.Array {
	n := rapid.IntRange(0, 6).Draw(t, "anl")
	arr := make(value.Array, n)
	for k := range arr {
		arr[k] = genFiniteNum(t)
	}
	return arr
}

// genAccumMixedArray inserts one non-numeric element (a string / null / bool) into a finite numeric array:
// $sum/$avg/$stdDev skip it, $min/$max may return it (it is value-distinct from every number — BSON type-orders
// non-numerics away from numbers — so it never participates in a tie).
func genAccumMixedArray(t *rapid.T) value.Array {
	arr := genAccumNumArray(t)
	extra := rapid.SampledFrom([]value.Value{value.Str("s"), value.Null{}, value.Bool(false)}).Draw(t, "amx")
	pos := rapid.IntRange(0, len(arr)).Draw(t, "amp")
	out := make(value.Array, 0, len(arr)+1)
	out = append(out, arr[:pos]...)
	out = append(out, extra)
	out = append(out, arr[pos:]...)
	return out
}

// genAccumDoc / genAccumSpec drive the "any value" region run: the operand field "a" from genAccumFieldV, and a
// single-argument application {r: {$op: "$a"}} of a sampled accumExpr op (the 1-arg fold-over-array / scalar path).
func genAccumDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genAccumFieldV, "a")
}

func genAccumSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(accumExprOps).Draw(t, "aop")
	return bD(bE("r", bD(bE(op, "$a"))))
}
