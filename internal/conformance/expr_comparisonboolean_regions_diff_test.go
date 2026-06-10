//go:build conformance

package conformance

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The comparison + boolean corpus + spec generators that regionRunGens binds to the comparisonBoolean
// "comparison" / "boolean" runs of TestDiffRegions — the shared byteExact "any type" region. Both are total
// (never error on operand kind → a byteExact bool / -1,0,1), so the region is permanently single.

// genComparisonDoc builds {_id, a, b} with two cross-type operands (a value of any insertable BSON kind each),
// the corpus for the comparison run.
func genComparisonDoc(t *rapid.T, id int) bson.Raw {
	return abDoc(id, genInsertableValue(t, 2), genInsertableValue(t, 2))
}

// genCmpOperand draws a comparison operand: a corpus field path ($a/$b — a value of any BSON kind), a
// missing path ($nope — the "missing" operand), or an inline constant.
func genCmpOperand(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 4).Draw(t, "cmpop"+label) {
	case 0, 1:
		return rapid.SampledFrom([]any{"$a", "$b"}).Draw(t, "cf"+label)
	case 2:
		return "$nope" // missing field → the "missing" operand
	default:
		return genConst(t)
	}
}

// genComparisonSpec builds a $project spec applying one comparison operator to two operands. The result is a
// byteExact bool ($eq…$gte) or -1/0/1 ($cmp); comparison is total over MongoDB's canonical type-order, so
// every (left,right) cell succeeds (no operand-kind error — arity/shape errors are data-independent and
// covered by TestDiffExprErrorsRapid).
func genComparisonSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp"}).Draw(t, "cop")
	return bD(bE("r", bD(bE(op, bson.A{genCmpOperand(t, "l"), genCmpOperand(t, "r")}))))
}

// genBooleanDoc builds {_id, a, b} with two truthiness-edge operands, the corpus for the boolean run.
func genBooleanDoc(t *rapid.T, id int) bson.Raw {
	return abDoc(id, genBoolFieldV(t), genBoolFieldV(t))
}

// genBoolFieldV draws a truthiness-edge corpus value spanning every OperandKind: numeric zeros across int/
// long/double(±0)/decimal and false/null (the falsy cases), and non-zero numerics (incl. NaN/Inf), true,
// strings (incl. ""), and arrays (the truthy cases). The exact truthiness of each is verified against the
// oracle, not assumed.
func genBoolFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "bv") {
	case 0:
		return value.Bool(false)
	case 1:
		return value.Bool(true)
	case 2:
		return value.Int32(0)
	case 3:
		return value.Int32(int32(rapid.IntRange(1, 9).Draw(t, "bi")))
	case 4:
		return value.Int64(0)
	case 5:
		return value.Double(0)
	case 6:
		return value.Double(math.Copysign(0, -1)) // -0.0
	case 7:
		return value.Double(rapid.SampledFrom([]float64{1.5, -2.0, math.NaN(), math.Inf(1)}).Draw(t, "bd"))
	case 8:
		return value.Decimal{H: 0x3040000000000000, L: 0} // decimal 0
	case 9:
		return rapid.SampledFrom(decimalSamples).Draw(t, "bdec")
	case 10:
		return value.Null{}
	case 11:
		return value.Str(rapid.SampledFrom([]string{"", "x"}).Draw(t, "bs"))
	default:
		return value.Array(nil) // []
	}
}

// genBoolOperand draws a boolean operand: a corpus field path ($a/$b), a missing path ($nope → falsy), an
// inline constant, or a nested comparison (a computed bool sub-result).
func genBoolOperand(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 5).Draw(t, "bop"+label) {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b"}).Draw(t, "bf"+label)
	case 3:
		return "$nope"
	case 4:
		return genConst(t)
	default:
		return bD(bE(rapid.SampledFrom([]string{"$eq", "$lt", "$gt"}).Draw(t, "bnest"+label), bson.A{"$a", "$b"}))
	}
}

func genBoolOperandList(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 3).Draw(t, "nbool") // 0 exercises the identity edge: {$and:[]}→true, {$or:[]}→false
	a := make(bson.A, n)
	for i := range a {
		a[i] = genBoolOperand(t, "e")
	}
	return a
}

// genBooleanSpec builds a $project spec applying $and/$or (variadic, short-circuit) or $not (unary, array or
// bare form) to truthiness operands. The result is a byteExact bool; coercion is total (never errors).
func genBooleanSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "blop") {
	case 0:
		if rapid.Bool().Draw(t, "notarr") {
			return bD(bE("r", bD(bE("$not", bson.A{genBoolOperand(t, "n")}))))
		}
		return bD(bE("r", bD(bE("$not", genBoolOperand(t, "n")))))
	case 1:
		return bD(bE("r", bD(bE("$and", genBoolOperandList(t)))))
	default:
		return bD(bE("r", bD(bE("$or", genBoolOperandList(t)))))
	}
}
