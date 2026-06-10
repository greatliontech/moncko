package conformance

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// tsExprOps are the Timestamp field extractors, driven per-outcome by the timestamp / null / non-timestamp
// error regions (region-outcome-split; docs/design/surface.md §3.1).
var tsExprOps = []string{"$tsSecond", "$tsIncrement"}

// isTimestamp reports whether a value is a BSON Timestamp — the value-level classifier the "timestamp" success
// region's Domain (ClassifierToken "isTimestamp") and the "tsError" closure are built on (a Timestamp is
// OperandOther, which operandKind cannot single out from a string/date/array).
func isTimestamp(v value.Value) bool {
	_, ok := v.(value.Timestamp)
	return ok
}

// genTsOperand roams the ts family's whole operand domain for the §8 coverage proof — a Timestamp (the success
// region), null (the null region), and a non-timestamp non-nullish int/string (the error region) — so every
// sampled operand is claimed by exactly one region.
func genTsOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "tso") {
	case 0:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "tsoT"), I: rapid.Uint32().Draw(t, "tsoI")}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "tsoi"))
	default:
		return value.Str("x")
	}
}

// The ts per-region operand SOURCES — hermetic, derived into the differential corpus by regionFieldDoc and
// asserted in-Domain by the generator⊆Domain honesty meta-test (docs/design/domain-algebra.md §5).

// genTimestampV draws a Timestamp operand for the "timestamp" success region (byteExact → a NumberLong).
func genTimestampV(t *rapid.T) value.Value {
	return value.Timestamp{T: rapid.Uint32().Draw(t, "tvT"), I: rapid.Uint32().Draw(t, "tvI")}
}

// genTsNullishV draws the "null" region's operand — an explicit null, a missing value, or a BSON undefined.
// regionFieldDoc drops a Missing field (the path resolves missing); undefined stores as a real BSON undefined
// element. All three are nullish (prod isNullish, internal/expr/operators.go) and yield a null result; including
// Undefined is the value-level family that exercises operandKind's Undefined→OperandNullish arm (the regression
// the §3.1 null-region honesty proof relies on, mirroring prod's null/missing/undefined short-circuit set).
func genTsNullishV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "tnull") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	default:
		return value.Undefined{}
	}
}

// genTsErrorV draws the "non-timestamp error" region's operand — a non-timestamp, non-nullish value (an int, a
// string, a bool, an array, a Datetime, or a document) — each making $tsSecond/$tsIncrement raise 5687301/5687302.
func genTsErrorV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "tev") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "tei"))
	case 1:
		return value.Str("x")
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "teb"))
	case 3:
		return value.Array{value.Int32(1)}
	case 4:
		return value.Datetime(rapid.Int64().Draw(t, "ted"))
	default:
		d := value.NewDocument()
		d.Set("k", value.Int32(1))
		return d
	}
}
