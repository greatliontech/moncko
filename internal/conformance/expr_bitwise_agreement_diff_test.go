//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The bitwise MIXED multi-operand space — covered by an AGREEMENT differential, not a region
// (docs/design/domain-algebra.md §6: regions ⊥ agreement). The per-outcome region runs
// (expr_bitwise_regions_diff_test.go) drive CLEAN single/homogeneous operands so each region's §3.1 claim is
// honest; that narrowing drops the OLD lumped run's coverage of the order-dependent mixed space — a null
// operand short-circuiting before a later error, and ≥2 non-integer CONSTANTS merging to a PARSE error that
// overrides a runtime-nullish field (bitwise.go Optimize). This test restores that coverage by asserting both
// backends AGREE on the outcome (compareResults), without declaring what it is — the same factoring arith uses
// (TestDiffArithmeticRapid for its full mixed domain). Behaviour confirmed agreement across every hand-crafted
// order/precedence case before it was generalized here.

// genBitMixedField draws a bitwise corpus field value across ALL kinds: int/long (operable), a double and a
// string/bool (→ TypeMismatch / 28765), and null or missing (genBitwiseMixedDoc omits a missing draw, so the
// field path resolves to missing — also nullish → null). The mixed kinds + their evaluation order are the
// point — this is the space the homogeneous region runs deliberately avoid.
func genBitMixedField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "bmf") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2, 3:
		return value.Int32(rapid.Int32().Draw(t, "bmi"))
	case 4, 5:
		return value.Int64(rapid.Int64().Draw(t, "bml"))
	case 6:
		return value.Double(genFloat(t))
	case 7:
		return value.Str("x")
	default:
		return value.Bool(true)
	}
}

// genBitMixedOperand draws a bitwise operand: a corpus field path ($a/$b/$c — any kind, via genBitMixedField);
// an inline int/long constant; or a non-integer constant (double/string/bool). A non-integer constant is the
// order-dependent case — a single one is left as a runtime operand, but ≥2 merge at parse (the constant-merge
// precedence), so genBitwiseMixedSpec biases toward producing pairs.
func genBitMixedOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "bmo") {
	case 0, 1:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "bmfp")
	case 2:
		return rapid.SampledFrom([]any{int32(0), int32(-1), int32(12), int32(255)}).Draw(t, "bmci")
	case 3:
		return rapid.SampledFrom([]any{int64(0), int64(-1), int64(7), int64(4294967295)}).Draw(t, "bmcl")
	default:
		return rapid.SampledFrom([]any{1.5, 2.5, "y", true}).Draw(t, "bmcbad") // non-integer constant
	}
}

// genBitwiseMixedDoc seeds {_id, a, b, c} with arbitrary-kind fields (genBitMixedField) — the corpus the mixed
// agreement run projects over.
func genBitwiseMixedDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genBitMixedField(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genBitwiseMixedSpec applies a bitwise op to MIXED operands → {r: expr}: $bitNot is unary; the variadic ops
// take 0..3 operands drawn from genBitMixedOperand, so a run mixes fields of differing kinds with int and
// non-integer constants — exercising both the runtime short-circuit order and the ≥2-constant parse-merge
// precedence. Outcome-agnostic: whatever results, both backends must agree (compareResults).
func genBitwiseMixedSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(bitwiseExprOps).Draw(t, "bmop")
	if op == "$bitNot" {
		return bD(bE("r", bD(bE(op, genBitMixedOperand(t)))))
	}
	ops := rapid.SliceOfN(rapid.Custom(genBitMixedOperand), 0, 3).Draw(t, "bmn")
	return bD(bE("r", bD(bE(op, bson.A(ops)))))
}

// TestDiffBitwiseMixedAgreement is the bitwise family's agreement differential (regions ⊥ agreement,
// docs/design/domain-algebra.md §6): mixed multi-operand $bitAnd/$bitOr/$bitXor/$bitNot over an arbitrary-kind
// corpus, asserting both backends agree on the outcome byte-for-byte (success docs) or on the rejection code.
// It restores the order-dependent mixed coverage the per-outcome region split narrowed away.
func TestDiffBitwiseMixedAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genBitwiseMixedDoc, genBitwiseMixedSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
