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

// genArithPromoteNum draws a non-decimal numeric operand biased to the int32→int64→double promotion
// boundaries: small/extreme int32, int64 around the int32 edge / 2^53 / int64 extremes, and integral
// doubles. A NumberDecimal is deliberately excluded (its byte-fidelity is the decimal-agreement run's job).
func genArithPromoteNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "apn") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "ap32"))
	case 1:
		return value.Int32(int32(rapid.SampledFrom([]int{0, 1, -1, 2000000000, -2000000000, 2147483647, -2147483648}).Draw(t, "ap32e")))
	case 2:
		return value.Int64(rapid.Int64().Draw(t, "ap64"))
	case 3:
		return value.Int64(rapid.SampledFrom([]int64{0, 1, -1, 4000000000, 9007199254740992, 9007199254740993, 9223372036854775807, -9223372036854775808}).Draw(t, "ap64e"))
	default:
		return value.Double(float64(rapid.SampledFrom([]int64{0, 1, -1, 4000000000, 9007199254740992}).Draw(t, "apd")))
	}
}

func genArithPromoteDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", genArithPromoteNum(t))
	d.Set("b", genArithPromoteNum(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genArithPromoteSpec projects {r: {op: [$a, $b]}} for a type-promoting op so the byteExact compare pins the
// RESULT TYPE (int32 vs int64 vs double) MongoDB 8.0 produces — int32⊕int32 overflowing to int64, and
// int64⊕int64 overflowing to double. The single-operand region runs apply an int identity (so $a's type is
// preserved and no promotion is reached); this two-non-identity-operand run is what proves the promotion.
func genArithPromoteSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$add", "$subtract", "$multiply"}).Draw(t, "apop")
	return bD(bE("r", bD(bE(op, bson.A{"$a", "$b"}))))
}

// TestDiffArithPromotionAgreement is the non-decimal counterpart to TestDiffArithDecimalAgreement: a
// byteExact $project of $add/$subtract/$multiply over two numeric operands straddling the int32/int64 and
// 2^53/int64 overflow boundaries, pinning the result-type promotion against the oracle (the agreement runs
// that vary both operands otherwise do so only through $expr comparison, which collapses numeric types).
func TestDiffArithPromotionAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genArithPromoteDoc, genArithPromoteSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
