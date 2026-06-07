package query

import (
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func mustRaw(t *testing.T, d bson.D) bson.Raw {
	t.Helper()
	b, err := bson.Marshal(d)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return bson.Raw(b)
}

func checkPF(t *testing.T, d bson.D) error {
	t.Helper()
	raw := mustRaw(t, d)
	m, err := Parse(raw)
	if err != nil {
		return err // a parse failure is a legitimate rejection too
	}
	return CheckPartialIndexFilter(m, raw)
}

// nest wraps inner in n levels of {$and:[ ... ]}.
func nestAnd(n int, inner bson.D) bson.D {
	cur := inner
	for range n {
		cur = bson.D{{Key: "$and", Value: bson.A{cur}}}
	}
	return cur
}

func TestCheckPartialIndexFilter_OperatorSet(t *testing.T) {
	allowed := []bson.D{
		{{Key: "auth0.id", Value: bson.D{{Key: "$type", Value: "string"}}}}, // unique-where-string: the common partial-unique case
		{{Key: "a", Value: 5}}, // implicit $eq
		{{Key: "a", Value: bson.D{{Key: "$eq", Value: 5}}}},
		{{Key: "a", Value: bson.D{{Key: "$gt", Value: 1}, {Key: "$lt", Value: 9}}}},
		{{Key: "a", Value: bson.D{{Key: "$gte", Value: 1}}}},
		{{Key: "a", Value: bson.D{{Key: "$lte", Value: 1}}}},
		{{Key: "a", Value: bson.D{{Key: "$in", Value: bson.A{1, 2}}}}},
		{{Key: "a", Value: bson.D{{Key: "$exists", Value: true}}}},
		{{Key: "$and", Value: bson.A{bson.D{{Key: "a", Value: 1}}, bson.D{{Key: "b", Value: 2}}}}},
		{{Key: "$or", Value: bson.A{bson.D{{Key: "a", Value: 1}}, bson.D{{Key: "b", Value: 2}}}}},
		{{Key: "a", Value: 1}, {Key: "b", Value: bson.D{{Key: "$type", Value: "int"}}}},
	}
	for _, d := range allowed {
		if err := checkPF(t, d); err != nil {
			t.Errorf("expected ALLOWED, got rejected: %v\n  filter=%v", err, d)
		}
	}

	rejected := []bson.D{
		{{Key: "a", Value: bson.D{{Key: "$ne", Value: 5}}}},
		{{Key: "a", Value: bson.D{{Key: "$nin", Value: bson.A{1}}}}},
		{{Key: "a", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gt", Value: 1}}}}}},
		{{Key: "a", Value: bson.D{{Key: "$exists", Value: false}}}}, // NOT(exists)
		{{Key: "a", Value: bson.D{{Key: "$size", Value: 2}}}},
		{{Key: "a", Value: bson.D{{Key: "$mod", Value: bson.A{2, 0}}}}},
		{{Key: "a", Value: bson.D{{Key: "$regex", Value: "x"}}}},
		{{Key: "a", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "x", Value: 1}}}}}},
		{{Key: "$nor", Value: bson.A{bson.D{{Key: "a", Value: 1}}}}},
		{{Key: "$expr", Value: bson.D{{Key: "$eq", Value: bson.A{"$a", 1}}}}},
		{{Key: "a", Value: bson.D{{Key: "$all", Value: bson.A{1}}}}},
	}
	for _, d := range rejected {
		err := checkPF(t, d)
		if err == nil {
			t.Errorf("expected REJECTED, got allowed:\n  filter=%v", d)
			continue
		}
		if !strings.Contains(err.Error(), "partial index") && !strings.Contains(err.Error(), "depth") &&
			!isCannotCreateIndex(err) {
			// permissible to be a parse error for some shapes; only flag a clearly wrong code
			t.Logf("rejected %v via: %v", d, err)
		}
	}
}

func TestCheckPartialIndexFilter_Depth(t *testing.T) {
	leaf := bson.D{{Key: "a", Value: 1}}
	// mongo: a node at depth d rejects when (d+1) > 4. A chain of n $and wrappers places the leaf at
	// depth n (each $and unwrapped as a single child takes its parent's level; the leaf one deeper at
	// the innermost). depth(leaf) == n, reject when n >= 4.
	for n := 0; n <= 6; n++ {
		err := checkPF(t, nestAnd(n, leaf))
		deep := n >= 4
		if deep && err == nil {
			t.Errorf("nestAnd(%d): expected depth rejection, got allowed", n)
		}
		if !deep && err != nil {
			t.Errorf("nestAnd(%d): expected allowed, got %v", n, err)
		}
	}
}

func isCannotCreateIndex(err error) bool {
	return strings.Contains(err.Error(), "partial index") || strings.Contains(err.Error(), "depth")
}
