package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// bitwiseExprOps are the integer bitwise operators driven by the "int/long" region.
var bitwiseExprOps = []string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}

// genBitwiseOperand roams the bitwise region's claimed operand domain — int/long (byteExact success), double
// (→ TypeMismatch, rides free), null (→ null), and a non-numeric "other" (→ error, rides free) — one value
// of each numericKind drawn uniformly so the §3.1 coverage proof has teeth on every claimed kind. The "bitwise"
// family's coverage generator (regionFamilies); decimal is deliberately absent (the differential corpus emits
// none, so the region does not claim it).
func genBitwiseOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "bk") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "bi"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "bl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x") // an "other" (non-numeric) kind
	}
}
