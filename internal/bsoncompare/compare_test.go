package bsoncompare

import (
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func raw(d bson.D) bson.Raw {
	b, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return b
}

func withID(id int, fields ...bson.E) bson.Raw {
	d := append(bson.D{{Key: "_id", Value: int32(id)}}, fields...)
	return raw(d)
}

func TestBoundedDoubleOnlyRelaxesDoubleScalars(t *testing.T) {
	nearA := raw(bson.D{{Key: "r", Value: 1.0}})
	nearB := raw(bson.D{{Key: "r", Value: 1.0 + 5e-10}})
	if DocsEqual(nearA, nearB, Logical()) {
		t.Fatal("logical compare must keep double bytes exact")
	}
	if !DocsEqual(nearA, nearB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation should relax same-type finite double low bits")
	}

	typeMismatch := raw(bson.D{{Key: "r", Value: int32(1)}})
	if DocsEqual(nearA, typeMismatch, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax BSON type")
	}

	shapeMismatch := raw(bson.D{{Key: "r", Value: 1.0}, {Key: "extra", Value: int32(1)}})
	if DocsEqual(nearA, shapeMismatch, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax field presence")
	}

	arrayOrderA := raw(bson.D{{Key: "a", Value: bson.A{1.0, 2.0}}})
	arrayOrderB := raw(bson.D{{Key: "a", Value: bson.A{2.0, 1.0}}})
	if DocsEqual(arrayOrderA, arrayOrderB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax array order")
	}
	arrayValueA := raw(bson.D{{Key: "a", Value: bson.A{1.0}}})
	arrayValueB := raw(bson.D{{Key: "a", Value: bson.A{1.0 + 5e-10}}})
	if DocsEqual(arrayValueA, arrayValueB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax array element values")
	}

	nonDoubleA := raw(bson.D{{Key: "r", Value: int64(10)}})
	nonDoubleB := raw(bson.D{{Key: "r", Value: int64(11)}})
	if DocsEqual(nonDoubleA, nonDoubleB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax non-double values")
	}

	passthroughA := raw(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: 2.0}})
	passthroughB := raw(bson.D{{Key: "r", Value: 1.0 + 5e-10}, {Key: "passthrough", Value: 2.0 + 5e-10}})
	if DocsEqual(passthroughA, passthroughB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation must not relax unlisted finite double paths")
	}

	nanPayloadA := raw(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: math.Float64frombits(0x7ff8000000000001)}})
	nanPayloadB := raw(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: math.Float64frombits(0x7ff8000000000002)}})
	if !DocsEqual(nanPayloadA, nanPayloadB, BoundedDouble("r")) {
		t.Fatal("bounded double approximation should preserve logical compare's same-type NaN payload exception")
	}
}

func TestBoundedDoubleRequiresExplicitScalarPath(t *testing.T) {
	for _, tc := range []struct {
		name string
		path []string
	}{
		{name: "missing"},
		{name: "empty", path: []string{""}},
		{name: "nested scalar", path: []string{"a.r"}},
		{name: "array element", path: []string{"a[]"}},
		{name: "nested array element", path: []string{"a[].r"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("BoundedDouble should reject non-top-level scalar paths")
				}
			}()
			_ = BoundedDouble(tc.path...)
		})
	}
}

func TestLogicalPreservesPassthroughNestedOrder(t *testing.T) {
	a := raw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := raw(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	if !DocsEqual(a, b, Logical()) {
		t.Fatal("top-level field order should be ignored")
	}
	reorderedNested := raw(bson.D{{Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}, {Key: "_id", Value: int32(1)}})
	if DocsEqual(a, reorderedNested, Logical()) {
		t.Fatal("embedded passthrough document field order must remain observable")
	}
	if !DocsEqual(a, reorderedNested, Logical("a")) {
		t.Fatal("explicitly constructed embedded document path should ignore field order")
	}
	arrA := raw(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}}})
	arrB := raw(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}}})
	if DocsEqual(arrA, arrB, Logical()) {
		t.Fatal("embedded passthrough documents inside arrays must remain order-checked")
	}
	if !DocsEqual(arrA, arrB, Logical("arr[]")) {
		t.Fatal("explicitly constructed array element document path should ignore field order")
	}
}

func TestByteExactDefaultKeepsRootOrderObservable(t *testing.T) {
	a := raw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := raw(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	reorderedNested := raw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}})
	if DocsEqual(a, b, ByteExact()) {
		t.Fatal("byte-exact compare must keep top-level field order observable")
	}
	if !DocsEqual(a, b, Logical()) {
		t.Fatal("logical compare should ignore result document field order")
	}
	if DocsEqual(a, reorderedNested, Logical()) {
		t.Fatal("logical compare must keep passthrough embedded order observable without a constructed path")
	}
	if !DocsEqual(a, reorderedNested, Logical("a")) {
		t.Fatal("logical compare should relax explicitly constructed embedded document paths")
	}
}

func TestSeqEqualSupportsLogicalSet(t *testing.T) {
	a := withID(1, bson.E{Key: "v", Value: int32(1)})
	b := withID(2, bson.E{Key: "v", Value: int32(2)})
	if SeqEqual([]bson.Raw{a, b}, []bson.Raw{b, a}, Logical()) {
		t.Fatal("logical ordered compare must keep result order observable")
	}
	if !SeqEqual([]bson.Raw{a, b}, []bson.Raw{b, a}, LogicalSet()) {
		t.Fatal("logical set compare should ignore result order")
	}
	if SeqEqual([]bson.Raw{a, a, b}, []bson.Raw{a, b, b}, LogicalSet()) {
		t.Fatal("logical set compare must preserve duplicate cardinality")
	}
}
