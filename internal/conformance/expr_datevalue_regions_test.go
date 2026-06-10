package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateValueExprOps are the single-date-operand date operators driven by the honest date / null / non-date-error
// cover — $dateToParts (decompose) and the date arithmetic. They REUSE the dateExtract null/error sources
// (genStrNullishV / genNonDateV) and the isDateCoercible / nonDateCoercible closures; each applies its op to the
// date operand $a with every other argument held valid (genDateValueRegionSpec).
var dateValueExprOps = []string{"$dateToParts", "$dateAdd", "$dateSubtract", "$dateDiff", "$dateTrunc"}

// dateValueSafeMillis bounds the per-outcome "date" SUCCESS region's Datetime operand to a representative window
// (≈1990–2200) where date arithmetic byteExact-SUCCEEDS on both backends. This region's §3.1 contract is byteExact
// SUCCESS, so its operands must all succeed: $dateAdd/$dateSubtract/$dateTrunc on an extreme Datetime overflow the
// representable range and ERROR (moncko now mirrors mongod's guards — 5166406 / 159 / 5166308 / 5439000-2,
// internal/expr/datemath.go), and a both-backends-ERROR is not a byteExact success. Overflow is therefore a
// separate outcome, exercised in the agreement run (TestDiffDateArithOverflow) rather than smuggled into this
// success region — keeping the region honest (the dateExtract source genDateCoercibleV may roam the full int64
// range because component EXTRACTION never overflows; the arithmetic atoms here cannot).
const (
	dateValueSafeMin = int64(631152000000)  // 1990-01-01 UTC, millis
	dateValueSafeMax = int64(7258118400000) // 2200-01-01 UTC, millis
)

// genDateValueDateV draws the "date" success region operand — a Datetime in the non-overflowing window, or a
// Timestamp / ObjectID (both coerce to in-range millis — ≤ ~year 2106 — so date arithmetic never overflows).
func genDateValueDateV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "dvdv") {
	case 0:
		return value.Datetime(rapid.Int64Range(dateValueSafeMin, dateValueSafeMax).Draw(t, "dvdt"))
	case 1:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "dvtT"), I: rapid.Uint32().Draw(t, "dvtI")}
	default:
		return genOID(t)
	}
}
