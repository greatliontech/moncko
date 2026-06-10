//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $range MIXED / runtime-determined multi-operand space — covered by an AGREEMENT differential, not a
// region (docs/design/domain-algebra.md §6: regions ⊥ agreement). The per-outcome region runs
// (expr_range_regions_diff_test.go) drive STATICALLY-known valid/invalid tuples so each region's §3.1 claim is
// honest; that narrowing leaves the space the static generators cannot classify: a field-path arg whose
// runtime kind/value varies per document (valid on one doc, an error on another), and an all-integral but
// OVER-LARGE tuple (±2e9 → ExceededMemoryLimit) — the coverage the old single lumped run carried via its
// field-path + ±2e9 args. This test restores it by asserting both backends AGREE on the outcome
// (compareResults: byte-equal success arrays, or an identical rejection code) without declaring what it is —
// the same factoring bitwise uses (TestDiffBitwiseMixedAgreement) and arith uses (TestDiffArithmeticRapid).

// genRangeMixedField draws a $range corpus field across ALL kinds: an integral int/long/double (operable), a
// non-integral double and a string/bool (→ 3444x), null or missing (→ 3444x — nullish is an error for $range,
// not a null result), and a ±2e9 magnitude (the over-large-result driver). The mixed kinds and their per-doc
// variation are the point — this is the space the homogeneous region runs deliberately avoid.
func genRangeMixedField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "rmf") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rmfi")))
	case 3:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rmfl")))
	case 4:
		return value.Double(float64(rapid.IntRange(-8, 8).Draw(t, "rmfd"))) // integral double
	case 5:
		return value.Double(1.5) // non-integral
	case 6:
		return value.Str("x")
	case 7:
		return value.Int32(rapid.SampledFrom([]int32{-2000000000, 2000000000}).Draw(t, "rmfbig")) // over-large driver
	default:
		return value.Bool(true)
	}
}

// genRangeMixedArg draws a $range argument: a field path ($a/$b/$c — any kind, via genRangeMixedField), or a
// constant — a small int (incl. 0, exercising the step-zero check when drawn for the step), a ±2e9 magnitude
// (over-large), a non-integral 1.5, or a non-numeric "x". Whichever results, both backends must agree.
func genRangeMixedArg(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "rma") {
	case 0, 1:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "rmfp")
	case 2:
		return int32(rapid.IntRange(-8, 8).Draw(t, "rmci"))
	case 3:
		return rapid.SampledFrom([]int32{-2000000000, 2000000000}).Draw(t, "rmcbig")
	case 4:
		return 1.5
	case 5:
		return "x"
	default:
		return int32(0) // step-zero when drawn for the step argument
	}
}

// genRangeMixedDoc seeds {_id, a, b, c} with arbitrary-kind fields (genRangeMixedField) — the corpus the mixed
// agreement run projects over.
func genRangeMixedDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genRangeMixedField(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genRangeMixedSpec applies $range to 2 or 3 MIXED args → {r: {$range: [...]}}, mixing field paths of differing
// runtime kinds with valid/over-large/invalid constants. Outcome-agnostic: whatever results, both backends
// must agree (compareResults).
func genRangeMixedSpec(t *rapid.T) bson.D {
	args := bson.A{genRangeMixedArg(t), genRangeMixedArg(t)}
	if rapid.Bool().Draw(t, "rm3") {
		args = append(args, genRangeMixedArg(t))
	}
	return bD(bE("r", bD(bE("$range", args))))
}

// TestDiffRangeMixedAgreement is the $range family's agreement differential (regions ⊥ agreement,
// docs/design/domain-algebra.md §6): mixed multi-operand $range over an arbitrary-kind corpus, asserting both
// backends agree on the outcome byte-for-byte (success arrays) or on the rejection code (incl. the
// over-large-result ExceededMemoryLimit path). It restores the runtime-determined / over-large coverage the
// per-outcome region split narrowed away.
func TestDiffRangeMixedAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genRangeMixedDoc, genRangeMixedSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
