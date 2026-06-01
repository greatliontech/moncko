//go:build conformance

package value

import (
	"context"
	"math"
	"os"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func mongoClient(t *testing.T) *mongo.Client {
	uri := os.Getenv("MONCKO_MONGO_URI")
	if uri == "" {
		t.Skip("MONCKO_MONGO_URI not set (live differential; needs mongo:8.0)")
	}
	cli, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cli.Disconnect(context.Background()) })
	return cli
}

// TestDiffNumericOrder inserts a numeric corpus (int32/int64/double/decimal incl. NaN, ±Inf, -0, the
// inexact-double boundary, and the int64 precision edge) into real mongo:8.0, sorts server-side,
// and asserts moncko's Compare AGREES with mongo's order for every consecutive pair — the hard,
// empirical check that the math/big decimal port matches mongo's Intel-decimal behaviour. Each value
// is also round-tripped through Decode. Build-tagged `conformance`.
func TestDiffNumericOrder(t *testing.T) {
	cli := mongoClient(t)
	ctx := context.Background()
	coll := cli.Database("moncko_diff").Collection("nums")
	_ = coll.Drop(ctx)

	d := func(s string) bson.Decimal128 {
		v, err := bson.ParseDecimal128(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	corpus := []any{
		int32(-5), int32(0), int32(3), int64(-5), int64(9000000000), int64(math.MaxInt64),
		1.5, 3.0, 0.1, math.Inf(1), math.Inf(-1), math.NaN(),
		d("NaN"), d("Infinity"), d("-Infinity"), d("1.5"), d("1.50"), d("0.1"),
		d("5"), d("9223372036854775808"), d("-0"), d("1.0000000000000000000000000000001"),
	}
	docs := make([]any, len(corpus))
	for i, v := range corpus {
		docs[i] = bson.D{{Key: "_id", Value: i}, {Key: "v", Value: v}}
	}
	if _, err := coll.InsertMany(ctx, docs); err != nil {
		t.Fatal(err)
	}

	cur, err := coll.Find(ctx, bson.D{}, options.Find().SetSort(bson.D{{Key: "v", Value: 1}}))
	if err != nil {
		t.Fatal(err)
	}
	var got []bson.Raw
	if err := cur.All(ctx, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(corpus) {
		t.Fatalf("got %d docs, want %d", len(got), len(corpus))
	}

	seq := make([]Value, len(got))
	for i, raw := range got {
		v, err := Decode(raw.Lookup("v"))
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		seq[i] = v
	}
	for i := 1; i < len(seq); i++ {
		if Compare(seq[i-1], seq[i]) > 0 {
			t.Errorf("moncko disagrees with mongo sort at index %d: Compare(%T, %T) > 0\n  prev=%s\n  next=%s",
				i, seq[i-1], seq[i], got[i-1].Lookup("v").String(), got[i].Lookup("v").String())
		}
	}
	t.Logf("verified %d numeric values: moncko.Compare agrees with the live mongo sort order", len(seq))
}
