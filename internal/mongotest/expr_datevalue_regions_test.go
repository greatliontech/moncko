package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateValueExprOps are the single-date-operand date operators driven by the honest date / null / non-date-error
// cover — $dateToParts (decompose) and the date arithmetic. They REUSE the dateExtract null/error sources
// (genStrNullishV / genNonDateV) and the isDateCoercible / nonDateCoercible closures; each applies its op to the
// date operand $a with every other argument held valid (genDateValueRegionSpec).
var dateValueExprOps = []string{"$dateToParts", "$dateAdd", "$dateSubtract", "$dateDiff", "$dateTrunc"}

// dateValueSafeMillis bounds the success region's Datetime operand to a window (≈1990–2200) where date ARITHMETIC
// does not overflow on EITHER backend. The dateExtract success source genDateCoercibleV draws the full int64
// Datetime range — sound there, because component EXTRACTION never overflows — but $dateAdd/$dateSubtract/
// $dateTrunc on an extreme Datetime (e.g. int64 min) overflow: mongod errors 5166406, while moncko silently wraps
// (a filed bug, docs/issues/date-arith-overflow.md). So the date-arithmetic success region's §3.1 true edge is
// the non-overflowing range; the generator is narrowed to it until the moncko overflow guard lands. (The old
// dateMath corpus already used exactly this window — see genDateMathDoc.)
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
