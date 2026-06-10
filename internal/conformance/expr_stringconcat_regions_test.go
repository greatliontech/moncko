package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// isStringVal reports whether a value is a BSON string — the value-level classifier the "string" success region's
// Domain (ClassifierToken "isString") and the non-string error closures are built on (a string is OperandOther,
// which operandKind cannot single out from a bool/array/date).
func isStringVal(v value.Value) bool {
	_, ok := v.(value.Str)
	return ok
}

// genStringConcatOperand roams the string region's operand domain for the §8 coverage proof — a string (the
// success region), null (the $concat null / the $strLen non-string-error region), and an int (the non-string
// error region) — so every sampled operand is claimed by exactly one region of each atom's partition. Still the
// SHARED coverage generator for the other string-input families (the byteExact cluster, regex, object, …).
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

// The string per-region operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and asserted
// in-Domain by the generator⊆Domain honesty meta-test (docs/design/domain-algebra.md §5).

// genStringV draws a string operand for the "string" success region (incl. empty, ASCII, and multibyte UTF-8).
func genStringV(t *rapid.T) value.Value {
	return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "ABC", "héllo", "naïve", "日本語", "  x  "}).Draw(t, "sv"))
}

// genStrNullishV draws $concat's "null" region operand — an explicit null or a missing value (regionFieldDoc
// drops a Missing field), both making $concat short-circuit to null.
func genStrNullishV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "snull") {
		return value.Null{}
	}
	return value.Missing{}
}

// genConcatNonStringV draws $concat's "non-string error" operand — a NON-string, NON-nullish value (an int, a
// bool, or an array) → 16702. (A nullish operand is the null region, not this one.)
func genConcatNonStringV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "cns") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "cni")))
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "cnb"))
	default:
		return value.Array{value.Int32(1)}
	}
}

// genStrLenNonStringV draws $strLen's "non-string error" operand — ANY non-string value, INCLUDING nullish
// ($strLen errors on null/missing, 34473/34471, unlike $concat which returns null).
func genStrLenNonStringV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "lns") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "lni")))
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "lnb"))
	case 2:
		return value.Array{value.Int32(1)}
	case 3:
		return value.Null{}
	default:
		return value.Missing{}
	}
}
