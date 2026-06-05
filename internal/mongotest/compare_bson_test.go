package mongotest

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type compareMode int
type compareOrder int

const (
	compareByteExact compareMode = iota
	compareLogical
	compareBoundedDoubleApprox
)

const (
	compareOrdered compareOrder = iota
	compareSet
)

type compareSpec struct {
	order               compareOrder
	mode                compareMode
	constructedDocPaths []string
	boundedDoublePaths  []string
}

func byteExactSpec() compareSpec { return compareSpec{mode: compareByteExact} }

func logicalSpec(paths ...string) compareSpec {
	return compareSpec{mode: compareLogical, constructedDocPaths: paths}
}

func logicalSetSpec(paths ...string) compareSpec {
	return compareSpec{order: compareSet, mode: compareLogical, constructedDocPaths: paths}
}

func boundedDoubleApproxSpec(paths ...string) compareSpec {
	if len(paths) == 0 {
		panic("mongotest: boundedDoubleApproxSpec requires at least one path")
	}
	for _, path := range paths {
		if path == "" || strings.Contains(path, ".") || strings.Contains(path, "[]") {
			panic("mongotest: boundedDoubleApproxSpec requires explicit top-level scalar paths")
		}
	}
	return compareSpec{mode: compareBoundedDoubleApprox, boundedDoublePaths: paths}
}

func docsEqualBySpec(oracle, moncko bson.Raw, spec compareSpec) bool {
	switch spec.mode {
	case compareByteExact:
		return bytes.Equal(oracle, moncko)
	case compareLogical:
		return docLogicalEqual(oracle, moncko, spec.constructedDocPaths...)
	case compareBoundedDoubleApprox:
		return docBoundedDoubleApproxEqual(oracle, moncko, spec.boundedDoublePaths, spec.constructedDocPaths...)
	default:
		panic("mongotest: unknown compare mode")
	}
}

func docSequencesEqualBySpec(oracle, moncko []bson.Raw, spec compareSpec) bool {
	if len(oracle) != len(moncko) {
		return false
	}
	switch spec.order {
	case compareOrdered:
		for i := range oracle {
			if !docsEqualBySpec(oracle[i], moncko[i], spec) {
				return false
			}
		}
		return true
	case compareSet:
		used := make([]bool, len(moncko))
		for _, od := range oracle {
			found := false
			for j, md := range moncko {
				if used[j] || !docsEqualBySpec(od, md, spec) {
					continue
				}
				used[j] = true
				found = true
				break
			}
			if !found {
				return false
			}
		}
		return true
	default:
		panic("mongotest: unknown compare order")
	}
}

func (s compareSpec) String() string {
	if s.order == compareSet {
		return s.mode.String() + "-set"
	}
	return s.mode.String()
}

func (m compareMode) String() string {
	switch m {
	case compareByteExact:
		return "byte-exact"
	case compareLogical:
		return "logical"
	case compareBoundedDoubleApprox:
		return "bounded-double-approx"
	default:
		return "unknown"
	}
}

// docLogicalEqual reports whether two BSON documents are equal ignoring the result document's field
// order, but value-exact for scalars, arrays, and embedded documents unless a constructed document path
// is explicitly named. The root relaxation is for server-constructed result documents; passthrough
// embedded documents stay byte/order-checked by default.
func docLogicalEqual(a, b bson.Raw, constructedDocPaths ...string) bool {
	return newRawCompare(nil, constructedDocPaths...).docEqual(a, b, "")
}

// docBoundedDoubleApproxEqual is docLogicalEqual with a relative tolerance on explicitly named top-level,
// same-type double scalar paths whose low bits are documented non-contracts. Every non-double value, BSON
// type, field presence, array order, unlisted finite double path, and unlisted embedded-document byte
// order remains exact; same-type double NaN payload/sign follows logical compare's documented
// non-contract.
func docBoundedDoubleApproxEqual(a, b bson.Raw, boundedDoublePaths []string, constructedDocPaths ...string) bool {
	return newRawCompare(boundedDoublePaths, constructedDocPaths...).docEqual(a, b, "")
}

type rawCompare struct {
	boundedDoublePaths map[string]bool
	logicalDocs        map[string]bool
}

func newRawCompare(boundedDoublePaths []string, constructedDocPaths ...string) rawCompare {
	logicalDocs := map[string]bool{"": true}
	for _, p := range constructedDocPaths {
		logicalDocs[p] = true
	}
	bounded := make(map[string]bool, len(boundedDoublePaths))
	for _, p := range boundedDoublePaths {
		bounded[p] = true
	}
	return rawCompare{boundedDoublePaths: bounded, logicalDocs: logicalDocs}
}

// docEqual compares one document at path. Only the root document and explicitly named constructed
// document paths are field-order-insensitive; every other embedded document must remain byte-identical.
func (c rawCompare) docEqual(a, b bson.Raw, path string) bool {
	if bytes.Equal(a, b) {
		return true
	}
	if !c.logicalDocs[path] {
		return false
	}
	ae, errA := a.Elements()
	be, errB := b.Elements()
	if errA != nil || errB != nil || len(ae) != len(be) {
		return false
	}
	bm := make(map[string][]bson.RawValue, len(be))
	for _, e := range be {
		bm[e.Key()] = append(bm[e.Key()], e.Value())
	}
	for _, e := range ae {
		cands := bm[e.Key()]
		found := -1
		for i, bv := range cands {
			if c.valEqual(e.Value(), bv, joinRawPath(path, e.Key())) {
				found = i
				break
			}
		}
		if found < 0 {
			return false
		}
		bm[e.Key()] = append(cands[:found], cands[found+1:]...)
	}
	return true
}

func (c rawCompare) valEqual(a, b bson.RawValue, path string) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case bson.TypeEmbeddedDocument:
		return c.docEqual(bson.Raw(a.Value), bson.Raw(b.Value), path)
	case bson.TypeArray:
		aa, _ := a.ArrayOK()
		ba, _ := b.ArrayOK()
		ae, errA := bson.Raw(aa).Elements()
		be, errB := bson.Raw(ba).Elements()
		if errA != nil || errB != nil || len(ae) != len(be) {
			return false
		}
		for i := range ae { // arrays are order-sensitive
			if !c.valEqual(ae[i].Value(), be[i].Value(), path+"[]") {
				return false
			}
		}
		return true
	case bson.TypeDouble:
		if c.boundedDoublePaths[path] {
			return boundedDoubleApproxEqual(a.Double(), b.Double())
		}
		// A NaN double's bit pattern (sign + payload) is NOT contractual: an aggregation that yields NaN
		// ($sum/$avg/arithmetic over a NaN or Inf+-Inf input) propagates whichever NaN the accumulation
		// happens to encounter first, and mongod does not guarantee $group accumulates in the input
		// order. Finite values, +/-0, and +/-Inf remain byte-exact.
		x, y := a.Double(), b.Double()
		if math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
		return bytes.Equal(a.Value, b.Value)
	default:
		return bytes.Equal(a.Value, b.Value)
	}
}

func boundedDoubleApproxEqual(x, y float64) bool {
	if x == y { // exact, including matching +/-Inf and +0/-0 (where the tolerance below would be NaN/Inf)
		return true
	}
	if math.IsNaN(x) && math.IsNaN(y) {
		return true
	}
	if math.IsInf(x, 0) || math.IsInf(y, 0) {
		return false // a non-matching infinity (incl. +Inf vs -Inf, or Inf vs finite) is a real difference
	}
	return math.Abs(x-y) <= 1e-9*(1+math.Max(math.Abs(x), math.Abs(y)))
}

func TestBoundedDoubleApproxOnlyRelaxesDoubleScalars(t *testing.T) {
	nearA := rawDoc(bson.D{{Key: "r", Value: 1.0}})
	nearB := rawDoc(bson.D{{Key: "r", Value: 1.0 + 5e-10}})
	if docsEqualBySpec(nearA, nearB, logicalSpec()) {
		t.Fatal("logical compare must keep double bytes exact")
	}
	if !docsEqualBySpec(nearA, nearB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation should relax same-type finite double low bits")
	}

	typeMismatch := rawDoc(bson.D{{Key: "r", Value: int32(1)}})
	if docsEqualBySpec(nearA, typeMismatch, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax BSON type")
	}

	shapeMismatch := rawDoc(bson.D{{Key: "r", Value: 1.0}, {Key: "extra", Value: int32(1)}})
	if docsEqualBySpec(nearA, shapeMismatch, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax field presence")
	}

	arrayOrderA := rawDoc(bson.D{{Key: "a", Value: bson.A{1.0, 2.0}}})
	arrayOrderB := rawDoc(bson.D{{Key: "a", Value: bson.A{2.0, 1.0}}})
	if docsEqualBySpec(arrayOrderA, arrayOrderB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax array order")
	}
	arrayValueA := rawDoc(bson.D{{Key: "a", Value: bson.A{1.0}}})
	arrayValueB := rawDoc(bson.D{{Key: "a", Value: bson.A{1.0 + 5e-10}}})
	if docsEqualBySpec(arrayValueA, arrayValueB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax array element values")
	}

	nonDoubleA := rawDoc(bson.D{{Key: "r", Value: int64(10)}})
	nonDoubleB := rawDoc(bson.D{{Key: "r", Value: int64(11)}})
	if docsEqualBySpec(nonDoubleA, nonDoubleB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax non-double values")
	}

	passthroughA := rawDoc(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: 2.0}})
	passthroughB := rawDoc(bson.D{{Key: "r", Value: 1.0 + 5e-10}, {Key: "passthrough", Value: 2.0 + 5e-10}})
	if docsEqualBySpec(passthroughA, passthroughB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation must not relax unlisted finite double paths")
	}

	nanPayloadA := rawDoc(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: math.Float64frombits(0x7ff8000000000001)}})
	nanPayloadB := rawDoc(bson.D{{Key: "r", Value: 1.0}, {Key: "passthrough", Value: math.Float64frombits(0x7ff8000000000002)}})
	if !docsEqualBySpec(nanPayloadA, nanPayloadB, boundedDoubleApproxSpec("r")) {
		t.Fatal("bounded double approximation should preserve logical compare's same-type NaN payload exception")
	}
}

func TestBoundedDoubleApproxRequiresExplicitScalarPath(t *testing.T) {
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
					t.Fatal("boundedDoubleApproxSpec should reject non-top-level scalar paths")
				}
			}()
			_ = boundedDoubleApproxSpec(tc.path...)
		})
	}
}

func joinRawPath(base, field string) string {
	if base == "" {
		return field
	}
	return base + "." + field
}

func TestDocLogicalEqualPreservesPassthroughNestedOrder(t *testing.T) {
	a := rawDoc(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := rawDoc(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	if !docLogicalEqual(a, b) {
		t.Fatal("top-level field order should be ignored")
	}
	reorderedNested := rawDoc(bson.D{{Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}, {Key: "_id", Value: int32(1)}})
	if docLogicalEqual(a, reorderedNested) {
		t.Fatal("embedded passthrough document field order must remain observable")
	}
	if !docLogicalEqual(a, reorderedNested, "a") {
		t.Fatal("explicitly constructed embedded document path should ignore field order")
	}
	arrA := rawDoc(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}}})
	arrB := rawDoc(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}}})
	if docLogicalEqual(arrA, arrB) {
		t.Fatal("embedded passthrough documents inside arrays must remain order-checked")
	}
	if !docLogicalEqual(arrA, arrB, "arr[]") {
		t.Fatal("explicitly constructed array element document path should ignore field order")
	}
}

func TestDocsEqualBySpecPreservesByteExactDefault(t *testing.T) {
	a := rawDoc(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := rawDoc(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	reorderedNested := rawDoc(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}})
	if docsEqualBySpec(a, b, byteExactSpec()) {
		t.Fatal("byte-exact compare must keep top-level field order observable")
	}
	if !docsEqualBySpec(a, b, logicalSpec()) {
		t.Fatal("logical compare should ignore result document field order")
	}
	if docsEqualBySpec(a, reorderedNested, logicalSpec()) {
		t.Fatal("logical compare must keep passthrough embedded order observable without a constructed path")
	}
	if !docsEqualBySpec(a, reorderedNested, logicalSpec("a")) {
		t.Fatal("logical compare should relax explicitly constructed embedded document paths")
	}
}

func TestDocSequencesEqualBySpecSupportsLogicalSet(t *testing.T) {
	a := docWithID(1, bE("v", int32(1)))
	b := docWithID(2, bE("v", int32(2)))
	if docSequencesEqualBySpec([]bson.Raw{a, b}, []bson.Raw{b, a}, logicalSpec()) {
		t.Fatal("logical ordered compare must keep result order observable")
	}
	if !docSequencesEqualBySpec([]bson.Raw{a, b}, []bson.Raw{b, a}, logicalSetSpec()) {
		t.Fatal("logical set compare should ignore result order")
	}
	if docSequencesEqualBySpec([]bson.Raw{a, a, b}, []bson.Raw{a, b, b}, logicalSetSpec()) {
		t.Fatal("logical set compare must preserve duplicate cardinality")
	}
}
