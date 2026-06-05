package mongotest

import (
	"bytes"
	"math"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

type compareMode int
type compareOrder int

const (
	compareByteExact compareMode = iota
	compareLogical
	compareApprox
)

const (
	compareOrdered compareOrder = iota
	compareSet
)

type compareSpec struct {
	order               compareOrder
	mode                compareMode
	constructedDocPaths []string
}

func byteExactSpec() compareSpec { return compareSpec{mode: compareByteExact} }

func logicalSpec(paths ...string) compareSpec {
	return compareSpec{mode: compareLogical, constructedDocPaths: paths}
}

func logicalSetSpec(paths ...string) compareSpec {
	return compareSpec{order: compareSet, mode: compareLogical, constructedDocPaths: paths}
}

func approxSpec(paths ...string) compareSpec {
	return compareSpec{mode: compareApprox, constructedDocPaths: paths}
}

func docsEqualBySpec(oracle, moncko bson.Raw, spec compareSpec) bool {
	switch spec.mode {
	case compareByteExact:
		return bytes.Equal(oracle, moncko)
	case compareLogical:
		return docLogicalEqual(oracle, moncko, spec.constructedDocPaths...)
	case compareApprox:
		return docApproxEqual(oracle, moncko, spec.constructedDocPaths...)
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
	case compareApprox:
		return "approx"
	default:
		return "unknown"
	}
}

// docLogicalEqual reports whether two BSON documents are equal ignoring the result document's field
// order, but value-exact for scalars, arrays, and embedded documents unless a constructed document path
// is explicitly named. The root relaxation is for server-constructed result documents; passthrough
// embedded documents stay byte/order-checked by default.
func docLogicalEqual(a, b bson.Raw, constructedDocPaths ...string) bool {
	return newRawCompare(false, constructedDocPaths...).docEqual(a, b, "")
}

// docApproxEqual is docLogicalEqual with a relative tolerance on double-vs-double scalars (for
// irrational results of $stdDevPop/$stdDevSamp and the like, whose last-bit rounding is not
// contractually reproducible across mongod's execution engines); every non-double value is exact.
func docApproxEqual(a, b bson.Raw, constructedDocPaths ...string) bool {
	return newRawCompare(true, constructedDocPaths...).docEqual(a, b, "")
}

type rawCompare struct {
	approx      bool
	logicalDocs map[string]bool
}

func newRawCompare(approx bool, constructedDocPaths ...string) rawCompare {
	logicalDocs := map[string]bool{"": true}
	for _, p := range constructedDocPaths {
		logicalDocs[p] = true
	}
	return rawCompare{approx: approx, logicalDocs: logicalDocs}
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
		if c.approx {
			return approxDoubleEqual(a.Double(), b.Double())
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

func approxDoubleEqual(x, y float64) bool {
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

func joinRawPath(base, field string) string {
	if base == "" {
		return field
	}
	return base + "." + field
}

func TestDocLogicalEqualPreservesPassthroughNestedOrder(t *testing.T) {
	mustRaw := func(d bson.D) bson.Raw {
		raw, err := bson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a := mustRaw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := mustRaw(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	if !docLogicalEqual(a, b) {
		t.Fatal("top-level field order should be ignored")
	}
	reorderedNested := mustRaw(bson.D{{Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}, {Key: "_id", Value: int32(1)}})
	if docLogicalEqual(a, reorderedNested) {
		t.Fatal("embedded passthrough document field order must remain observable")
	}
	if !docLogicalEqual(a, reorderedNested, "a") {
		t.Fatal("explicitly constructed embedded document path should ignore field order")
	}
	arrA := mustRaw(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}}})
	arrB := mustRaw(bson.D{{Key: "arr", Value: bson.A{bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}}})
	if docLogicalEqual(arrA, arrB) {
		t.Fatal("embedded passthrough documents inside arrays must remain order-checked")
	}
	if !docLogicalEqual(arrA, arrB, "arr[]") {
		t.Fatal("explicitly constructed array element document path should ignore field order")
	}
}

func TestDocsEqualBySpecPreservesByteExactDefault(t *testing.T) {
	mustRaw := func(d bson.D) bson.Raw {
		raw, err := bson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a := mustRaw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}})
	b := mustRaw(bson.D{{Key: "a", Value: bson.D{{Key: "x", Value: int32(1)}, {Key: "y", Value: int32(2)}}}, {Key: "_id", Value: int32(1)}})
	reorderedNested := mustRaw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "a", Value: bson.D{{Key: "y", Value: int32(2)}, {Key: "x", Value: int32(1)}}}})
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
	mustRaw := func(d bson.D) bson.Raw {
		raw, err := bson.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a := mustRaw(bson.D{{Key: "_id", Value: int32(1)}, {Key: "v", Value: int32(1)}})
	b := mustRaw(bson.D{{Key: "_id", Value: int32(2)}, {Key: "v", Value: int32(2)}})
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
