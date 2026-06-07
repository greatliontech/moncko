package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// stringConcatExprOps are the string-required operators driven by the "string" region.
var stringConcatExprOps = []string{"$concat", "$strLenBytes", "$strLenCP"}

// genStringConcatOperand roams the string region's claimed operand domain — a string (byteExact success,
// OperandOther), an int (→ non-string error, rides free), and null (→ null) — one value of each claimed kind
// drawn so the §3.1 coverage proof has teeth. The shared coverage generator for the string-input families
// (string-required, the byteExact string cluster, regex, object, array-logical, the date cluster, ts).
func genStringConcatOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "sck") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "sci")))
	case 1:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "日本語"}).Draw(t, "scs")) // OperandOther
	}
}
