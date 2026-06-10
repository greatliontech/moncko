//go:build conformance

package conformance

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $round/$trunc per-region corpora derive from the VALUE-operand sources via regionFieldDoc (so the corpus
// cannot drift from each region's Domain); genRoundValueSpec applies the op to $n with a VALID precision (or the
// 1-arg form, precision 0). The positional precision-INVALID space is the agreement run below (regions ⊥
// agreement) — the old single mixed run (value + precision + arity all riding free) is replaced.

func genRoundExactDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genRoundExactV, "n") }
func genRoundDoubleDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genRoundDoubleV, "n")
}
func genRoundNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genRoundNullishV, "n")
}
func genRoundErrorDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genNonNumeric, "n") }

// genRoundValueSpec applies $round/$trunc to $n with a VALID precision — modest [-12, 12] (an extreme precision
// over-extends a decimal past 34 significant digits, where ericlagergren and Intel-BID disagree on the
// trailing-zero exponent; the decimal-math-ops.md boundary) — or the 1-arg form (precision 0).
func genRoundValueSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(roundTruncExprOps).Draw(t, "rtop")
	var inner any = "$n"
	if rapid.IntRange(0, 2).Draw(t, "rprec") != 0 {
		inner = bson.A{"$n", int32(rapid.IntRange(-12, 12).Draw(t, "rpv"))}
	}
	return bD(bE("r", bD(bE(op, inner))))
}

// --- precision-error agreement run (regions ⊥ agreement, domain-algebra.md §6) ---

// genRoundPrecErrDoc seeds {_id, n} with a VALID numeric value (int/long/decimal) so the outcome is the
// PRECISION error (the value is evaluated first and succeeds), not a value error.
func genRoundPrecErrDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genRoundExactV, "n")
}

// genRoundPrecErrSpec applies $round/$trunc to a valid $n with an INVALID precision: out-of-range (51083), a
// non-integral double (51082), a >int32 long (51082), or a non-numeric (16004) — both backends reject with the
// same data-dependent code.
func genRoundPrecErrSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(roundTruncExprOps).Draw(t, "rtpop")
	var prec any
	switch rapid.IntRange(0, 3).Draw(t, "rpe") {
	case 0:
		prec = rapid.SampledFrom([]int32{-21, 101, -100, 200}).Draw(t, "rpoor") // out of [-20,100] → 51083
	case 1:
		prec = 2.5 // non-integral → 51082
	case 2:
		prec = int64(5000000000) // > int32 → 51082
	default:
		prec = "x" // non-numeric → 16004
	}
	return bD(bE("r", bD(bE(op, bson.A{"$n", prec}))))
}

// TestDiffRoundTruncPrecisionError is the $round/$trunc precision agreement differential (regions ⊥ agreement,
// docs/design/domain-algebra.md §6): a valid value with an INVALID precision arg, asserting both backends reject
// with the same code. It covers the positional Pos-1 precision-error space the per-outcome value regions (which
// hold a valid precision) narrow away. The arity error (28667) is the separate structural exprParseError row.
func TestDiffRoundTruncPrecisionError(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectErrorTrial(6, genRoundPrecErrDoc, genRoundPrecErrSpec)
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
