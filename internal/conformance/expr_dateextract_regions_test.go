package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateExtractExprOps are the UTC date-component extractors driven by the honest date / null / non-date-error
// cover (the family's operator set; the spine owns the regions, conformance owns the generators).
var dateExtractExprOps = []string{
	"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
	"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear",
}

// isDateCoercibleVal reports whether a value is one coerceToDate accepts (Datetime/Timestamp/ObjectID) — the
// value-level classifier the "date" success region's Domain (ClassifierToken "isDateCoercible") and the error
// closure ("nonDateCoercible") are built on. All three are OperandOther, so operandKind cannot single them out.
// A FAITHFUL mirror of internal/expr/date.go coerceToDateMillis (domain-algebra.md §0).
func isDateCoercibleVal(v value.Value) bool {
	switch v.(type) {
	case value.Datetime, value.Timestamp, value.ObjectID:
		return true
	default:
		return false
	}
}

// The date per-region operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and asserted
// in-Domain by the generator⊆Domain honesty meta-test (domain-algebra.md §5). The null region reuses
// genStrNullishV (a null or a missing field).

// genDateCoercibleV draws the "date" success region operand — a Datetime, Timestamp, or ObjectID.
func genDateCoercibleV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "dcv") {
	case 0:
		return value.Datetime(rapid.Int64().Draw(t, "dcvd"))
	case 1:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "dcvtT"), I: rapid.Uint32().Draw(t, "dcvtI")}
	default:
		return genOID(t)
	}
}

// genNonDateV draws the "non-date error" region operand — a non-date-coercible, non-nullish value (an int/double/
// string/bool/array/document), which every extractor rejects with 16006.
func genNonDateV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "ndv") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "ndi"))
	case 1:
		return value.Double(genFloat(t))
	case 2:
		return value.Str(genStr(t, "nds"))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "ndb"))
	case 4:
		return value.Array{value.Int32(1)}
	default:
		d := value.NewDocument()
		d.Set("k", value.Int32(1))
		return d
	}
}

// genDateExtractOperand roams the date region's claimed operand domain across all three honest regions — a date
// (byteExact success, lands in OperandOther), an int/double (→ 16006, the non-date error region), and null (→ the
// null region) — one value of each claimed kind so the §3.1 coverage proof has teeth on every region. The
// "dateExtract" family's coverage generator (regionFamilies).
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
