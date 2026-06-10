package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateFromPartsExprOps is the $dateFromParts constructor, driven by the honest validYear / null / invalidYear
// cover via the single-proxy-part ('year') reduction (the spine owns the regions, conformance owns the generators).
var dateFromPartsExprOps = []string{"$dateFromParts"}

// isValidYear reports whether a value is an integer in [1,9999] — the value-level classifier the "date" success
// region's Domain (ClassifierToken "validYear") and the error closure ("invalidYear") are built on. A fractional
// double or an out-of-range int is numeric-kind yet NOT a valid year, so this is value-level, not kind-decidable.
// A FAITHFUL mirror of internal/expr/date.go evalDatePart + the [1,9999] year check (value.Integral64 is the same
// function prod uses; domain-algebra.md §0).
func isValidYear(v value.Value) bool {
	n, ok := value.Integral64(v)
	return ok && n >= 1 && n <= 9999
}

// The $dateFromParts 'year'-part operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and
// asserted in-Domain by the generator⊆Domain honesty meta-test (domain-algebra.md §5). The null region reuses
// genStrNullishV.

// genValidYearV draws the "date" success region operand — an integer in [1,9999] as an int32, int64, or an
// integral double (all three are integral per value.Integral64, so all construct a Date).
func genValidYearV(t *rapid.T) value.Value {
	y := rapid.IntRange(1, 9999).Draw(t, "vy")
	switch rapid.IntRange(0, 2).Draw(t, "vyk") {
	case 0:
		return value.Int32(int32(y))
	case 1:
		return value.Int64(int64(y))
	default:
		return value.Double(float64(y)) // an INTEGRAL double → accepted
	}
}

// genInvalidYearV draws the "invalid-year error" region operand — a non-nullish value that is NOT a valid year:
// a fractional double or an out-of-[1,9999] integer (→ 40515 / 40523), or a non-numeric value (→ 40515).
func genInvalidYearV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "iy") {
	case 0:
		return value.Double(float64(rapid.IntRange(1, 9999).Draw(t, "iyd")) + 0.5) // fractional → 40515
	case 1:
		return value.Int32(int32(rapid.SampledFrom([]int{0, 10000, -1, 30000}).Draw(t, "iyr"))) // out of [1,9999] → 40523
	case 2:
		return value.Str(genStr(t, "iys")) // non-numeric → 40515
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "iyb")) // non-numeric → 40515
	default:
		return value.Array{value.Int32(1)} // non-numeric → 40515
	}
}

// genDateFromPartsOperand roams the 'year'-part region's claimed domain across all three honest regions — a valid
// year (byteExact success), null (the null region), and an out-of-range / non-numeric value (the invalidYear
// error region) — one value of each so the §3.1 coverage proof has teeth on every region. The "dateFromParts"
// family's coverage generator (regionFamilies).
func genDateFromPartsOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "dfp") {
	case 0:
		return value.Int32(int32(rapid.IntRange(1, 9999).Draw(t, "dfpy"))) // validYear
	case 1:
		return value.Null{} // null
	case 2:
		return value.Int32(10000) // out of range → invalidYear
	default:
		return value.Str("x") // non-numeric → invalidYear
	}
}
