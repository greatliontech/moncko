//go:build conformance

package mongotest

import (
	"bytes"
	"context"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// failer is the subset of *testing.T / *rapid.T that the differential primitive needs, so the same
// primitive serves both ordinary and rapid (property-based) tests.
type failer interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

var collSeq atomic.Int64

func freshColl() string { return "diff_" + strconv.FormatInt(collSeq.Add(1), 10) }

// seedAndCompare is the differential primitive: insert docs into a fresh collection on BOTH backends,
// run find (with opts) on each, and assert the result document sequences are byte-identical. For
// client-sent documents that is the contract-relevant projection — byte-exact (the cursor envelope is
// excluded; only the documents are compared). A divergence here is a real moncko↔mongo difference.
func seedAndCompare(t failer, b *backends, docs []bson.Raw, filter bson.D, opts ...options.Lister[options.FindOptions]) {
	t.Helper()
	ctx := context.Background()
	coll := freshColl()
	payload := make([]any, len(docs))
	for i, d := range docs {
		payload[i] = d
	}
	if _, err := b.oracle.Database("d").Collection(coll).InsertMany(ctx, payload); err != nil {
		t.Fatalf("oracle insert: %v", err)
	}
	if _, err := b.moncko.Database("d").Collection(coll).InsertMany(ctx, payload); err != nil {
		t.Fatalf("moncko insert: %v", err)
	}
	read := func(name string, c *mongo.Client) []bson.Raw {
		cur, err := c.Database("d").Collection(coll).Find(ctx, filter, opts...)
		if err != nil {
			t.Fatalf("%s find: %v", name, err)
		}
		var out []bson.Raw
		if err := cur.All(ctx, &out); err != nil {
			t.Fatalf("%s cursor: %v", name, err)
		}
		return out
	}
	o, m := read("oracle", b.oracle), read("moncko", b.moncko)
	if len(o) != len(m) {
		t.Fatalf("result length differs: oracle=%d moncko=%d", len(o), len(m))
	}
	for i := range o {
		if !bytes.Equal(o[i], m[i]) {
			t.Errorf("doc %d differs:\n oracle: %s\n moncko: %s", i, o[i].String(), m[i].String())
		}
	}
}

// vdoc builds {_id: i, v: val} as raw BSON via the value codec — the corpus element for ordering
// differentials. _id is distinct per element, so it is a deterministic secondary sort key.
func vdoc(i int, val value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(i)))
	d.Set("v", val)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// sortByV sorts by v then _id: the _id tiebreaker makes equal-v documents come back in the same
// order on both backends (sort tie-break is otherwise a lib choice), so a byte-exact sequence
// comparison is valid even across value ties.
var sortByV = options.Find().SetSort(bson.D{{Key: "v", Value: 1}, {Key: "_id", Value: 1}})

func decimalOf(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic(err)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}

// TestDiffOrdering: a curated cross-rank corpus sorted server-side must come back in identical order
// and byte-identical from moncko and the oracle — i.e. value.Compare agrees with mongo's sort across
// canonical ranks, and stored bytes round-trip identically. Subsumes the old numeric_diff_test.
func TestDiffOrdering(t *testing.T) {
	b := dialBackends(t)
	vals := []value.Value{
		value.MinKey{},
		value.Null{},
		value.Int32(-5), value.Double(-1.5), value.Int64(0), value.Int32(3), value.Double(3.0),
		decimalOf("3.5"), value.Int64(9000000000), value.Double(0.1), decimalOf("0.1"),
		value.Str(""), value.Str("a"), value.Str("b"),
		value.Bool(false), value.Bool(true),
		value.Datetime(0), value.Datetime(1700000000000),
		value.Timestamp{T: 1, I: 5}, value.Timestamp{T: 2, I: 0},
		value.MaxKey{},
	}
	docs := make([]bson.Raw, len(vals))
	for i, v := range vals {
		docs[i] = vdoc(i, v)
	}
	seedAndCompare(t, b, docs, bson.D{}, sortByV)
}

// genInsertableScalar generates scalar values that mongo definitely accepts on insert, spanning
// several canonical ranks (NaN/±Inf/-0 and the decimal corners included). Deprecated types
// (Undefined/Symbol/DBPointer) and binary subtype 2 are excluded pending verification of mongo's
// insert acceptance / the codec TODO.
func genInsertableScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 10).Draw(t, "kind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "bool"))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "int32"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "int64"))
	case 4:
		return value.Double(genFloat(t))
	case 5:
		return rapid.SampledFrom(decimalSamples).Draw(t, "decimal")
	case 6:
		return value.Str(genStr(t, "str"))
	case 7:
		return genOID(t)
	case 8:
		return value.Datetime(rapid.Int64().Draw(t, "datetime"))
	case 9:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "ts.t"), I: rapid.Uint32().Draw(t, "ts.i")}
	default:
		return value.Binary{
			Subtype: rapid.SampledFrom([]byte{0, 1, 3, 4, 5}).Draw(t, "subtype"),
			Data:    rapid.SliceOfN(rapid.Byte(), 0, 8).Draw(t, "bindata"),
		}
	}
}

// TestDiffOrderingRapid: the property-based ordering differential — random cross-rank corpora must
// sort identically on both backends. rapid shrinks any divergence to a minimal corpus.
func TestDiffOrderingRapid(t *testing.T) {
	b := dialBackends(t)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 12).Draw(t, "n")
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			docs[i] = vdoc(i, genInsertableScalar(t))
		}
		seedAndCompare(t, b, docs, bson.D{}, sortByV)
	})
}

// idDoc builds {_id: i} (no v) — the missing-field corpus element.
func idDoc(i int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(i)))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffFind: find with a filter must return identical documents (same set, same _id order,
// byte-identical) from moncko and the oracle — across comparison, the type-bracket corner, array
// traversal, $in, negation+missing ($ne), $exists, $eq-null-matches-missing, and $or.
func TestDiffFind(t *testing.T) {
	b := dialBackends(t)
	docs := []bson.Raw{
		vdoc(1, value.Int32(5)),
		vdoc(2, value.Str("5")), // string "5" — type bracket vs number 5
		vdoc(3, value.Int32(10)),
		vdoc(4, value.Array{value.Int32(5), value.Int32(6)}), // array traversal
		vdoc(5, value.Null{}),
		idDoc(6), // v missing
	}
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	cases := map[string]bson.D{
		"eq":     {{Key: "v", Value: int32(5)}},
		"gt":     {{Key: "v", Value: bson.D{{Key: "$gt", Value: 4}}}},
		"range":  {{Key: "v", Value: bson.D{{Key: "$gte", Value: 5}, {Key: "$lt", Value: 11}}}},
		"in":     {{Key: "v", Value: bson.D{{Key: "$in", Value: bson.A{int32(5), int32(10)}}}}},
		"ne":     {{Key: "v", Value: bson.D{{Key: "$ne", Value: int32(5)}}}},
		"exists": {{Key: "v", Value: bson.D{{Key: "$exists", Value: true}}}},
		"eqNull": {{Key: "v", Value: nil}},
		"or": {{Key: "$or", Value: bson.A{
			bson.D{{Key: "v", Value: int32(10)}},
			bson.D{{Key: "v", Value: bson.D{{Key: "$gte", Value: 100}}}},
		}}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			seedAndCompare(t, b, docs, f, byID)
		})
	}
}

func subv(field string, v value.Value) value.Value {
	d := value.NewDocument()
	d.Set(field, v)
	return d
}

// TestDiffFindOps: the M.2 operators ($size/$mod/$type/$bits*/$regex/$all/$elemMatch) must select
// identical document sets from moncko and the oracle.
func TestDiffFindOps(t *testing.T) {
	b := dialBackends(t)
	docs := []bson.Raw{
		vdoc(1, value.Int32(4)),
		vdoc(2, value.Int32(7)),
		vdoc(3, value.Str("hello")),
		vdoc(4, value.Str("world")),
		vdoc(5, value.Array{value.Int32(1), value.Int32(2), value.Int32(3)}),
		vdoc(6, value.Array{value.Int32(1), value.Int32(2)}),
		vdoc(7, value.Double(2.5)),
		vdoc(8, value.Array{subv("x", value.Int32(1)), subv("x", value.Int32(2))}),
	}
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	cases := map[string]bson.D{
		"size":             {{Key: "v", Value: bson.D{{Key: "$size", Value: 3}}}},
		"mod":              {{Key: "v", Value: bson.D{{Key: "$mod", Value: bson.A{3, 1}}}}},
		"typeString":       {{Key: "v", Value: bson.D{{Key: "$type", Value: "string"}}}},
		"typeNumber":       {{Key: "v", Value: bson.D{{Key: "$type", Value: "number"}}}},
		"bitsAllSet":       {{Key: "v", Value: bson.D{{Key: "$bitsAllSet", Value: 4}}}},
		"regex":            {{Key: "v", Value: bson.D{{Key: "$regex", Value: "^h"}}}},
		"regexInsensitive": {{Key: "v", Value: bson.D{{Key: "$regex", Value: "^H"}, {Key: "$options", Value: "i"}}}},
		"all":              {{Key: "v", Value: bson.D{{Key: "$all", Value: bson.A{1, 2, 3}}}}},
		"elemMatchValue":   {{Key: "v", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "$gt", Value: 1}, {Key: "$lt", Value: 3}}}}}},
		"elemMatchObject":  {{Key: "v", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "x", Value: 1}}}}}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			seedAndCompare(t, b, docs, f, byID)
		})
	}
}
