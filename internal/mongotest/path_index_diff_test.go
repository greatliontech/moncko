//go:build conformance

package mongotest

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// TestDiffNumericIndexPath: a numeric path component (arr.N) must resolve to the array element at that
// index, exactly as mongo's ElementPath does — the surface that the candosa monolith hit as a
// silent-wrong ({arr.0:{$exists:true}} returned nothing). Enumerated against the oracle over a corpus
// mixing scalars, sub-documents, nested arrays, and a literal "0" field, across $exists / equality /
// nested-index / comparison filters.
func TestDiffNumericIndexPath(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})

	docs := []bson.Raw{
		docWithID(0, bE("arr", bson.A{bD(bE("x", int32(1)))})),                        // [ {x:1} ]
		docWithID(1, bE("arr", bson.A{int32(7), int32(8), int32(9)})),                 // scalars
		docWithID(2, bE("arr", bson.A{bD(bE("0", "fieldZero"))})),                     // element has a field literally named "0"
		docWithID(3, bE("arr", bson.A{bson.A{int32(1), int32(2)}, bson.A{int32(3)}})), // array of arrays
		docWithID(4, bE("arr", bson.A{})),                                             // empty array
		docWithID(5, bE("other", int32(1))),                                           // no arr at all
		docWithID(6, bE("arr", bD(bE("0", "objNotArray")))),                           // arr is an object, not an array
	}

	filters := []bson.D{
		{{Key: "arr.0", Value: bson.D{{Key: "$exists", Value: true}}}},
		{{Key: "arr.0", Value: bson.D{{Key: "$exists", Value: false}}}},
		{{Key: "arr.1", Value: bson.D{{Key: "$exists", Value: true}}}},
		{{Key: "arr.2", Value: bson.D{{Key: "$exists", Value: true}}}},
		{{Key: "arr.0", Value: int32(7)}},
		{{Key: "arr.1", Value: int32(8)}},
		{{Key: "arr.0", Value: "fieldZero"}},   // matches the literal "0" field AND/OR the offset
		{{Key: "arr.0", Value: "objNotArray"}}, // object path, not an array offset
		{{Key: "arr.0.x", Value: int32(1)}},
		{{Key: "arr.0", Value: int32(1)}}, // arr[0] is [1,2]: element-vs-array semantics
		{{Key: "arr.0", Value: bson.D{{Key: "$gte", Value: int32(7)}}}},
		{{Key: "arr.5", Value: bson.D{{Key: "$exists", Value: false}}}},
	}

	for _, f := range filters {
		seedAndCompareIn(t, b, coll, docs, f, byID)
	}
}
