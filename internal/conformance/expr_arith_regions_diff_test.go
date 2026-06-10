//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- arith: honest per-outcome region runs (single-operand-with-identity: $a op K) ---

// The region corpora DERIVE the input field "a" from the per-region operand SOURCE (genArithNumericV /
// genStrNullishV / genArithStrictErrorV for arithStrict; genArithNumOrDateV / genStrNullishV /
// genArithNonNumNonDateV for arithDate), so the corpus cannot drift from the region's Domain claim
// (domain-algebra.md §5). The OTHER operand is a fixed op-appropriate IDENTITY (genArith*Spec) so $a alone
// drives the outcome.
func genArithStrictNumDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArithNumericV, "a")
}
func genArithStrictNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genArithStrictErrDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArithStrictErrorV, "a")
}
func genArithDateSuccDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArithNumOrDateV, "a")
}
func genArithDateNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genArithDateErrDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArithNonNumNonDateV, "a")
}

// genArithStrictSpec applies $multiply/$divide/$mod to $a with a fixed IDENTITY (1 for $multiply/$divide, a
// non-zero constant for $mod) so $a alone drives the outcome: numeric → byteExact, nullish → null, other → error.
func genArithStrictSpec(t *rapid.T) bson.D {
	switch rapid.SampledFrom(arithStrictExprOps).Draw(t, "aso") {
	case "$multiply":
		return bD(bE("r", bD(bE("$multiply", bson.A{"$a", int32(1)}))))
	case "$divide":
		return bD(bE("r", bD(bE("$divide", bson.A{"$a", int32(1)}))))
	default: // $mod with a non-zero divisor
		return bD(bE("r", bD(bE("$mod", bson.A{"$a", int32(7)}))))
	}
}

// genArithDateSpec applies $add/$subtract to $a with the ZERO identity so $a alone drives the outcome: numeric
// or Date → byteExact ($a±0 = $a / date±0 = date), nullish → null, other-non-date → error.
func genArithDateSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(arithDateExprOps).Draw(t, "ado")
	return bD(bE("r", bD(bE(op, bson.A{"$a", int32(0)}))))
}

// --- arith: the decimal byte-fidelity agreement run (regions ⊥ agreement, domain-algebra.md §6) ---

// genDecArithDoc builds {_id, a, b} where a roams decimal/int/long (genDecArithNum) and b is always a
// decimal, so every op promotes to a byte-comparable decimal result — the multi-operand decimal byte-fidelity
// (the IEEE cohort: coefficient AND exponent) the single-operand region runs cannot reach. It feeds
// TestDiffArithDecimalAgreement.
func genDecArithDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", genDecArithNum(t))
	d.Set("b", rapid.SampledFrom(decimalSamples).Draw(t, "bdec"))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genDecArithSpec applies a decimal arithmetic op (byte-exact set) to [$a, $b] → {r: {op: [$a,$b]}}.
func genDecArithSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(exprDecimalArithByteExactOps).Draw(t, "dop")
	return bD(bE("r", bD(bE(op, bson.A{"$a", "$b"}))))
}

// TestDiffArithDecimalAgreement is the multi-operand decimal byte-fidelity differential (regions ⊥ agreement,
// domain-algebra.md §6): every arith op over a decimal-promoting [$a, $b] tuple (a ∈ decimal/int/long, b a
// decimal), asserting both backends produce the byte-identical Decimal128 cohort — the strong byteExact claim
// the single-operand region runs (which apply an int identity, so never form a decimal⊕decimal tuple) cannot
// make. The broader value/error parity over the full numeric/date/double⊕decimal/zero-divisor domain is owned by
// TestDiffArithmeticRapid.
func TestDiffArithDecimalAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genDecArithDoc, genDecArithSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
