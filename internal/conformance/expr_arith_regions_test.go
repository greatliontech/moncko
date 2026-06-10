package conformance

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// isArithByteNumeric reports whether a value is a numeric operand on which arith's byteExact success genuinely
// holds: an int/long, ANY decimal (decimal NaN/±Inf encode CANONICALLY → byteExact), or a FINITE double. A
// non-finite double (±Inf/NaN) is EXCLUDED — it yields a non-byte-contractual NaN through $mod (and NaN payloads
// diverge generally), so it is characterized by the agreement run (TestDiffArithmeticRapid, $expr-boolean,
// NaN-byte-safe), not a byteExact region. The success regions' ClassifierToken Domain (domain-algebra.md §0).
func isArithByteNumeric(v value.Value) bool {
	if !value.IsNumeric(v) {
		return false
	}
	if d, ok := v.(value.Double); ok {
		f := float64(d)
		return !math.IsInf(f, 0) && !math.IsNaN(f)
	}
	return true // int/long/decimal (decimal NaN/±Inf are canonical, hence byteExact)
}

// genArithFiniteDoubleV draws a FINITE double — the arith byteExact success regions exclude non-finite doubles
// (above), so their sources never emit one (the corpus⊆Domain honesty invariant).
func genArithFiniteDoubleV(t *rapid.T) value.Value {
	return value.Double(rapid.Float64Range(-1e15, 1e15).Draw(t, "afd"))
}

// arithStrictExprOps / arithDateExprOps are the two arith op-groups the per-outcome regions drive: $multiply/
// $divide/$mod reject Date (arithStrictPartition), $add/$subtract accept it (arithDatePartition).
var arithStrictExprOps = []string{"$multiply", "$divide", "$mod"}
var arithDateExprOps = []string{"$add", "$subtract"}

// isDateVal reports whether a value is a BSON Datetime — the value-level classifier $add/$subtract's
// "numeric-or-date" success and "non-numeric-non-date" error closures are built on (a Date is OperandOther,
// indistinguishable by kind from a string).
func isDateVal(v value.Value) bool {
	_, ok := v.(value.Datetime)
	return ok
}

// genArithCoverageV roams the operand domain BOTH arith partitions CLAIM — every byteExact numeric (success;
// finite double via genArithFiniteDoubleV + int/long + decimal incl. canonical NaN/±Inf), a Date (success for
// $add/$subtract, the error region for $multiply/$divide/$mod), nullish (null), and a non-numeric non-date
// scalar (error) — so the §8 coverage/consistency proofs have teeth on each region of each op-group's partition.
// It deliberately draws ONLY FINITE doubles: a non-finite double is BEYOND the byteExact region's true edge
// (its $mod result is a non-byte-contractual NaN, surface.md §3.1 "until byte-exactness breaks"), so it is
// agreement-only — covered by TestDiffArithmeticRapid's outcome-parity (NaN-byte-safe), not a region (regions ⊥
// agreement, domain-algebra.md §6). This narrowing is DECLARED (the arithByteNumeric Domain excludes it), not
// the hidden generator-narrowing §3.1 warns against. The "arith" family's coverage generator.
func genArithCoverageV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "ak") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "ai")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "al")))
	case 2:
		return genArithFiniteDoubleV(t)
	case 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "adec")
	case 4:
		return value.Datetime(int64(rapid.IntRange(-1_000_000, 5_000_000_000).Draw(t, "adt")))
	case 5:
		return value.Null{}
	default:
		return rapid.SampledFrom([]value.Value{value.Str("x"), value.Bool(true), value.Array{value.Int32(1)}}).Draw(t, "ao")
	}
}

// The arith per-region operand SOURCES — hermetic, derived into the corpus by regionFieldDoc and asserted
// in-Domain by the generator⊆Domain honesty meta-test (domain-algebra.md §5). The null region reuses
// genStrNullishV (a null or a missing field).

// genArithNumericV draws a numeric operand (int/long/double/decimal) — the arithStrict success region and part
// of the arithDate success region.
func genArithNumericV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "anv") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "ani")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "anl")))
	case 2:
		return genArithFiniteDoubleV(t)
	default:
		return rapid.SampledFrom(decimalSamples).Draw(t, "andec")
	}
}

// genArithDateOperandV draws a Datetime — the arithDate success region's date case ($a±0 → date).
func genArithDateOperandV(t *rapid.T) value.Value {
	return value.Datetime(int64(rapid.IntRange(-1_000_000, 5_000_000_000).Draw(t, "adov")))
}

// genArithNumOrDateV draws the arithDate "numeric-or-date" success operand — a numeric OR a Date.
func genArithNumOrDateV(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "andd") == 0 {
		return genArithDateOperandV(t)
	}
	return genArithNumericV(t)
}

// genArithNonNumNonDateV draws the arithDate "non-numeric error" operand — a string/bool/array (non-numeric,
// non-Date, non-nullish → TypeMismatch).
func genArithNonNumNonDateV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "annd") {
	case 0:
		return value.Str(rapid.SampledFrom([]string{"x", "", "abc"}).Draw(t, "anns"))
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "annb"))
	default:
		return value.Array{value.Int32(1)}
	}
}

// genArithStrictErrorV draws the arithStrict "non-numeric error" operand — ANY OperandOther: a string/bool/array
// OR a Date (which $multiply/$divide/$mod reject, unlike $add/$subtract).
func genArithStrictErrorV(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "ase") == 0 {
		return genArithDateOperandV(t)
	}
	return genArithNonNumNonDateV(t)
}
