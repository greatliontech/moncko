//go:build conformance

package mongotest

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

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

// TestDiffComparisonRegions drives the comparison operators ($eq/$ne/$lt/$lte/$gt/$gte/$cmp) per region from
// the spine (docs/design/surface.md §11.5): the single byteExact "any type" region. A random comparison over
// a random cross-type (left,right) corpus must agree with the oracle byte-for-byte on the bool / -1,0,1 — the
// canonical BSON total order across every type pair (cross-type, NaN, MinKey/MaxKey, arrays/documents).
func TestDiffComparisonRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ComparisonBooleanPartitions()["$eq"], "any type")
	if !ok {
		t.Fatal("comparison region \"any type\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("any type", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 8).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = abDoc(i, genInsertableValue(t, 2), genInsertableValue(t, 2))
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genComparisonSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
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

// TestDiffBooleanRegions drives the boolean operators ($and/$or/$not) per region from the spine (§11.5): the
// same single byteExact "any type" region as comparison. A random boolean expression over a random
// truthiness corpus must agree with the oracle byte-for-byte on the bool — the truthiness coercion
// (false/null/missing/numeric-zero → false, else true) and short-circuit over every operand kind.
func TestDiffBooleanRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.ComparisonBooleanPartitions()["$and"], "any type")
	if !ok {
		t.Fatal("boolean region \"any type\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("any type", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 8).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = abDoc(i, genBoolFieldV(t), genBoolFieldV(t))
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genBooleanSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
