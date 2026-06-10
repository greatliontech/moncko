package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// bitwiseExprOps are the integer bitwise operators, driven per-outcome by the int/long / null / non-integer
// error regions (region-outcome-split).
var bitwiseExprOps = []string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}

// genBitwiseOperand roams the bitwise family's claimed operand domain — int/long (the "int/long" byteExact
// success region), double and a non-numeric "other" (the "non-integer error" region), and null (the "null"
// region) — one value of each kind drawn uniformly so the §3.1 coverage proof has teeth on every claimed kind.
// The "bitwise" family's coverage generator (regionFamilies); decimal is deliberately absent (the differential
// corpus emits none, so no region claims it).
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

// The bitwise per-region operand SOURCES — hermetic so the conformance differential (genDoc, derived via
// regionFieldDoc) and the generator⊆Domain honesty meta-test read one source (docs/design/domain-algebra.md §5).

// genBitIntLong draws an int/long bitwise operand for the "int/long" success region — full-range, exercising
// the int∘int→int vs any-long→long result-type rule and sign-extension into the int64 fold.
func genBitIntLong(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "bil") {
		return value.Int32(rapid.Int32().Draw(t, "bi"))
	}
	return value.Int64(rapid.Int64().Draw(t, "bl"))
}

// genBitNullishV draws the "null" region's operand — an explicit null or a missing value (regionFieldDoc drops a
// Missing field, so the field path resolves missing); both are nullish, both make a bitwise op return null.
func genBitNullishV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "bnull") {
		return value.Null{}
	}
	return value.Missing{}
}

// genBitNonInteger draws a non-int/long operand a bitwise op rejects for the "non-integer error" region — a
// double (TypeMismatch 14) or a non-numeric string/bool (14 for the variadic ops, 28765 for $bitNot's numeric()
// check) — the {double, other} error-region kinds.
func genBitNonInteger(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "bni") {
	case 0:
		return value.Double(genFloat(t))
	case 1:
		return value.Str("x")
	default:
		return value.Bool(rapid.Bool().Draw(t, "bnb"))
	}
}
