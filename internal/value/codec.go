package value

import (
	"bytes"
	"fmt"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// SameStored reports whether two values encode to byte-identical BSON (mongod's binaryEqual) — used to
// decide whether $set/replacement actually modified a field. NaN equals NaN here (same bits) and +0.0
// differs from -0.0 (different bits), matching binaryEqual.
func SameStored(a, b Value) bool {
	ab, e1 := appendValue(nil, "x", a)
	bb, e2 := appendValue(nil, "x", b)
	return e1 == nil && e2 == nil && bytes.Equal(ab, bb)
}

// Identical reports mongod's SafeNum::isIdentical for the numeric types $inc/$mul produce: same dynamic
// type AND IEEE value-equality — under which NaN is NOT identical to NaN and +0.0 IS identical to -0.0.
// This is the rule mongod's update arithmetic uses to decide whether $inc/$mul modified a document
// (so $inc-by-0 on a NaN field counts as a modification, while it leaves a +0.0/-0.0 result a no-op).
func Identical(a, b Value) bool {
	switch x := a.(type) {
	case Int32:
		y, ok := b.(Int32)
		return ok && x == y
	case Int64:
		y, ok := b.(Int64)
		return ok && x == y
	case Double:
		y, ok := b.(Double)
		return ok && float64(x) == float64(y) // Go ==: NaN != NaN, +0.0 == -0.0
	}
	return SameStored(a, b) // decimal/other are not produced by $inc/$mul; binary equality is a safe fallback
}

// FromRaw decodes a BSON document into a *Document (architecture §2.1: decode-on-demand at the engine
// boundary; stored documents otherwise stay raw bytes and round-trip byte-for-byte without re-encode).
func FromRaw(raw bson.Raw) (*Document, error) {
	elems, err := raw.Elements()
	if err != nil {
		return nil, err
	}
	d := &Document{fields: make([]field, 0, len(elems))}
	for _, e := range elems {
		v, err := Decode(e.Value())
		if err != nil {
			return nil, err
		}
		d.fields = append(d.fields, field{e.Key(), v})
	}
	return d, nil
}

// Decode converts one BSON value (the driver's RawValue) into the value model. Decimal128 is the
// loud opted-out error.
func Decode(rv bson.RawValue) (Value, error) {
	switch rv.Type {
	case bson.TypeDouble:
		f, _ := rv.DoubleOK()
		return Double(f), nil
	case bson.TypeString:
		s, _ := rv.StringValueOK()
		return Str(s), nil
	case bson.TypeEmbeddedDocument:
		raw, _ := rv.DocumentOK()
		return FromRaw(raw)
	case bson.TypeArray:
		arr, _ := rv.ArrayOK()
		return decodeArray(bson.Raw(arr))
	case bson.TypeBinary:
		st, data, _ := rv.BinaryOK()
		// TODO(binary-subtype2): for subtype 2 the driver strips the inner 4-byte length prefix, so
		// our Data is the payload only; mongo's compared length includes the prefix (+4). The value
		// differential will surface this; fix by reconstructing the prefix into Data on decode.
		return Binary{Subtype: st, Data: data}, nil
	case bson.TypeUndefined:
		return Undefined{}, nil
	case bson.TypeObjectID:
		oid, _ := rv.ObjectIDOK()
		return ObjectID(oid), nil
	case bson.TypeBoolean:
		b, _ := rv.BooleanOK()
		return Bool(b), nil
	case bson.TypeDateTime:
		ms, _ := rv.DateTimeOK()
		return Datetime(ms), nil
	case bson.TypeNull:
		return Null{}, nil
	case bson.TypeRegex:
		p, o, _ := rv.RegexOK()
		return Regex{Pattern: p, Options: o}, nil
	case bson.TypeDBPointer:
		ns, oid, _ := rv.DBPointerOK()
		return DBPointer{Namespace: ns, ID: ObjectID(oid)}, nil
	case bson.TypeJavaScript:
		c, _ := rv.JavaScriptOK()
		return JavaScript(c), nil
	case bson.TypeSymbol:
		s, _ := rv.SymbolOK()
		return Symbol(s), nil
	case bson.TypeCodeWithScope:
		c, scope, _ := rv.CodeWithScopeOK()
		sd, err := FromRaw(scope)
		if err != nil {
			return nil, err
		}
		return CodeWScope{Code: c, Scope: sd}, nil
	case bson.TypeInt32:
		i, _ := rv.Int32OK()
		return Int32(i), nil
	case bson.TypeTimestamp:
		t, i, _ := rv.TimestampOK()
		return Timestamp{T: t, I: i}, nil
	case bson.TypeInt64:
		i, _ := rv.Int64OK()
		return Int64(i), nil
	case bson.TypeDecimal128:
		d, _ := rv.Decimal128OK()
		h, l := d.GetBytes()
		return Decimal{H: h, L: l}, nil
	case bson.TypeMinKey:
		return MinKey{}, nil
	case bson.TypeMaxKey:
		return MaxKey{}, nil
	default:
		return nil, fmt.Errorf("value: cannot decode BSON type %v", rv.Type)
	}
}

func decodeArray(raw bson.Raw) (Array, error) {
	elems, err := raw.Elements()
	if err != nil {
		return nil, err
	}
	a := make(Array, 0, len(elems))
	for _, e := range elems {
		v, err := Decode(e.Value())
		if err != nil {
			return nil, err
		}
		a = append(a, v)
	}
	return a, nil
}

// ToRaw encodes the Document to BSON, DROPPING tombstones (Missing-valued fields).
func (d *Document) ToRaw() (bson.Raw, error) {
	idx, dst := bsoncore.AppendDocumentStart(nil)
	var err error
	for _, f := range d.fields {
		if IsMissing(f.val) {
			continue // tombstone: omitted from BSON output
		}
		if dst, err = appendValue(dst, f.key, f.val); err != nil {
			return nil, err
		}
	}
	dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
	return bson.Raw(dst), nil
}

// appendValue appends (key, v) as a BSON element to dst. A Missing element inside an Array renders
// as null (mongo — an array has no "missing" slot); a Missing document field is dropped by ToRaw
// before reaching here.
func appendValue(dst []byte, key string, v Value) ([]byte, error) {
	switch x := v.(type) {
	case Double:
		return bsoncore.AppendDoubleElement(dst, key, float64(x)), nil
	case Str:
		return bsoncore.AppendStringElement(dst, key, string(x)), nil
	case *Document:
		sub, err := x.ToRaw()
		if err != nil {
			return nil, err
		}
		return bsoncore.AppendDocumentElement(dst, key, sub), nil
	case Array:
		aidx, a := bsoncore.AppendArrayStart(nil)
		var err error
		for i, e := range x {
			if IsMissing(e) {
				e = Null{} // a missing array element is rendered null (mongo)
			}
			if a, err = appendValue(a, strconv.Itoa(i), e); err != nil {
				return nil, err
			}
		}
		a, _ = bsoncore.AppendArrayEnd(a, aidx)
		return bsoncore.AppendArrayElement(dst, key, a), nil
	case Binary:
		return bsoncore.AppendBinaryElement(dst, key, x.Subtype, x.Data), nil
	case Undefined:
		return bsoncore.AppendUndefinedElement(dst, key), nil
	case ObjectID:
		return bsoncore.AppendObjectIDElement(dst, key, bson.ObjectID(x)), nil
	case Bool:
		return bsoncore.AppendBooleanElement(dst, key, bool(x)), nil
	case Datetime:
		return bsoncore.AppendDateTimeElement(dst, key, int64(x)), nil
	case Null:
		return bsoncore.AppendNullElement(dst, key), nil
	case Regex:
		return bsoncore.AppendRegexElement(dst, key, x.Pattern, x.Options), nil
	case DBPointer:
		return bsoncore.AppendDBPointerElement(dst, key, x.Namespace, bson.ObjectID(x.ID)), nil
	case JavaScript:
		return bsoncore.AppendJavaScriptElement(dst, key, string(x)), nil
	case Symbol:
		return bsoncore.AppendSymbolElement(dst, key, string(x)), nil
	case CodeWScope:
		scope, err := x.Scope.ToRaw()
		if err != nil {
			return nil, err
		}
		return bsoncore.AppendCodeWithScopeElement(dst, key, x.Code, scope), nil
	case Int32:
		return bsoncore.AppendInt32Element(dst, key, int32(x)), nil
	case Timestamp:
		return bsoncore.AppendTimestampElement(dst, key, x.T, x.I), nil
	case Int64:
		return bsoncore.AppendInt64Element(dst, key, int64(x)), nil
	case Decimal:
		return bsoncore.AppendDecimal128Element(dst, key, x.H, x.L), nil
	case MinKey:
		return bsoncore.AppendMinKeyElement(dst, key), nil
	case MaxKey:
		return bsoncore.AppendMaxKeyElement(dst, key), nil
	default:
		return nil, fmt.Errorf("value: cannot encode kind %T", v)
	}
}
