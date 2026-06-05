package mongotest

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genValue generates an arbitrary storable value.Value spanning the BSON kinds. It does NOT produce
// Missing (a tombstone, not a standalone value) — total-order tests add Missing explicitly.
// maxDepth bounds nested arrays/documents. NUL-free ASCII strings and a curated decimal set keep the
// generator on the codec's faithful image; richer string content (UTF-8/NUL) and binary subtype 2
// (the open codec TODO) are deliberately excluded for now.
func genValue(maxDepth int) *rapid.Generator[value.Value] {
	return rapid.Custom(func(t *rapid.T) value.Value {
		hi := 17 // scalar kinds: indices 0..17
		if maxDepth > 0 {
			hi = 20 // + array, document, codeWScope
		}
		switch rapid.IntRange(0, hi).Draw(t, "kind") {
		case 0:
			return value.Null{}
		case 1:
			return value.Undefined{}
		case 2:
			return value.MinKey{}
		case 3:
			return value.MaxKey{}
		case 4:
			return value.Bool(rapid.Bool().Draw(t, "bool"))
		case 5:
			return value.Int32(rapid.Int32().Draw(t, "int32"))
		case 6:
			return value.Int64(rapid.Int64().Draw(t, "int64"))
		case 7:
			return value.Double(genFloat(t))
		case 8:
			return rapid.SampledFrom(decimalSamples).Draw(t, "decimal")
		case 9:
			return value.Str(genStr(t, "str"))
		case 10:
			return value.Symbol(genStr(t, "symbol"))
		case 11:
			return value.JavaScript(genStr(t, "js"))
		case 12:
			return genOID(t)
		case 13:
			return value.Datetime(rapid.Int64().Draw(t, "datetime"))
		case 14:
			return value.Timestamp{T: rapid.Uint32().Draw(t, "ts.t"), I: rapid.Uint32().Draw(t, "ts.i")}
		case 15:
			return value.Binary{
				Subtype: rapid.SampledFrom([]byte{0, 1, 3, 4, 5}).Draw(t, "subtype"), // subtype 2 = open codec TODO
				Data:    rapid.SliceOfN(rapid.Byte(), 0, 16).Draw(t, "bindata"),
			}
		case 16:
			return value.Regex{Pattern: genStr(t, "re.pattern"), Options: rapid.StringMatching(`[imsxlu]{0,4}`).Draw(t, "re.opts")}
		case 17:
			return value.DBPointer{Namespace: genStr(t, "dbptr.ns"), ID: genOID(t)}
		case 18:
			return genArray(maxDepth, t)
		case 19:
			return genDoc(maxDepth, t)
		default:
			return value.CodeWScope{Code: genStr(t, "cws.code"), Scope: genDoc(maxDepth, t)}
		}
	})
}

// genDocument generates a *value.Document of storable (non-Missing) fields — the round-trip subject.
func genDocument(maxDepth int) *rapid.Generator[*value.Document] {
	return rapid.Custom(func(t *rapid.T) *value.Document {
		return genDoc(maxDepth, t)
	})
}

func mustRawDoc(d *value.Document) bson.Raw {
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func rawDoc(d bson.D) bson.Raw {
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return raw
}

func docWithID(id int, fields ...bson.E) bson.Raw {
	d := bson.D{bE("_id", int32(id))}
	d = append(d, fields...)
	return rawDoc(d)
}

// bE / bD build a keyed BSON element / document, so deeply-nested test documents stay readable and
// vet-clean (no unkeyed composite literals).
func bE(k string, v any) bson.E { return bson.E{Key: k, Value: v} }
func bD(es ...bson.E) bson.D {
	if len(es) == 0 {
		return bson.D{} // a non-nil empty document {}, not a nil bson.D (which marshals to null)
	}
	return es
}

func genDoc(maxDepth int, t *rapid.T) *value.Document {
	d := value.NewDocument()
	n := rapid.IntRange(0, 6).Draw(t, "nfields")
	for range n {
		d.Append(genKey(t), genValue(maxDepth-1).Draw(t, "field"))
	}
	return d
}

func genArray(maxDepth int, t *rapid.T) value.Array {
	n := rapid.IntRange(0, 5).Draw(t, "nelems")
	a := make(value.Array, n)
	for i := range a {
		a[i] = genValue(maxDepth-1).Draw(t, "elem")
	}
	return a
}

func genFloat(t *rapid.T) float64 {
	return rapid.OneOf(
		rapid.Float64(),
		rapid.Just(math.NaN()),
		rapid.Just(math.Inf(1)),
		rapid.Just(math.Inf(-1)),
		rapid.Just(math.Copysign(0, -1)), // -0.0
		rapid.Just(0.0),
	).Draw(t, "float")
}

func genOID(t *rapid.T) value.ObjectID {
	b := rapid.SliceOfN(rapid.Byte(), 12, 12).Draw(t, "oid")
	var o value.ObjectID
	copy(o[:], b)
	return o
}

func genStr(t *rapid.T, label string) string {
	return rapid.StringMatching(`[a-zA-Z0-9 ]{0,12}`).Draw(t, label)
}

func genKey(t *rapid.T) string {
	return rapid.StringMatching(`[a-zA-Z][a-zA-Z0-9]{0,7}`).Draw(t, "key")
}

// decimalSamples is a curated set of valid Decimal128 values (incl. NaN/±Inf/-0 and the
// trailing-zero and big-integer corners), parsed once.
var decimalSamples = func() []value.Value {
	strs := []string{
		"0", "1", "-1", "1.5", "1.50", "0.1", "NaN", "Infinity", "-Infinity", "-0",
		"3.14159", "9223372036854775808", "1.0000000000000000000000000000001",
	}
	out := make([]value.Value, 0, len(strs))
	for _, s := range strs {
		d, err := bson.ParseDecimal128(s)
		if err != nil {
			panic("mongotest: bad decimal sample " + s + ": " + err.Error())
		}
		h, l := d.GetBytes()
		out = append(out, value.Decimal{H: h, L: l})
	}
	return out
}()
