package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// substrExprOps are the coercing substring operators driven by the honest string-coercible / non-coercible-error
// cover (the spine owns the regions, mongotest owns the generators).
var substrExprOps = []string{"$substrBytes", "$substr", "$substrCP"}

// isStringCoercibleVal reports whether coerceToString SUCCEEDS on a value — string/symbol/code, a number
// (int/long/double/decimal), or a nullish (null/missing/undefined → ""). The value-level classifier the "string-
// coercible" success region's Domain (ClassifierToken "stringCoercible") is built on. A FAITHFUL mirror of
// internal/expr/string.go coerceToString's nil-error cases (domain-algebra.md §0).
func isStringCoercibleVal(v value.Value) bool {
	switch v.(type) {
	case value.Str, value.Symbol, value.JavaScript,
		value.Int32, value.Int64, value.Double, value.Decimal,
		value.Null, value.Missing, value.Undefined:
		return true
	default:
		return false
	}
}

// isDateOrTimestampVal reports whether a value is a Datetime or Timestamp — the kinds coerceToString loud-fails
// (Unimplemented 115) in moncko though mongod coerces them. They are EXCLUDED from both $substr* regions (a
// deliberate divergence), so the error closure "nonStringCoercible" subtracts them.
func isDateOrTimestampVal(v value.Value) bool {
	switch v.(type) {
	case value.Datetime, value.Timestamp:
		return true
	default:
		return false
	}
}

// The $substr* operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and asserted in-Domain by
// the generator⊆Domain honesty meta-test (domain-algebra.md §5).

// genStringCoercibleV draws the "string-coercible" success region operand — a string, an int32/int64, a DOUBLE
// (%g, incl. NaN/Inf/-0 via genFloat), a DECIMAL (canonical Decimal128 string), or a nullish (null/missing → "").
// The FULL coercible set: coerceToString is byteExact on every coercible kind — the string-case ops share
// coerceStringPartition and proved double (incl. NaN/Inf) and decimal (incl. NaN/Inf/-0/high-precision) byteExact
// at conformance @1000, and $substr*'s success holds index 0 / length 1000 (the whole coerced string), so the
// substring equals the coerced string the string-case ops prove. Date/Timestamp are excluded (loud-unimplemented
// 115). A nullish operand is a SUCCESS here ("") — there is no null region.
func genStringCoercibleV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "scv") {
	case 0:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abcdef", "héllo", "日本語AB"}).Draw(t, "scs"))
	case 1:
		return value.Int32(int32(rapid.IntRange(-5, 500).Draw(t, "sci")))
	case 2:
		return value.Int64(int64(rapid.IntRange(-5, 500).Draw(t, "scl")))
	case 3:
		return value.Double(rapid.SampledFrom([]float64{0, 5.5, -2.5, 0.1, 1e20, 1e-7, -0.000123456789, 99999.9}).Draw(t, "scd"))
	case 4:
		return value.Double(genFloat(t)) // random double incl. NaN/Inf/-0 → %g coercion
	case 5:
		return rapid.SampledFrom(decimalSamples).Draw(t, "scdec")
	default:
		return genStrNullishV(t) // null/missing → "" (a SUCCESS, no null region)
	}
}

// genNonStringCoercibleV draws the "non-coercible error" region operand — a non-coercible, non-date value
// (bool/array/document → 16007). Date/Timestamp are deliberately NOT drawn (they loud-fail 115, not 16007).
func genNonStringCoercibleV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "nsc") {
	case 0:
		return value.Bool(rapid.Bool().Draw(t, "nscb"))
	case 1:
		return value.Array{value.Int32(1)}
	default:
		d := value.NewDocument()
		d.Set("k", value.Int32(1))
		return d
	}
}

// genSubstrOperand roams the substr region's claimed domain across both honest regions — a string-coercible value
// (byteExact success) and a non-coercible value (the 16007 error region) — so the §3.1 coverage proof has teeth on
// each. The "substr" family's coverage generator (regionFamilies).
func genSubstrOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "sov") {
	case 0:
		return value.Str("abc") // string-coercible
	case 1:
		return value.Int32(7) // string-coercible (number)
	case 2:
		return value.Null{} // string-coercible (→ "")
	default:
		return value.Bool(true) // non-coercible → 16007
	}
}
