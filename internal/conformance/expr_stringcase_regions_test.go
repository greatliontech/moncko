package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// stringCaseExprOps are the coercing string-case operators driven by the honest coerceToString cover
// (string-coercible success / non-coercible error) — the spine owns the regions (catalogue.coerceStringPartition,
// shared with $substr*), conformance owns the generators. $strcasecmp is binary (its second operand is held at a
// valid string in the region runs; the agreement run roams it).
var stringCaseExprOps = []string{"$toLower", "$toUpper", "$strcasecmp"}

// genStringCaseCoercibleV draws the "string-coercible" success region's operand for the string-case ops — a
// string (mixed case / multibyte), an int/long, a DOUBLE (curated magnitudes + genFloat NaN/Inf/-0), a DECIMAL
// (the full decimalSamples), or a nullish (→ "" success, NO null region). The FULL coercible set (the same set
// $substr*'s genStringCoercibleV draws — they share coerceStringPartition): coerceToString is byteExact on every
// coercible kind, on two grounds — string/int/double (incl. NaN/Inf via genFloat) were proven by the prior
// lumped stringCase corpus (genCaseFieldV) green at @1000; Decimal128 (incl. NaN/Inf/-0/high-precision, which the
// prior corpus's simple-finite decimals did NOT cover) coerces via the shared BID canonical-string algorithm —
// moncko's driver Decimal128.String ports mongod's Decimal128::toString (same canonical form; the non-finite
// branch is the literal "NaN"/"Infinity"/"-Infinity") — and is validated byteExact at @1000 here. A Date (year
// in [0,9999]) → the UTC ISO string, bound to [dateTZ1990,dateTZ2200] (the proven byte-exact range). The closure
// (stringCoercible = isStringCoercibleVal) admits all of these, so the source stays in-Domain.
func genStringCaseCoercibleV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "scc") {
	case 0:
		return value.Str(rapid.SampledFrom([]string{"", "a", "ABC", "Héllo", "NAÏVE", "Mixed123", "日本ABC", "  Trim  ", "z9"}).Draw(t, "sccs"))
	case 1:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "scci")))
	case 2:
		return value.Int64(rapid.Int64().Draw(t, "sccl"))
	case 3:
		return value.Double(rapid.SampledFrom([]float64{0, 5.5, -2.5, 0.1, 1e20, 1e-7, 123456789012345.0, -0.000123456789, 99999.9}).Draw(t, "sccd"))
	case 4:
		return value.Double(genFloat(t)) // random double (incl. NaN/Inf/-0) → stress %g coercion
	case 5:
		return rapid.SampledFrom(decimalSamples).Draw(t, "sccdec")
	case 6:
		return genStrNullishV(t) // null/missing → "" (a SUCCESS — there is no null region)
	default:
		return value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "sccdate")) // → UTC ISO string
	}
}

// genStringCaseOperand roams the string-case ops' whole operand domain for the §8 coverage proof — a coercible
// value (the success region) and a non-coercible non-date value (the 16007 error region) — so every sampled
// operand is claimed by exactly one region.
func genStringCaseOperand(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "sco") == 0 {
		return genNonStringCoercibleV(t) // bool/array/document → 16007
	}
	return genStringCaseCoercibleV(t)
}
