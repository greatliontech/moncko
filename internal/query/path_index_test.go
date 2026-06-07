package query

import (
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func matchRawFilter(t *testing.T, filter, doc bson.D) bool {
	t.Helper()
	fr, err := bson.Marshal(filter)
	if err != nil {
		t.Fatalf("marshal filter: %v", err)
	}
	dr, err := bson.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	m, err := Parse(bson.Raw(fr))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d, err := value.FromRaw(bson.Raw(dr))
	if err != nil {
		t.Fatalf("FromRaw: %v", err)
	}
	ok, err := m.Matches(d, nil)
	if err != nil {
		t.Fatalf("Matches: %v", err)
	}
	return ok
}

func TestArrayOffset(t *testing.T) {
	for _, c := range []struct {
		s    string
		n    int
		want bool
	}{
		{"0", 0, true}, {"1", 1, true}, {"10", 10, true},
		{"01", 0, false}, {"00", 0, false}, {"", 0, false},
		{"-1", 0, false}, {"x", 0, false}, {"1.0", 0, false},
	} {
		n, ok := arrayOffset(c.s)
		if ok != c.want || (ok && n != c.n) {
			t.Errorf("arrayOffset(%q) = (%d,%v), want (%d,%v)", c.s, n, ok, c.n, c.want)
		}
	}
}

// TestNumericIndexPath pins mongo's ElementPath array-offset traversal: a numeric path component
// resolves to the element at that index, in addition to a field-named-N lookup. The first case is the
// candosa-found silent-wrong ({arr.0:{$exists:true}} returned false).
func TestNumericIndexPath(t *testing.T) {
	ex := func(v any) bson.D { return bson.D{{Key: "$exists", Value: v}} }
	cases := []struct {
		name   string
		doc    bson.D
		filter bson.D
		want   bool
	}{
		{"arr.0 exists over [{x:1}]",
			bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "x", Value: int32(1)}}}}},
			bson.D{{Key: "arr.0", Value: ex(true)}}, true},
		{"arr.1 exists when only one element",
			bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "x", Value: int32(1)}}}}},
			bson.D{{Key: "arr.1", Value: ex(true)}}, false},
		{"arr.0 equality to the element's value",
			bson.D{{Key: "arr", Value: bson.A{int32(7), int32(8)}}},
			bson.D{{Key: "arr.0", Value: int32(7)}}, true},
		{"arr.1 equality",
			bson.D{{Key: "arr", Value: bson.A{int32(7), int32(8)}}},
			bson.D{{Key: "arr.1", Value: int32(8)}}, true},
		{"arr.0.b.c nested through index",
			bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "b", Value: bson.D{{Key: "c", Value: int32(5)}}}}}}},
			bson.D{{Key: "arr.0.b.c", Value: int32(5)}}, true},
		{"field-named-0 still works (not only the index)",
			bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "0", Value: "zero"}}}}},
			bson.D{{Key: "arr.0", Value: "zero"}}, true},
		{"arr.0 exists:false when index absent",
			bson.D{{Key: "arr", Value: bson.A{int32(7)}}},
			bson.D{{Key: "arr.5", Value: ex(false)}}, true},
	}
	for _, c := range cases {
		if got := matchRawFilter(t, c.filter, c.doc); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
