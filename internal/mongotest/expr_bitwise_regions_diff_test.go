//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The bitwise family ($bitAnd/$bitOr/$bitXor/$bitNot) is driven per region from the spine by TestDiffRegions
// as a §3.1-honest per-outcome cover (region-outcome-split): the "int/long" success region, the "null" region,
// and the "non-integer error" region. Each run's generators emit ONLY that region's kinds, so the region's
// declared strength is exactly what is proven (mirroring the math family's success/null/error split).

// genBitIntLong draws an int/long bitwise operand value — the operable kinds, full-range to exercise the
// int∘int→int vs any-long→long result-type rule and sign-extension into the int64 fold.
func genBitIntLong(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "bil") {
		return value.Int32(rapid.Int32().Draw(t, "bi"))
	}
	return value.Int64(rapid.Int64().Draw(t, "bl"))
}

// genBitNonInteger draws a non-int/long operand a bitwise op rejects — a double (TypeMismatch 14) or a
// non-numeric string/bool (TypeMismatch 14 for the variadic ops, 28765 for $bitNot's numeric() check) — the
// {double, other} error-region kinds.
func genBitNonInteger(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "bni") {
	case 0:
		return value.Double(genFloat(t))
	case 1:
		return value.Str("x")
	default:
		return value.Bool(rapid.Bool().Draw(t, "bnb"))
	}
}

// genBitwiseSuccessDoc seeds {_id, a, b, c} all int/long — the "int/long" success region (every bitwise op
// produces a byte-exact int/long result). The success run carries the multi-operand richness; the null/error
// runs drive a single operand (their guarantee holds per-operand).
func genBitwiseSuccessDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		d.Set(f, genBitIntLong(t))
	}
	return mustRawDoc(d)
}

// genBitwiseNullDoc seeds {_id, a} nullish (null or missing) — the "null" region: a nullish operand makes any
// bitwise op return null (byte-exact on both backends). Only $a is referenced by genBitwiseNullSpec.
func genBitwiseNullDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.Bool().Draw(t, "bnull") {
		d.Set("a", value.Null{})
	} // else $a is missing (also nullish)
	return mustRawDoc(d)
}

// genBitwiseErrorDoc seeds {_id, a} non-int/long (double or non-numeric) — the "non-integer error" region: a
// field operand makes the op raise an eval-time error and both backends reject with the same code.
func genBitwiseErrorDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", genBitNonInteger(t))
	return mustRawDoc(d)
}

// genBitSuccessOperand draws an int/long success operand: a corpus field path ($a/$b/$c, all int/long in the
// success doc) or an inline int/long constant (int32 → NumberInt, int64 → NumberLong — pinning the result-type
// rule and exercising constant folding).
func genBitSuccessOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "bso") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "bsf")
	case 3:
		return rapid.SampledFrom([]any{int32(0), int32(-1), int32(12), int32(255)}).Draw(t, "bsi")
	default:
		return rapid.SampledFrom([]any{int64(0), int64(-1), int64(7), int64(4294967295)}).Draw(t, "bsl")
	}
}

// genBitwiseSuccessSpec applies a bitwise op to int/long operands → {r: expr}: $bitNot is unary; the variadic
// $bitAnd/$bitOr/$bitXor take 0..3 (0 → the identity result -1/0/0, also a success).
func genBitwiseSuccessSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(bitwiseExprOps).Draw(t, "bitop")
	if op == "$bitNot" {
		return bD(bE("r", bD(bE(op, genBitSuccessOperand(t)))))
	}
	ops := rapid.SliceOfN(rapid.Custom(genBitSuccessOperand), 0, 3).Draw(t, "nops")
	return bD(bE("r", bD(bE(op, bson.A(ops)))))
}

// genBitwiseUnarySpec applies a bitwise op to a SINGLE outcome-driving operand → {r: expr}: $bitNot:operand or
// {$bitAnd/$bitOr/$bitXor: [operand]} (a 1-operand variadic). The null and error runs use it because their
// guarantee (null result / eval error) holds for any single operand of the region's kind, identically across
// every bitwise atom — mirroring the math null/error runs over a single $n.
func genBitwiseUnarySpec(t *rapid.T, operand any) bson.D {
	op := rapid.SampledFrom(bitwiseExprOps).Draw(t, "bitop")
	if op == "$bitNot" {
		return bD(bE("r", bD(bE(op, operand))))
	}
	return bD(bE("r", bD(bE(op, bson.A{operand}))))
}

// genBitwiseNullSpec drives the op from the single nullish field $a → null.
func genBitwiseNullSpec(t *rapid.T) bson.D { return genBitwiseUnarySpec(t, "$a") }

// genBitwiseErrorSpec drives the op from a non-int/long operand: the field $a (doc-seeded error kind → an
// eval-time error) or an inline non-integer constant (1.5/"x"/true → an optimize-time constant-merge error).
// Both reject; both backends agree on the code (bothFail), so the two surfacing paths share the error region.
func genBitwiseErrorSpec(t *rapid.T) bson.D {
	operand := any("$a")
	if rapid.IntRange(0, 3).Draw(t, "bec") == 0 {
		operand = rapid.SampledFrom([]any{1.5, "x", true}).Draw(t, "becv")
	}
	return genBitwiseUnarySpec(t, operand)
}
