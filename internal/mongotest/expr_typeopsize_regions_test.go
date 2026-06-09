package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// The size-inspection operators ($binarySize/$bsonSize) — split out of the vacuous "any type" typeOp region
// into honest per-outcome covers (region-outcome-split; docs/design/surface.md §3.1). Unlike $type/$isArray/
// $isNumber (total over every kind), these REJECT the kinds they cannot size, so each carries success / null /
// error regions. The spine owns the regions (catalogue.BinarySizePartitions / BsonSizePartitions); mongotest
// owns the generators.
var (
	binarySizeExprOps = []string{"$binarySize"}
	bsonSizeExprOps   = []string{"$bsonSize"}
)

// isBinarySizeableVal reports whether $binarySize SUCCEEDS on a value — a string (its byte length) OR a BinData
// (its data length). A FAITHFUL mirror of internal/expr/typeops.go binarySizeOf's non-error cases (mongod
// ExpressionBinarySize::evaluate accepts BSONType::String || BSONType::BinData). NOT a Symbol/Code (those are
// distinct BSON types → 51276), so isStringVal (value.Str only), not a broader string-coercion test. The
// value-level classifier the "binary-sizeable" success region's Domain (ClassifierToken "binarySizeable") is
// built on — a BinData is OperandOther, which operandKind cannot single out (domain-algebra.md §0).
func isBinarySizeableVal(v value.Value) bool {
	if isStringVal(v) {
		return true
	}
	_, ok := v.(value.Binary)
	return ok
}

// isBsonSizeableVal reports whether $bsonSize SUCCEEDS on a value — iff it is a document. A FAITHFUL mirror of
// internal/expr/typeops.go bsonSizeOf's non-error case (mongod ExpressionBsonSize::evaluate requires
// BSONType::Object). An array is NOT a document (BSONType::Array → 31393), so a *value.Document check, not a
// broader "is a composite" test. The value-level classifier the "bson-sizeable" success region's Domain
// (ClassifierToken "bsonSizeable") is built on.
func isBsonSizeableVal(v value.Value) bool {
	_, ok := v.(*value.Document)
	return ok
}

// genBinarySizeOperand roams $binarySize's whole operand domain for the §8 coverage proof — a string/BinData
// (the success region), null (the null region), and a non-sizeable non-nullish value (the error region) — so
// every sampled operand is claimed by exactly one region.
func genBinarySizeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "bso") {
	case 0:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abcdef", "héllo", "日本語AB"}).Draw(t, "bsos"))
	case 1:
		return value.Binary{Subtype: 0, Data: rapid.SliceOfN(rapid.Byte(), 0, 8).Draw(t, "bsob")}
	case 2:
		return value.Null{}
	default:
		return value.Int32(rapid.Int32().Draw(t, "bsoi")) // a non-sizeable (numeric) kind → 51276
	}
}

// genBsonSizeOperand roams $bsonSize's whole operand domain for the §8 coverage proof — a document (the success
// region), null (the null region), and a non-document non-nullish value (the error region).
func genBsonSizeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "bzo") {
	case 0:
		return genBsonDocV(t)
	case 1:
		return value.Null{}
	case 2:
		return value.Array{value.Int32(1)} // an array is NOT a document → 31393
	default:
		return value.Str("x") // a string is not a document → 31393
	}
}

// The size-op per-region operand SOURCES — hermetic, derived into the differential corpus by regionFieldDoc and
// asserted in-Domain by the generator⊆Domain honesty meta-test (docs/design/domain-algebra.md §5).

// genBinarySizeableV draws the "binary-sizeable" success region's operand — a string (byte length) or a BinData
// (data length). BinData subtypes are the round-trip-safe set genValue uses ({0,1,3,4,5}; subtype 2 is an open
// codec TODO); the result is an Int32 length, byteExact on both backends.
func genBinarySizeableV(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "bszKind") {
		return value.Str(rapid.SampledFrom([]string{"", "a", "abcdef", "héllo", "日本語AB"}).Draw(t, "bsvs"))
	}
	return value.Binary{
		Subtype: rapid.SampledFrom([]byte{0, 1, 3, 4, 5}).Draw(t, "bsvsub"),
		Data:    rapid.SliceOfN(rapid.Byte(), 0, 16).Draw(t, "bsvb"),
	}
}

// genNonBinarySizeableV draws the "non-sizeable error" region's operand — a non-string non-BinData, non-nullish
// value (an int/long/double/decimal, a bool, an array, a document, a Datetime, an ObjectID, or a Symbol) → 51276.
// value.Undefined is deliberately NOT drawn (test-side operandKind maps it to OperandOther, but prod treats it as
// nullish → null, not an error; docs/issues/operandkind-undefined-nullish.md).
func genNonBinarySizeableV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "nbsz") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "nbszi"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "nbszl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "nbszb"))
	case 4:
		return value.Array{value.Int32(1)}
	case 5:
		return genBsonDocV(t)
	case 6:
		return value.Datetime(rapid.Int64().Draw(t, "nbszd"))
	default:
		return value.Symbol("sym") // a Symbol is BSONType::Symbol, not String → 51276
	}
}

// genBsonDocV draws the "bson-sizeable" success region's operand — a document (genDoc at depth 2, the same
// distribution the prior lumped typeOp corpus fed $bsonSize via $$ROOT / field paths). The result is an Int32
// serialized size; byteExact is sound because mongod's $bsonSize re-appends each field's ORIGINAL element bytes
// verbatim (Document::toBson().objsize()), so the size equals the bytes moncko inserted. genDoc's field names are
// plain ([a-zA-Z][a-zA-Z0-9]{0,7}), so mongod never rejects/normalizes the stored document on read-back.
func genBsonDocV(t *rapid.T) value.Value {
	return genDoc(2, t)
}

// genNonBsonDocV draws the "non-document error" region's operand — a non-document, non-nullish value (an int/
// long/double/decimal, a string, a bool, an array, a BinData, a Datetime, or an ObjectID) → 31393. An array is
// NOT a document, so it belongs here. value.Undefined is deliberately NOT drawn (see genNonBinarySizeableV).
func genNonBsonDocV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "nbz") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "nbzi"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "nbzl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Str(rapid.SampledFrom([]string{"", "x", "abc"}).Draw(t, "nbzs"))
	case 4:
		return value.Bool(rapid.Bool().Draw(t, "nbzb"))
	case 5:
		return value.Array{value.Int32(1), value.Str("y")}
	case 6:
		return value.Binary{Subtype: 0, Data: rapid.SliceOfN(rapid.Byte(), 0, 8).Draw(t, "nbzbin")}
	default:
		return value.Datetime(rapid.Int64().Draw(t, "nbzd"))
	}
}
