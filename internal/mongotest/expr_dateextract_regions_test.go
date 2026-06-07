package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateExtractExprOps are the UTC date-component extractors driven by the "date" region (the family's operator
// set; the spine owns the region, mongotest owns the generators).
var dateExtractExprOps = []string{
	"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
	"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear",
}

// genDateExtractOperand roams the date region's claimed operand domain — a date (byteExact success, lands in
// OperandOther), an int/double (→ 16006, rides free), and null (→ null) — one value of each claimed kind so
// the §3.1 coverage proof has teeth. The "dateExtract" family's coverage generator (regionFamilies).
func genDateExtractOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "dek") {
	case 0:
		return value.Datetime(rapid.Int64().Draw(t, "det")) // a date → OperandOther (the success case)
	case 1:
		return value.Int32(rapid.Int32().Draw(t, "dei"))
	case 2:
		return value.Double(genFloat(t))
	default:
		return value.Null{}
	}
}
