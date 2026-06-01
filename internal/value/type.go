// Package value is moncko's value model: a Go-native representation of BSON values (an interface
// hierarchy, one concrete type per kind), the canonical comparison/ordering, an ordered Document
// with tombstones, and the on-demand BSON codec. Everything in the engine sits on this package.
//
// Behaviour is mongo's (target v8.0), verified by the differential — never re-derived from prose.
package value

// Type is a BSON type tag. Its integer values are MongoDB's BSON type bytes (v8.0
// src/mongo/bson/bsontypes.h) so they match the wire/codec encoding and the $type numeric code.
// Cross-type ordering does NOT use these bytes — it uses the canonical sort rank (CanonicalRank),
// which groups the numeric types and String/Symbol and pins MinKey/MaxKey at the extremes.
type Type int8

const (
	TypeMinKey     Type = -1
	TypeDouble     Type = 1
	TypeString     Type = 2
	TypeObject     Type = 3
	TypeArray      Type = 4
	TypeBinData    Type = 5
	TypeUndefined  Type = 6
	TypeObjectID   Type = 7
	TypeBool       Type = 8
	TypeDate       Type = 9
	TypeNull       Type = 10
	TypeRegex      Type = 11
	TypeDBPointer  Type = 12
	TypeJavaScript Type = 13
	TypeSymbol     Type = 14
	TypeCodeWScope Type = 15
	TypeInt32      Type = 16
	TypeTimestamp  Type = 17
	TypeInt64      Type = 18
	TypeDecimal128 Type = 19 // opted-out (loud-fail at the codec); the tag exists to recognize it
	TypeMaxKey     Type = 127

	// typeMissing is an internal sentinel for the Missing kind — NOT a BSON type, never serialized,
	// never canonical-ranked. Callers handle Missing explicitly (Value.IsMissing-style type switch).
	typeMissing Type = -128
)

// CanonicalRank returns where t falls in MongoDB's canonical sort order (a faithful port of
// canonicalizeBSONType, bsontypes.h v8.0): types with the SAME rank compare by value — the four
// numeric types share rank 10, String and Symbol share rank 15. MinKey/MaxKey keep their type byte
// as the rank, so they bound the order. It panics on an invalid type (mongo msgasserts
// InvalidBSONType); the engine never holds a Value of an invalid type.
func (t Type) CanonicalRank() int {
	switch t {
	case TypeMinKey:
		return int(TypeMinKey) // -1, the floor
	case TypeMaxKey:
		return int(TypeMaxKey) // 127, the ceiling
	case typeMissing, TypeUndefined:
		return 0 // Missing is mongo's eoo, sharing undefined's rank (and comparing equal to it)
	case TypeNull:
		return 5
	case TypeDouble, TypeInt32, TypeInt64, TypeDecimal128:
		return 10
	case TypeString, TypeSymbol:
		return 15
	case TypeObject:
		return 20
	case TypeArray:
		return 25
	case TypeBinData:
		return 30
	case TypeObjectID:
		return 35
	case TypeBool:
		return 40
	case TypeDate:
		return 45
	case TypeTimestamp:
		return 47
	case TypeRegex:
		return 50
	case TypeDBPointer:
		return 55
	case TypeJavaScript:
		return 60
	case TypeCodeWScope:
		return 65
	default:
		panic("value: CanonicalRank on invalid BSON type")
	}
}

// Name is the BSON type alias $type reports (mongo's typeName), e.g. "double", "objectId", "object".
// The Missing kind reports "missing" (handled at the Value level, not here).
func (t Type) Name() string {
	switch t {
	case TypeMinKey:
		return "minKey"
	case TypeDouble:
		return "double"
	case TypeString:
		return "string"
	case TypeObject:
		return "object"
	case TypeArray:
		return "array"
	case TypeBinData:
		return "binData"
	case TypeUndefined:
		return "undefined"
	case TypeObjectID:
		return "objectId"
	case TypeBool:
		return "bool"
	case TypeDate:
		return "date"
	case TypeNull:
		return "null"
	case TypeRegex:
		return "regex"
	case TypeDBPointer:
		return "dbPointer"
	case TypeJavaScript:
		return "javascript"
	case TypeSymbol:
		return "symbol"
	case TypeCodeWScope:
		return "javascriptWithScope"
	case TypeInt32:
		return "int"
	case TypeTimestamp:
		return "timestamp"
	case TypeInt64:
		return "long"
	case TypeDecimal128:
		return "decimal"
	case TypeMaxKey:
		return "maxKey"
	default:
		return "invalid"
	}
}

// TypeFromAlias returns the Type for a $type string alias (the inverse of Name), and whether it is a
// known alias. The "number" meta-alias (all numeric types) is not handled here — callers expand it.
func TypeFromAlias(alias string) (Type, bool) {
	switch alias {
	case "minKey":
		return TypeMinKey, true
	case "double":
		return TypeDouble, true
	case "string":
		return TypeString, true
	case "object":
		return TypeObject, true
	case "array":
		return TypeArray, true
	case "binData":
		return TypeBinData, true
	case "undefined":
		return TypeUndefined, true
	case "objectId":
		return TypeObjectID, true
	case "bool":
		return TypeBool, true
	case "date":
		return TypeDate, true
	case "null":
		return TypeNull, true
	case "regex":
		return TypeRegex, true
	case "dbPointer":
		return TypeDBPointer, true
	case "javascript":
		return TypeJavaScript, true
	case "symbol":
		return TypeSymbol, true
	case "javascriptWithScope":
		return TypeCodeWScope, true
	case "int":
		return TypeInt32, true
	case "timestamp":
		return TypeTimestamp, true
	case "long":
		return TypeInt64, true
	case "decimal":
		return TypeDecimal128, true
	case "maxKey":
		return TypeMaxKey, true
	default:
		return 0, false
	}
}

// TypeFromNumber returns the Type for a $type numeric alias (a BSON type byte), and whether n is a
// real BSON type.
func TypeFromNumber(n int64) (Type, bool) {
	if n < -128 || n > 127 {
		return 0, false
	}
	t := Type(n)
	if t.Name() == "invalid" {
		return 0, false
	}
	return t, true
}

// IsNumeric reports whether t is one of the four numeric BSON types (they share canonical rank 10 and
// are the "number" $type meta-alias).
func (t Type) IsNumeric() bool {
	switch t {
	case TypeDouble, TypeInt32, TypeInt64, TypeDecimal128:
		return true
	default:
		return false
	}
}
