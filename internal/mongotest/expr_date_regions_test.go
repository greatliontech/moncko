package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// genDateToStringOperand roams $dateToString's claimed operand domain — a date-coercible "other" (the
// success / non-date 16006 error, riding free) and null (→ the onNull value) — one of each claimed kind so
// the §8 coverage proof has teeth. The "dateToString" family's coverage generator (regionFamilies); the
// corpus emits no numeric date operand. (dateValue uses genStringConcatOperand, dateFromParts uses
// genNumericKindsOperand.)
func genDateToStringOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 1).Draw(t, "d2s") {
	case 0:
		return value.Null{}
	default:
		return value.Str("x") // an "other" (stands in for the date-coercible / non-date OperandOther corpus)
	}
}
