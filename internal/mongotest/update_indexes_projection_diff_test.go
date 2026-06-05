//go:build conformance

package mongotest

import (
	"math"
	"slices"
	"strconv"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// --- $bit / $pull update operators ---

// genBitDoc builds a corpus document {_id, a?, b?} where each field is an int32, an int64, a
// non-integral double (→ a $bit write error), or absent (→ $bit creates it from 0).
func genBitDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	for _, f := range []string{"a", "b"} {
		switch rapid.IntRange(0, 3).Draw(t, "bfk_"+f) {
		case 1:
			d = append(d, bE(f, int32(rapid.IntRange(-8, 8).Draw(t, "bi32_"+f))))
		case 2:
			d = append(d, bE(f, int64(rapid.IntRange(-8, 8).Draw(t, "bi64_"+f))))
		case 3:
			d = append(d, bE(f, float64(rapid.IntRange(-8, 8).Draw(t, "bd_"+f))))
			// case 0: absent
		}
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genBitUpdate builds a {$bit: {field: {and|or|xor: <int>}}} update, with an int32 or int64 operand
// (so the int32/int64 result-type widening is exercised), plus occasional invalid forms to pin the
// BadValue parse errors.
func genBitUpdate(t *rapid.T) bson.D {
	path := rapid.SampledFrom([]string{"a", "b"}).Draw(t, "bpath")
	op := rapid.SampledFrom([]string{"and", "or", "xor"}).Draw(t, "bop")
	var operand any
	if rapid.Bool().Draw(t, "boplong") {
		operand = int64(rapid.IntRange(-8, 8).Draw(t, "bol"))
	} else {
		operand = int32(rapid.IntRange(-8, 8).Draw(t, "boi"))
	}
	switch rapid.IntRange(0, 8).Draw(t, "binv") {
	case 0:
		return bD(bE("$bit", bD(bE(path, int32(5))))) // not an object
	case 1:
		return bD(bE("$bit", bD(bE(path, bD())))) // empty op object
	case 2:
		return bD(bE("$bit", bD(bE(path, bD(bE("nope", int32(1))))))) // unknown operator
	case 3:
		return bD(bE("$bit", bD(bE(path, bD(bE("and", float64(2))))))) // non-integer operand
	default:
		return bD(bE("$bit", bD(bE(path, bD(bE(op, operand))))))
	}
}

// TestDiffUpdateBitRapid: random $bit over an integer corpus must agree with the oracle on the update
// outcome (n/nModified/writeErrors — a non-integral field is a write error) and the resulting documents.
func TestDiffUpdateBitRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genBitDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genBitUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// genPullArray builds a 0–5 element array mixing small ints, value-colliding doubles, and {k,m}
// documents — so $pull's equality, predicate, and object-query modes all have matching candidates.
func genPullArray(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		switch rapid.IntRange(0, 3).Draw(t, "pel") {
		case 0, 1:
			return int32(rapid.IntRange(0, 6).Draw(t, "pei"))
		case 2:
			return bD(bE("k", int32(rapid.IntRange(0, 3).Draw(t, "pek"))), bE("m", int32(rapid.IntRange(0, 3).Draw(t, "pem"))))
		default:
			return float64(rapid.IntRange(0, 6).Draw(t, "ped"))
		}
	}), 0, 5).Draw(t, "pln"))
}

// genPullDoc builds {_id, arr?} where arr is an array, absent, or a non-array scalar (→ $pull error).
func genPullDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "pfk") {
	case 1, 2:
		d = append(d, bE("arr", genPullArray(t)))
	case 3:
		d = append(d, bE("arr", int32(5)))
		// case 0: arr absent
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genPullUpdate builds a {$pull: {arr: <spec>}} update across the three match modes: a scalar
// (equality), a query-operator object ($gt / $in — a predicate on each element), and a non-operator
// object ({k: N} — a query matched against document elements).
func genPullUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "pmode") {
	case 0:
		return bD(bE("$pull", bD(bE("arr", int32(rapid.IntRange(0, 6).Draw(t, "peq"))))))
	case 1:
		return bD(bE("$pull", bD(bE("arr", bD(bE("$gt", int32(rapid.IntRange(0, 6).Draw(t, "pgt"))))))))
	case 2:
		lst := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			return int32(rapid.IntRange(0, 6).Draw(t, "pini"))
		}), 0, 3).Draw(t, "pinn"))
		return bD(bE("$pull", bD(bE("arr", bD(bE("$in", lst))))))
	default:
		return bD(bE("$pull", bD(bE("arr", bD(bE("k", int32(rapid.IntRange(0, 3).Draw(t, "pok"))))))))
	}
}

// TestDiffUpdatePullRapid: random $pull (all three match modes) over a mixed array corpus must agree
// with the oracle on the update outcome (a non-array field is a write error) and the resulting
// documents (array order preserved).
func TestDiffUpdatePullRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPullDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPullUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- array-index update paths: numeric path segments (a.0, a.1.x, a.5) resolved against the field
// operators, plus $rename's through-an-array prohibition. A numeric segment indexes an array that
// already exists (out of bounds pads with nulls), is a literal field name in a document, and freshly
// created levels are always documents (createPathAt) — so the corpus puts an array (mixing scalars,
// nulls, sub-docs, and nested arrays), a document with numeric-looking keys, a scalar, or nothing at
// "a", and the generator spans both numeric and non-numeric (PathNotViable) segments. ---

func genArrPathArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "apn")
	a := make(bson.A, n)
	for i := range a {
		switch rapid.IntRange(0, 4).Draw(t, "ape") {
		case 0, 1:
			a[i] = int32(rapid.IntRange(-4, 9).Draw(t, "api"))
		case 2:
			a[i] = bD(bE("x", int32(rapid.IntRange(0, 5).Draw(t, "apx"))))
		case 3:
			a[i] = nil
		default:
			m := rapid.IntRange(0, 2).Draw(t, "apnest")
			inner := make(bson.A, m)
			for j := range inner {
				inner[j] = int32(rapid.IntRange(0, 5).Draw(t, "apii"))
			}
			a[i] = inner
		}
	}
	return a
}

func genArrPathDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 5).Draw(t, "apfk") {
	case 0, 1, 2:
		d = append(d, bE("a", genArrPathArray(t)))
	case 3: // a document whose keys look numeric — "a.0" here is the field "0", not an index
		d = append(d, bE("a", bD(
			bE("0", int32(rapid.IntRange(0, 5).Draw(t, "ap0"))),
			bE("1", int32(rapid.IntRange(0, 5).Draw(t, "ap1"))))))
	case 4:
		d = append(d, bE("a", int32(rapid.IntRange(0, 5).Draw(t, "apsc"))))
		// case 5: a absent
	}
	if rapid.Bool().Draw(t, "apb") {
		d = append(d, bE("b", int32(rapid.IntRange(0, 5).Draw(t, "apbv"))))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

var arrUpdatePaths = []string{"a", "a.0", "a.1", "a.2", "a.5", "a.x", "a.0.x", "a.1.x", "a.0.0", "b.0", "b"}

func genArrPathUpdate(t *rapid.T) bson.D {
	p := rapid.SampledFrom(arrUpdatePaths).Draw(t, "appath")
	switch rapid.IntRange(0, 8).Draw(t, "apop") {
	case 0:
		return bD(bE("$set", bD(bE(p, genConst(t)))))
	case 1:
		return bD(bE("$unset", bD(bE(p, ""))))
	case 2:
		return bD(bE("$inc", bD(bE(p, int32(rapid.IntRange(-5, 5).Draw(t, "apinc"))))))
	case 3:
		return bD(bE("$mul", bD(bE(p, int32(rapid.IntRange(-3, 3).Draw(t, "apmul"))))))
	case 4:
		return bD(bE("$min", bD(bE(p, genConst(t)))))
	case 5:
		return bD(bE("$max", bD(bE(p, genConst(t)))))
	case 6:
		return bD(bE("$push", bD(bE(p, int32(rapid.IntRange(0, 5).Draw(t, "appush"))))))
	case 7: // $rename across array-traversing endpoints → BadValue (or a no-op when the source is absent)
		src := rapid.SampledFrom([]string{"a", "a.0", "a.1", "b"}).Draw(t, "aprs")
		dst := rapid.SampledFrom([]string{"b", "c", "a.0", "c.0"}).Draw(t, "aprd")
		if src == dst {
			dst = "zz"
		}
		return bD(bE("$rename", bD(bE(src, dst))))
	default:
		return bD(bE("$pop", bD(bE(p, rapid.SampledFrom([]int32{1, -1}).Draw(t, "appop")))))
	}
}

// TestDiffUpdateArrayPathRapid: random field-operator updates over numeric/array-traversing paths must
// agree with the oracle on the update outcome (n/nModified/writeErrors — non-array $push, non-numeric
// $inc, $rename-through-an-array, and non-viable paths all error) and the resulting documents
// (array order and null-padding exact).
func TestDiffUpdateArrayPathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrPathDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genArrPathUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- first-match positional $ update operator: a $ segment resolves to the index of the first array
// element the query matched (mongo's elemMatchKey, recomputed per matched document). The corpus draws
// a per-check array "mode" (scalar elements or {x} sub-docs) so the query and update target the same
// shape; it covers matching predicates ($eq/$gt/$lt/$in/$elemMatch — the bound element is updated), a
// query that selects the document without binding to an array element (positional fails, BadValue),
// and the parse errors (a $ in the first position / two $ in one path → BadValue). ---

func genDollarDoc(t *rapid.T, id, mode int) bson.Raw {
	d := bD(bE("_id", int32(id)), bE("k", int32(rapid.IntRange(0, 5).Draw(t, "dk"))))
	switch rapid.IntRange(0, 5).Draw(t, "ddshape") {
	case 0: // arr absent
	case 1: // arr a non-array scalar
		d = append(d, bE("arr", int32(rapid.IntRange(0, 9).Draw(t, "dnsc"))))
	default:
		a := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			if mode == 0 {
				return int32(rapid.IntRange(0, 9).Draw(t, "dsv"))
			}
			return bD(bE("x", int32(rapid.IntRange(0, 9).Draw(t, "ddx"))))
		}), 0, 5).Draw(t, "darn"))
		d = append(d, bE("arr", a))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genDollarCase returns a (filter, update, multi) for the positional-$ surface, compatible with the
// drawn array mode (0 = scalar elements, 1 = {x} sub-docs).
func genDollarCase(t *rapid.T, mode int) (bson.D, bson.D, bool) {
	multi := rapid.Bool().Draw(t, "dmulti")
	switch rapid.IntRange(0, 9).Draw(t, "dcase") {
	case 0: // $ in the first position → BadValue (parse)
		return bD(), bD(bE("$set", bD(bE("$", int32(1))))), multi
	case 1: // two $ in one path → BadValue (parse)
		return bD(), bD(bE("$set", bD(bE("arr.$.y.$", int32(1))))), multi
	case 2: // selects the document without binding to an array element → positional fails (BadValue)
		return bD(bE("k", bD(bE("$gte", int32(0))))), bD(bE("$set", bD(bE("arr.$", int32(7))))), false
	}
	v := int32(rapid.IntRange(0, 9).Draw(t, "dv"))
	if mode == 0 { // scalar array
		filter := rapid.SampledFrom([]bson.D{
			bD(bE("arr", bD(bE("$gte", v)))),
			bD(bE("arr", bD(bE("$lt", v)))),
			bD(bE("arr", v)),
			bD(bE("arr", bD(bE("$in", bson.A{v, v + 1})))),
			bD(bE("arr", bD(bE("$elemMatch", bD(bE("$gte", v), bE("$lte", v+3)))))),
		}).Draw(t, "dsfilter")
		upd := rapid.SampledFrom([]bson.D{
			bD(bE("$set", bD(bE("arr.$", int32(rapid.IntRange(0, 9).Draw(t, "dsset")))))),
			bD(bE("$inc", bD(bE("arr.$", int32(rapid.IntRange(-3, 3).Draw(t, "dsinc")))))),
			bD(bE("$mul", bD(bE("arr.$", int32(rapid.IntRange(0, 3).Draw(t, "dsmul")))))),
			bD(bE("$unset", bD(bE("arr.$", "")))),
		}).Draw(t, "dsupd")
		return filter, upd, multi
	}
	// doc array {x}
	filter := rapid.SampledFrom([]bson.D{
		bD(bE("arr.x", bD(bE("$gte", v)))),
		bD(bE("arr.x", v)),
		bD(bE("arr", bD(bE("$elemMatch", bD(bE("x", bD(bE("$gte", v)))))))),
	}).Draw(t, "ddfilter")
	upd := rapid.SampledFrom([]bson.D{
		bD(bE("$set", bD(bE("arr.$.x", int32(rapid.IntRange(0, 9).Draw(t, "ddset")))))),
		bD(bE("$inc", bD(bE("arr.$.x", int32(rapid.IntRange(-3, 3).Draw(t, "ddinc")))))),
		bD(bE("$set", bD(bE("arr.$.y", int32(rapid.IntRange(0, 9).Draw(t, "ddsety")))))), // a new sub-field
		bD(bE("$unset", bD(bE("arr.$.x", "")))),
	}).Draw(t, "ddupd")
	return filter, upd, multi
}

// TestDiffUpdatePositionalRapid: random positional-$ updates must agree with the oracle on the outcome
// (the bound element's value, n/nModified, the BadValue for a missing array match or a malformed $
// path) and the resulting documents.
func TestDiffUpdatePositionalRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		mode := rapid.IntRange(0, 1).Draw(t, "dmode")
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genDollarDoc(t, i, mode)
		}
		filter, u, multi := genDollarCase(t, mode)
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, false)
	})
}

// --- all-positional $[] update operator: a $[] segment fans the operator out over every element of
// the array it addresses, which must already exist and be an array (else BadValue); an empty array is
// a no-op. The corpus puts an array of scalars / sub-docs / nested arrays, a non-array scalar, or
// nothing at "arr", and paths span $[], $[].x (per-element field), and $[].$[] (nested). ---

func genPositionalArray(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		switch rapid.IntRange(0, 3).Draw(t, "pae") {
		case 0, 1:
			return int32(rapid.IntRange(-4, 9).Draw(t, "pai"))
		case 2:
			return bD(bE("x", int32(rapid.IntRange(0, 5).Draw(t, "pax"))))
		default:
			return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
				return int32(rapid.IntRange(0, 5).Draw(t, "paii"))
			}), 0, 3).Draw(t, "panest"))
		}
	}), 0, 4).Draw(t, "pan"))
}

func genPositionalDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 5).Draw(t, "ppfk") {
	case 0, 1, 2, 3:
		d = append(d, bE("arr", genPositionalArray(t)))
	case 4:
		d = append(d, bE("arr", int32(rapid.IntRange(0, 5).Draw(t, "ppsc")))) // non-array → BadValue
		// case 5: arr absent → "must exist" BadValue
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

var positionalPaths = []string{"arr.$[]", "arr.$[].x", "arr.$[].$[]"}

func genPositionalUpdate(t *rapid.T) bson.D {
	p := rapid.SampledFrom(positionalPaths).Draw(t, "pppath")
	switch rapid.IntRange(0, 7).Draw(t, "pppop") {
	case 0:
		return bD(bE("$set", bD(bE(p, genConst(t)))))
	case 1:
		return bD(bE("$inc", bD(bE(p, int32(rapid.IntRange(-5, 5).Draw(t, "ppinc"))))))
	case 2:
		return bD(bE("$mul", bD(bE(p, int32(rapid.IntRange(-3, 3).Draw(t, "ppmul"))))))
	case 3:
		return bD(bE("$min", bD(bE(p, genConst(t)))))
	case 4:
		return bD(bE("$max", bD(bE(p, genConst(t)))))
	case 5:
		return bD(bE("$unset", bD(bE(p, ""))))
	case 6:
		return bD(bE("$push", bD(bE(p, int32(rapid.IntRange(0, 5).Draw(t, "pppush"))))))
	default:
		return bD(bE("$pop", bD(bE(p, rapid.SampledFrom([]int32{1, -1}).Draw(t, "pppop")))))
	}
}

// TestDiffUpdatePositionalAllRapid: random field-operator updates over $[] paths must agree with the
// oracle on the update outcome (a missing/non-array target is BadValue; per-element type errors
// propagate) and the resulting documents (every element updated, order preserved).
func TestDiffUpdatePositionalAllRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPositionalDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPositionalUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- $[<identifier>] array-filter update operator: a $[id] segment applies the operator to the array
// elements its declared arrayFilter matches (the element is bound to the identifier and tested). The
// corpus is an array of {v,k} sub-documents; the generator exercises element- and field-targeted
// updates plus the parse/validation errors (unused / missing / bad-placeholder / duplicate /
// first-position). ---

func genArrayFilterDoc(t *rapid.T, id int) bson.Raw {
	arr := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "afv"))), bE("k", int32(rapid.IntRange(0, 3).Draw(t, "afk"))))
	}), 0, 5).Draw(t, "afn"))
	return docWithID(id, bE("arr", arr))
}

// genArrayFilterUpdate returns an update document and its arrayFilters array, spanning the valid
// element-/field-targeted forms and the parse/validation-error forms.
func genArrayFilterUpdate(t *rapid.T) (bson.D, bson.A) {
	n := int32(rapid.IntRange(0, 9).Draw(t, "afthr"))
	k := int32(rapid.IntRange(0, 3).Draw(t, "afmk"))
	switch rapid.IntRange(0, 9).Draw(t, "afmode") {
	case 0: // $inc the v of elements whose v >= n
		return bD(bE("$inc", bD(bE("arr.$[e].v", int32(rapid.IntRange(-3, 3).Draw(t, "afi")))))),
			bson.A{bD(bE("e.v", bD(bE("$gte", n))))}
	case 1: // $set the v of elements whose k == k
		return bD(bE("$set", bD(bE("arr.$[e].v", int32(rapid.IntRange(0, 9).Draw(t, "afs")))))),
			bson.A{bD(bE("e.k", k))}
	case 2: // $mul the v of elements whose v < n
		return bD(bE("$mul", bD(bE("arr.$[e].v", int32(rapid.IntRange(-3, 3).Draw(t, "afm")))))),
			bson.A{bD(bE("e.v", bD(bE("$lt", n))))}
	case 3: // $unset the v field of elements whose k == k
		return bD(bE("$unset", bD(bE("arr.$[e].v", "")))),
			bson.A{bD(bE("e.k", k))}
	case 4: // $set the whole matched element (replacing the sub-document) for elements whose k == k
		return bD(bE("$set", bD(bE("arr.$[e]", genConst(t))))),
			bson.A{bD(bE("e.k", k))}
	case 5: // a declared filter no path uses → FailedToParse
		return bD(bE("$set", bD(bE("arr.$[].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n))))}
	case 6: // a $[z] with no declared filter → BadValue
		return bD(bE("$set", bD(bE("arr.$[z].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n))))}
	case 7: // a placeholder that is not [a-z][a-zA-Z0-9]* → BadValue
		return bD(bE("$set", bD(bE("arr.$[E].v", int32(1))))),
			bson.A{bD(bE("E.v", bD(bE("$gt", n))))}
	case 8: // two filters with the same identifier → FailedToParse
		return bD(bE("$set", bD(bE("arr.$[e].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n)))), bD(bE("e.k", k))}
	default: // a $[<id>] in the first position of a path → BadValue
		return bD(bE("$set", bD(bE("$[e]", int32(1))))),
			bson.A{bD(bE("e", bD(bE("$gt", n))))}
	}
}

// seedArrayFilterCompare runs one generated update (with arrayFilters) against a reused, freshly
// cleared collection on both backends and asserts the full outcome and the resulting collection.
func seedArrayFilterCompare(t failer, b *backends, coll string, docs []bson.Raw, u bson.D, af bson.A, multi bool) {
	t.Helper()
	clearAndSeedColl(t, b, coll, docs)
	stmt := bD(bE("q", bD()), bE("u", u), bE("multi", multi))
	if len(af) > 0 {
		stmt = append(stmt, bE("arrayFilters", af))
	}
	updates := bson.A{stmt}
	compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, updates), runUpdate(t, b.moncko, coll, updates))
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID), logicalSpec())
}

// TestDiffUpdateArrayFilterRapid: random $[<id>] updates with array filters must agree with the oracle
// on the update outcome (matched-element semantics, plus the parse/validation error codes) and the
// resulting documents.
func TestDiffUpdateArrayFilterRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrayFilterDoc(t, i)
		}
		u, af := genArrayFilterUpdate(t)
		seedArrayFilterCompare(t, b, coll, docs, u, af, rapid.Bool().Draw(t, "multi"))
	})
}

// --- $push modifiers ($each / $position / $slice / $sort): insert the $each values at $position,
// then $sort the whole array, then $slice it (push_node.cpp). The corpus carries a scalar array
// "arr" (sometimes a non-array, to hit "must be an array") and a document array "ds" (for $sort by
// field). The generator spans the valid combinations and the parse errors. ---

func genPushModDoc(t *rapid.T, id int) bson.Raw {
	arr := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return int32(rapid.IntRange(0, 9).Draw(t, "pma"))
	}), 0, 4).Draw(t, "pmna"))
	ds := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "pmdv"))))
	}), 0, 4).Draw(t, "pmnd"))
	var arrField any = arr
	if rapid.IntRange(0, 6).Draw(t, "pmscalar") == 0 {
		arrField = int32(7) // a non-array → $push on "arr" is "must be an array"
	}
	return docWithID(id, bE("arr", arrField), bE("ds", ds))
}

func genEachInts(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return int32(rapid.IntRange(0, 9).Draw(t, "pmev"))
	}), 0, 3).Draw(t, "pmen"))
}

func genPushModUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 9).Draw(t, "pmop") {
	case 0: // bare $push (a single element, no $each)
		return bD(bE("$push", bD(bE("arr", int32(rapid.IntRange(0, 9).Draw(t, "pmbare"))))))
	case 1: // $each only
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)))))))
	case 2: // $each + $position (including negative and out-of-range)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$position", int32(rapid.IntRange(-4, 5).Draw(t, "pmpos"))))))))
	case 3: // $each + $slice (including negative and zero)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$slice", int32(rapid.IntRange(-4, 4).Draw(t, "pmsl"))))))))
	case 4: // $each + $sort (whole-element 1/-1)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$sort", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmsort")))))))
	case 5: // $each + $sort + $slice (a capped sorted array)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$sort", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmsort5")),
			bE("$slice", int32(rapid.IntRange(-4, 4).Draw(t, "pmsl5"))))))))
	case 6: // document array: $each docs + $sort by field + $slice
		each := bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
			return bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "pmdev"))))
		}), 0, 3).Draw(t, "pmden"))
		return bD(bE("$push", bD(bE("ds", bD(bE("$each", each),
			bE("$sort", bD(bE("v", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmdsort")))),
			bE("$slice", int32(rapid.IntRange(-5, 5).Draw(t, "pmdsl"))))))))
	case 7: // invalid: an unrecognized clause
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)), bE("$nope", int32(1)))))))
	case 8: // invalid: $sort value other than 1/-1
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)), bE("$sort", int32(2)))))))
	default: // invalid: $each is not an array
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", int32(5)))))))
	}
}

// TestDiffUpdatePushModRapid: random $push with $each/$position/$slice/$sort must agree with the oracle
// on the update outcome (parse errors and nModified) and the resulting documents (insert position,
// sort order, and slice trimming exact).
func TestDiffUpdatePushModRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPushModDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPushModUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- indexes (createIndexes / listIndexes / dropIndexes) differential ---

// indexCreateOutcome is the contract-relevant projection of a createIndexes reply.
type indexCreateOutcome struct {
	failed  bool
	code    int32
	before  int32
	after   int32
	created bool
	hasNote bool
}

func runCreateIndexes(t failer, c *mongo.Client, coll string, specs bson.A) indexCreateOutcome {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("createIndexes", coll), bE("indexes", specs)))
	if !ok {
		return indexCreateOutcome{failed: true, code: code}
	}
	o := indexCreateOutcome{}
	o.before, _ = res.Lookup("numIndexesBefore").Int32OK()
	o.after, _ = res.Lookup("numIndexesAfter").Int32OK()
	o.created, _ = res.Lookup("createdCollectionAutomatically").BooleanOK()
	_, err := res.LookupErr("note")
	o.hasNote = err == nil
	return o
}

func compareIndexCreate(t failer, oracle, moncko indexCreateOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("createIndexes success/failure differs: oracle=%+v moncko=%+v", oracle, moncko)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("createIndexes error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if oracle.before != moncko.before || oracle.after != moncko.after ||
		oracle.created != moncko.created || oracle.hasNote != moncko.hasNote {
		t.Errorf("createIndexes outcome differs: oracle=%+v moncko=%+v", oracle, moncko)
	}
}

// listIndexNames projects listIndexes to a name→spec map (the cursor envelope is excluded).
func listIndexNames(t failer, c *mongo.Client, coll string) (failed bool, code int32, byName map[string]bson.Raw) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("listIndexes", coll)))
	if !ok {
		return true, code, nil
	}
	cur, _ := res.Lookup("cursor").DocumentOK()
	fb, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(fb).Elements()
	byName = make(map[string]bson.Raw, len(elems))
	for _, e := range elems {
		d, _ := e.Value().DocumentOK()
		name, _ := bson.Raw(d).Lookup("name").StringValueOK()
		byName[name] = bson.Raw(d)
	}
	return false, 0, byName
}

func compareListIndexes(t failer, b *backends, coll string) {
	t.Helper()
	of, oc, om := listIndexNames(t, b.oracle, coll)
	mf, mc, mm := listIndexNames(t, b.moncko, coll)
	if of != mf {
		t.Errorf("listIndexes success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("listIndexes error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if len(om) != len(mm) {
		t.Errorf("listIndexes count differs: oracle=%d moncko=%d", len(om), len(mm))
		return
	}
	for name, od := range om {
		md, ok := mm[name]
		if !ok {
			t.Errorf("listIndexes: index %q present on oracle, absent on moncko", name)
			continue
		}
		if !docsEqualBySpec(od, md, logicalSpec()) {
			t.Errorf("listIndexes spec %q differs:\n oracle: %s\n moncko: %s", name, od.String(), md.String())
		}
	}
}

func runDropIndexes(t failer, c *mongo.Client, coll string, index any) (failed bool, code int32, nWas int32) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("dropIndexes", coll), bE("index", index)))
	if !ok {
		return true, code, 0
	}
	nWas, _ = res.Lookup("nIndexesWas").Int32OK()
	return false, 0, nWas
}

func compareDropIndexes(t failer, b *backends, coll string, index any) {
	t.Helper()
	of, oc, on := runDropIndexes(t, b.oracle, coll, index)
	mf, mc, mn := runDropIndexes(t, b.moncko, coll, index)
	if of != mf {
		t.Errorf("dropIndexes success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("dropIndexes error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if on != mn {
		t.Errorf("dropIndexes nIndexesWas differs: oracle=%d moncko=%d", on, mn)
	}
}

// idxDir formats an index direction (±1) for the standard index name.
func idxDir(d int) string { return strconv.Itoa(d) }

// idxSpec1 builds a single-field index spec {key:{f:dir}, name:"f_dir"}.
func idxSpec1(f string, dir int) bson.D {
	key := bD(bE(f, int32(dir)))
	return bD(bE("key", key), bE("name", f+"_"+idxDir(dir)))
}

// idxSpec2 builds a compound index spec over two fields.
func idxSpec2(f1 string, d1 int, f2 string, d2 int) bson.D {
	key := bD(bE(f1, int32(d1)), bE(f2, int32(d2)))
	return bD(bE("key", key), bE("name", f1+"_"+idxDir(d1)+"_"+f2+"_"+idxDir(d2)))
}

// resetIndexes drops every secondary index on coll on both backends (the bounded reset between index
// scenarios — no collection drop, so the oracle's WiredTiger file count stays flat).
func resetIndexes(t failer, b *backends, coll string) {
	t.Helper()
	runCmd(t, b.oracle, bD(bE("dropIndexes", coll), bE("index", "*")))
	runCmd(t, b.moncko, bD(bE("dropIndexes", coll), bE("index", "*")))
}

// TestDiffIndexes: createIndexes / listIndexes / dropIndexes parity over an ENUMERATED set of
// scenarios (the DDL surface is bounded, not high-count rapid — index/collection churn exhausts the
// oracle's WiredTiger files, testing.md §7). Each scenario verifies the createIndexes reply
// (numIndexesBefore/After, createdCollectionAutomatically, note), the listIndexes spec set, the
// invariance property (find results are identical with the index present — a secondary index never
// changes results), the re-create no-op note, and the dropIndexes reply. One collection is reused;
// resetIndexes clears secondary indexes between scenarios.
func TestDiffIndexes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	clearAndSeedColl(t, b, coll, []bson.Raw{idDoc(0), idDoc(1), idDoc(2)})

	scenarios := []struct {
		specs bson.A
		drop  any // name, "*", key pattern, or an array of names
	}{
		{bson.A{idxSpec1("a", 1)}, "*"},
		{bson.A{idxSpec1("a", -1)}, "a_-1"},
		{bson.A{idxSpec2("a", 1, "b", -1)}, bD(bE("a", int32(1)), bE("b", int32(-1)))}, // drop by key pattern
		{bson.A{idxSpec1("a", 1), idxSpec1("b", 1)}, "a_1"},
		{bson.A{idxSpec1("a", 1), idxSpec1("b", 1), idxSpec1("c", -1)}, bson.A{"a_1", "c_-1"}}, // drop array
		{bson.A{idxSpec1("a", 1)}, "_id_"},                                                     // cannot drop the _id index
		{bson.A{idxSpec1("a", 1)}, "no_such_1"},                                                // IndexNotFound
		{bson.A{idxSpec1("a", 1)}, bD(bE("z", int32(1)))},                                      // drop by an unknown key → IndexNotFound
	}
	for _, sc := range scenarios {
		resetIndexes(t, b, coll)
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, sc.specs), runCreateIndexes(t, b.moncko, coll, sc.specs))
		compareListIndexes(t, b, coll)
		compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID), byteExactSpec())
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, sc.specs), runCreateIndexes(t, b.moncko, coll, sc.specs)) // re-create → no-op note
		compareDropIndexes(t, b, coll, sc.drop)
		compareListIndexes(t, b, coll)
	}

	// Conflict: an existing index name with a different key → IndexKeySpecsConflict.
	resetIndexes(t, b, coll)
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "x"))}),
		runCreateIndexes(t, b.moncko, coll, bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "x"))}))
	conflict := bson.A{bD(bE("key", bD(bE("b", int32(1)))), bE("name", "x"))}
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, conflict), runCreateIndexes(t, b.moncko, coll, conflict))

	// Malformed specs: missing key, missing name, empty key, non-array indexes, empty indexes.
	resetIndexes(t, b, coll)
	bad := []bson.A{
		{bD(bE("name", "k"))},                  // missing key → FailedToParse
		{bD(bE("key", bD(bE("a", int32(1)))))}, // missing name → FailedToParse
		{bD(bE("key", bD()), bE("name", "e"))}, // empty key → CannotCreateIndex
	}
	for _, spec := range bad {
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, spec), runCreateIndexes(t, b.moncko, coll, spec))
	}

	// listIndexes / dropIndexes on a non-existent collection → NamespaceNotFound.
	missing := coll + "_missing"
	compareListIndexes(t, b, missing)
	compareDropIndexes(t, b, missing, "*")
}

// --- unique indexes differential ---

// uDoc / noUDoc / abDoc2 build small fixed corpus documents for the unique-index scenarios.
func uDoc(id int, u any) bson.Raw {
	return docWithID(id, bE("u", u))
}
func noUDoc(id int) bson.Raw {
	return docWithID(id)
}
func abDoc2(id, a, b int) bson.Raw {
	return docWithID(id, bE("a", int32(a)), bE("b", int32(b)))
}

func uniqueSpec(name string, key bson.D) bson.A {
	return bson.A{bD(bE("key", key), bE("name", name), bE("unique", true))}
}

// compareInsertBoth seeds an insert on both backends and compares the outcome.
func compareInsertBoth(t failer, b *backends, coll string, docs []bson.Raw) {
	t.Helper()
	compareInsertOutcome(t, runInsert(t, b.oracle, coll, docs, false), runInsert(t, b.moncko, coll, docs, false))
}

// TestDiffUniqueIndexes: unique-index enforcement parity (ENUMERATED, bounded DDL — index builds churn
// the oracle's WiredTiger). A unique index rejects duplicate keys on insert / update / build (code
// 11000), treats a missing field as a null key (two missing → dup) and collides values across numeric
// types (1 == 1.0). A multikey (array) field generates a key per element: documents collide when their
// element sets intersect, a within-document repeat is deduped, an empty array is undefined (distinct
// from a missing field's null), and a compound index with two array fields in one document is
// CannotIndexParallelArrays (171). listIndexes echoes unique:true.
func TestDiffUniqueIndexes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	// Materialize the collection on both so createIndexes always reports createdCollectionAutomatically=false.
	insertBoth(t, b, coll, []bson.Raw{uDoc(99, 999)})
	reset := func() {
		resetIndexes(t, b, coll)
		clearColl(t, b, coll)
	}
	single := uniqueSpec("u_1", bD(bE("u", int32(1))))

	// 1. insert with a duplicate scalar value → the duplicate is a 11000 write error.
	reset()
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))
	compareListIndexes(t, b, coll) // echoes unique:true
	compareInsertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, int32(2)), uDoc(2, int32(1))})
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID), byteExactSpec())

	// 2. cross-type collision: 1 (int) and 1.0 (double) are the same key.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, float64(1.0))})

	// 3. a missing field is indexed as null → two documents missing it collide.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{noUDoc(0), noUDoc(1)})

	// 4. building a unique index over a collection that already holds duplicates fails (11000).
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(5)), uDoc(1, int32(5))})
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))

	// 5. a compound unique index keys on the (a, b) tuple.
	reset()
	compound := uniqueSpec("a_1_b_1", bD(bE("a", int32(1)), bE("b", int32(1))))
	runCreateIndexes(t, b.oracle, coll, compound)
	runCreateIndexes(t, b.moncko, coll, compound)
	compareInsertBoth(t, b, coll, []bson.Raw{abDoc2(0, 1, 1), abDoc2(1, 1, 2), abDoc2(2, 1, 1)}) // doc2 dups doc0

	// 6. an update that would create a duplicate is rejected (11000).
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, int32(2))})
	upd := bson.A{bD(bE("q", bD(bE("_id", int32(1)))), bE("u", bD(bE("$set", bD(bE("u", int32(1)))))), bE("multi", false), bE("upsert", false))}
	compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID), byteExactSpec())

	abArr := func(id int, a, bv any) bson.Raw {
		return docWithID(id, bE("a", a), bE("bv", bv))
	}

	// 7. multikey (array) unique index: two documents collide when their element SETS intersect, but a
	// within-document repeated element does not self-conflict (its key set is deduped).
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{
		uDoc(0, bson.A{1, 2}), // {1,2}
		uDoc(1, bson.A{2, 3}), // shares 2 → 11000
		uDoc(2, bson.A{4, 5}), // disjoint → ok
		uDoc(3, bson.A{6, 6}), // within-doc repeat → key {6}, ok
		uDoc(4, int32(6)),     // scalar 6 collides with doc3's element 6 → 11000
		uDoc(5, float64(4.0)), // 4.0 collides with doc2's element 4 (cross-type) → 11000
	})

	// 8. empty array → undefined (two collide), distinct from a missing field → null.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{
		uDoc(0, bson.A{}),    // undefined
		noUDoc(1),            // null — distinct from undefined → ok
		uDoc(2, bson.A{}),    // undefined again → collides with doc0 → 11000
		uDoc(3, bson.A{nil}), // [null] → key null → collides with doc1's missing→null → 11000
	})

	// 9. compound multikey with ONE array field keys on the (element, scalar) tuples.
	reset()
	compoundAB := uniqueSpec("a_1_bv_1", bD(bE("a", int32(1)), bE("bv", int32(1))))
	runCreateIndexes(t, b.oracle, coll, compoundAB)
	runCreateIndexes(t, b.moncko, coll, compoundAB)
	compareInsertBoth(t, b, coll, []bson.Raw{
		abArr(0, bson.A{1, 2}, 9), // {(1,9),(2,9)}
		abArr(1, 2, 9),            // (2,9) → collides → 11000
		abArr(2, 2, 8),            // (2,8) → disjoint → ok
	})

	// 10. compound index with TWO array fields in one document → CannotIndexParallelArrays (171).
	reset()
	runCreateIndexes(t, b.oracle, coll, compoundAB)
	runCreateIndexes(t, b.moncko, coll, compoundAB)
	compareInsertBoth(t, b, coll, []bson.Raw{abArr(0, bson.A{1, 2}, bson.A{3, 4})})

	// 11. building a unique index over a collection whose array values share an element fails (11000).
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, bson.A{1, 2}), uDoc(1, bson.A{2, 3})})
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))

	axyDoc := func(id int, a any) bson.Raw {
		return docWithID(id, bE("a", a))
	}
	xy := func(x, y int) bson.D { return bD(bE("x", int32(x)), bE("y", int32(y))) }

	// 12. shared-prefix compound unique index {a.x:1, a.y:1} over an array of subdocuments: `a` is a
	// SINGLE shared array, so the keys are CORRELATED (a.x and a.y paired per element), NOT a cartesian
	// product, and the index is NOT "parallel arrays" — createIndexes succeeds. doc1's (1,4) is disjoint
	// from doc0's {(1,2),(3,4)} (a cartesian-product bug would wrongly collide it on (1,4)); doc2's (3,4)
	// collides.
	reset()
	axy := uniqueSpec("a.x_1_a.y_1", bD(bE("a.x", int32(1)), bE("a.y", int32(1))))
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, axy), runCreateIndexes(t, b.moncko, coll, axy))
	compareInsertBoth(t, b, coll, []bson.Raw{
		axyDoc(0, bson.A{xy(1, 2), xy(3, 4)}), // {(1,2),(3,4)}
		axyDoc(1, bson.A{xy(1, 4)}),           // (1,4) disjoint under correlation → ok
		axyDoc(2, bson.A{xy(3, 4)}),           // (3,4) → collides with doc0 → 11000
	})

	// 13. {a.x:1, a.y:1} where `a` is an OBJECT whose members x and y are themselves arrays → a.x and a.y
	// are DISTINCT arrays → parallel arrays (171), unlike case 12's single shared array.
	reset()
	runCreateIndexes(t, b.oracle, coll, axy)
	runCreateIndexes(t, b.moncko, coll, axy)
	objAB := func(id int) bson.Raw {
		return docWithID(id, bE("a", bD(bE("x", bson.A{1, 2}), bE("y", bson.A{3, 4}))))
	}
	compareInsertBoth(t, b, coll, []bson.Raw{objAB(0)})
}

// TestDiffHint: an index `hint` is validated against the collection's indexes — a hint that resolves to
// no existing index is BadValue (a command error for find/count/aggregate/findAndModify, a per-statement
// write error for update/delete), matching mongod — and is otherwise ignored (it never changes which
// documents match). Covers the resolution rules (index name, key pattern, {$natural:1}, _id by name and
// key, bad name, bad pattern) via find, both error placements (find vs update/delete), and a wiring
// check on count/aggregate/findAndModify/delete. A leading sort makes any result order deterministic
// (mongod returns index order for a hinted unsorted query; moncko returns insertion order — both
// unspecified, so the sort pins it).
func TestDiffHint(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mkdoc := func(id, a int) bson.Raw {
		return docWithID(id, bE("a", int32(a)))
	}
	idx := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_1"))}
	setup := func() {
		resetIndexes(t, b, coll)
		clearColl(t, b, coll)
		runCreateIndexes(t, b.oracle, coll, idx)
		runCreateIndexes(t, b.moncko, coll, idx)
		insertBoth(t, b, coll, []bson.Raw{mkdoc(0, 5), mkdoc(1, 7), mkdoc(2, 5)})
	}
	valid := []any{"a_1", bD(bE("a", int32(1))), bD(bE("$natural", int32(1))), "_id_", bD(bE("_id", int32(1)))}
	invalid := []any{"nope", bD(bE("b", int32(1)))}

	// find — full resolution-rule coverage + the command-error placement.
	setup()
	for _, h := range append(append([]any{}, valid...), invalid...) {
		opt := options.Find().SetSort(bD(bE("_id", int32(1)))).SetHint(h)
		compareResults(t, runFind(t, b.oracle, coll, bD(), opt), runFind(t, b.moncko, coll, bD(), opt), byteExactSpec())
	}

	// update / delete — the per-statement write-error placement (one valid, one bad hint each).
	for _, h := range []any{"a_1", "nope"} {
		setup()
		upd := bson.A{bD(bE("q", bD()), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("multi", true), bE("hint", h))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
		setup()
		del := bson.A{bD(bE("q", bD()), bE("limit", int32(0)), bE("hint", h))}
		compareDeleteOutcome(t, runDelete(t, b.oracle, coll, del, true), runDelete(t, b.moncko, coll, del, true))
	}

	// count / aggregate / findAndModify — the command-error placement (wiring check).
	cmpCode := func(tag string, cmd bson.D) {
		_, oc, ook := runCmd(t, b.oracle, cmd)
		_, mc, mok := runCmd(t, b.moncko, cmd)
		if ook != mok || oc != mc {
			t.Errorf("%s: oracle ok=%v code=%d moncko ok=%v code=%d", tag, ook, oc, mok, mc)
		}
	}
	for _, h := range []any{"a_1", "nope"} {
		setup()
		cmpCode("count hint", bD(bE("count", coll), bE("query", bD()), bE("hint", h)))
		agg := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD()), bE("hint", h))
		compareResults(t, runAggregate(t, b.oracle, agg), runAggregate(t, b.moncko, agg), byteExactSpec())
		cmpCode("findAndModify hint", bD(bE("findAndModify", coll), bE("query", bD()), bE("sort", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("hint", h)))
	}
}

// --- find projection differential ---

// genFindProjSpec builds a find projection. Unlike $project, an empty {} is a valid no-op for find, so
// it is generated as a value (not an error). The shared projection parser still rejects mixing
// (31253/31254), path collisions (31250/31249), and a computed field in an exclusion (31310), which
// this exercises. Find-only $slice/$elemMatch/positional are NOT generated (not yet supported).
func genFindProjSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 8).Draw(t, "fpkind") {
	case 0:
		return bson.D{} // empty projection — a valid no-op for find
	case 1:
		return bD(bE("a", int32(1)), bE("b", int32(0))) // 31254 exclusion in inclusion
	case 2:
		return bD(bE("a", int32(1)), bE("a.b", int32(1))) // 31250 path collision
	case 3:
		return bD(bE("a", int32(0)), bE("b", "$c")) // 31310 computed in exclusion
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "fincl") {
		for _, f := range []string{"a", "b", "c"} {
			switch rapid.IntRange(0, 3).Draw(t, "fim_"+f) {
			case 1:
				spec = append(spec, bE(f, int32(1)))
			case 2:
				spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "fis_"+f), int32(1)))
			case 3:
				spec = append(spec, bE(f, genExpr(t, 2, nil)))
			}
		}
	} else {
		for _, f := range []string{"a", "b", "c"} {
			switch rapid.IntRange(0, 2).Draw(t, "fem_"+f) {
			case 1:
				spec = append(spec, bE(f, int32(0)))
			case 2:
				spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "fes_"+f), int32(0)))
			}
		}
	}
	switch rapid.IntRange(0, 2).Draw(t, "fidmode") {
	case 1:
		spec = append(spec, bE("_id", int32(0)))
	case 2:
		spec = append(spec, bE("_id", int32(1)))
	}
	return spec
}

// TestDiffFindProjectionRapid: find with a random projection over a random corpus must produce the same
// documents on moncko and the oracle (value-exact, field-order-insensitive; a leading sort by _id
// makes the result order deterministic even when the projection drops _id), and an invalid projection
// must fail with the same parse-error code.
func TestDiffFindProjectionRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		opts := options.Find().SetProjection(genFindProjSpec(t)).SetSort(bson.D{{Key: "_id", Value: 1}})
		compareResults(t, runFind(t, b.oracle, coll, bD(), opts), runFind(t, b.moncko, coll, bD(), opts), logicalSpec())
	})
}

func TestDiffFindProjectionMetaTypeRules(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearAndSeedColl(t, b, coll, []bson.Raw{docWithID(1, bE("a", int32(1)), bE("b", "x"), bE("m", "stored"))})

	cases := []struct {
		name string
		proj bson.D
	}{
		{"meta-only", bD(bE("m", bD(bE("$meta", "randVal"))))},
		{"meta-id-excluded", bD(bE("_id", int32(0)), bE("m", bD(bE("$meta", "randVal"))))},
		{"meta-id-included", bD(bE("_id", int32(1)), bE("m", bD(bE("$meta", "randVal"))))},
		{"exclusion-with-meta", bD(bE("a", int32(0)), bE("m", bD(bE("$meta", "randVal"))))},
		{"inclusion-with-meta", bD(bE("a", int32(1)), bE("m", bD(bE("$meta", "randVal"))))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			opts := options.Find().SetProjection(c.proj).SetSort(bson.D{{Key: "_id", Value: 1}})
			compareResults(t, runFind(t, b.oracle, coll, bD(), opts), runFind(t, b.moncko, coll, bD(), opts), logicalSpec())
		})
	}
}

// --- $group $addToSet / $mergeObjects differential ---

// genGSMDoc builds {_id, g, v, d}: g is the group key, v a scalar for $addToSet, and d a document
// (for $mergeObjects), null/missing (skipped), or — rarely — a scalar (a 40400 error).
func genGSMDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "gsmg"))))
	d.Set("v", genGroupScalar(t))
	switch rapid.IntRange(0, 5).Draw(t, "dkind") {
	case 0:
		// d missing
	case 1:
		d.Set("d", value.Null{})
	case 2, 3, 4:
		sub := value.NewDocument()
		sub.Set(rapid.SampledFrom([]string{"p", "q"}).Draw(t, "dk1"), genGroupScalar(t))
		sub.Set(rapid.SampledFrom([]string{"r", "s"}).Draw(t, "dk2"), genGroupScalar(t))
		d.Set("d", sub)
	default:
		d.Set("d", genGroupScalar(t)) // a non-object → $mergeObjects 40400
	}
	return mustRawDoc(d)
}

// compareGroupSet runs an aggregate on both backends and compares one accumulator field as a SET per
// output document (keyed by _id — the $group key, or the per-document _id for a window $addToSet): the
// array is sorted by the canonical value order and compared value-wise, so mongod's unspecified
// $addToSet order does not manufacture a divergence.
func compareGroupSet(t *rapid.T, b *backends, cmd bson.D, field string) {
	t.Helper()
	run := func(c *mongo.Client) (bool, int32, map[string][]value.Value) {
		res := runAggregate(t, c, cmd)
		if res.failed {
			return true, res.code, nil
		}
		m := make(map[string][]value.Value, len(res.docs))
		for _, doc := range res.docs {
			arr, _ := doc.Lookup(field).ArrayOK()
			elems, _ := bson.Raw(arr).Elements()
			vals := make([]value.Value, 0, len(elems))
			for _, e := range elems {
				v, _ := value.Decode(e.Value())
				vals = append(vals, v)
			}
			slices.SortFunc(vals, func(x, y value.Value) int { return value.Compare(x, y) })
			m[doc.Lookup("_id").String()] = vals
		}
		return false, 0, m
	}
	of, oc, om := run(b.oracle)
	mf, mc, mm := run(b.moncko)
	if of != mf {
		t.Errorf("$addToSet success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("$addToSet error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if len(om) != len(mm) {
		t.Errorf("$addToSet group count differs: oracle=%d moncko=%d", len(om), len(mm))
		return
	}
	for id, ov := range om {
		mv := mm[id]
		if len(ov) != len(mv) {
			t.Errorf("$addToSet set size for _id=%s differs: oracle=%d moncko=%d", id, len(ov), len(mv))
			continue
		}
		for i := range ov {
			if value.Compare(ov[i], mv[i]) != 0 {
				t.Errorf("$addToSet element %d for _id=%s differs", i, id)
				break
			}
		}
	}
}

// TestDiffGroupSetMergeRapid: $addToSet (set-valued, compared order-insensitively by value) and
// $mergeObjects (a merged document; later fields win, a missing field is skipped, a non-object input
// is 40400) must agree with the oracle. A leading $sort by _id fixes the merge order.
func TestDiffGroupSetMergeRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := bD(bE("$sort", bD(bE("_id", 1))))
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genGSMDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		setCmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{byID, bD(bE("$group", bD(bE("_id", "$g"), bE("st", bD(bE("$addToSet", "$v"))))))}), bE("cursor", bD()))
		compareGroupSet(t, b, setCmd, "st")
		mergeCmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{byID, bD(bE("$group", bD(bE("_id", "$g"), bE("mo", bD(bE("$mergeObjects", "$d")))))), byID}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, mergeCmd), runAggregate(t, b.moncko, mergeCmd), logicalSpec())
	})
}

// --- $currentDate update operator ---

// fDoc builds {_id, f?} for the $currentDate scenarios.
func fDoc(id int, f any) bson.Raw {
	d := bD(bE("_id", int32(id)))
	if f != nil {
		d = append(d, bE("f", f))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return raw
}

// compareFieldType checks that field f has the wanted BSON type on every document of both backends —
// the contract-relevant projection for $currentDate, whose value (NOW) is non-deterministic and so is
// not value-compared (testing.md §5 shape rule).
func compareFieldType(t *testing.T, b *backends, coll, field string, want bson.Type) {
	t.Helper()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	of := runFind(t, b.oracle, coll, bD(), byID)
	mf := runFind(t, b.moncko, coll, bD(), byID)
	if len(of.docs) != len(mf.docs) {
		t.Errorf("doc count differs: oracle=%d moncko=%d", len(of.docs), len(mf.docs))
		return
	}
	for i := range of.docs {
		ot := of.docs[i].Lookup(field).Type
		mt := mf.docs[i].Lookup(field).Type
		if ot != want || mt != want {
			t.Errorf("doc %d field %q type: oracle=%v moncko=%v want=%v", i, field, ot, mt, want)
		}
	}
}

// TestDiffCurrentDate: $currentDate sets a field to the current Date or Timestamp. The value is
// non-deterministic, so the differential checks the update outcome (n/nModified — every matched doc is
// modified) and the resulting field TYPE on both backends; an invalid $currentDate spec is a BadValue
// write error on both.
func TestDiffCurrentDate(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seed := []bson.Raw{fDoc(0, nil), fDoc(1, int32(5)), fDoc(2, "x")}

	valid := []struct {
		spec bson.D
		want bson.Type
	}{
		{bD(bE("$currentDate", bD(bE("f", true)))), bson.TypeDateTime},
		{bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "date")))))), bson.TypeDateTime},
		{bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "timestamp")))))), bson.TypeTimestamp},
	}
	for _, c := range valid {
		clearAndSeedColl(t, b, coll, seed)
		upd := bson.A{bD(bE("q", bD()), bE("u", c.spec), bE("multi", true))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
		compareFieldType(t, b, coll, "f", c.want)
	}

	for _, bad := range []bson.D{
		bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "bogus")))))), // bad $type value
		bD(bE("$currentDate", bD(bE("f", bD(bE("nope", int32(1))))))), // unrecognized option
		bD(bE("$currentDate", bD(bE("f", int32(5))))),                 // non-bool/object value
	} {
		clearAndSeedColl(t, b, coll, seed)
		upd := bson.A{bD(bE("q", bD()), bE("u", bad), bE("multi", true))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
	}
}

// genDateFieldV draws a corpus field for the date extractors: a Datetime spanning the FULL int64
// millis range (the UTC calendar core is byte-faithful with timelib everywhere — probe-verified, no
// curation needed), a Timestamp / ObjectID (both coerceToDate), a non-date scalar/array (→ 16006),
// or null. Missing is modelled by the caller occasionally omitting the field.
func genDateFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "dfv") {
	case 0, 1, 2, 3:
		return value.Datetime(rapid.Int64().Draw(t, "dtm"))
	case 4:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "ts.t"), I: rapid.Uint32().Draw(t, "ts.i")}
	case 5:
		return genOID(t)
	case 6:
		return value.Int32(rapid.Int32().Draw(t, "dfi"))
	case 7:
		return value.Str(genStr(t, "dfs"))
	case 8:
		return value.Null{}
	default:
		return value.Double(genFloat(t))
	}
}

// genDateArg wraps an operand path in one of the no-timezone argument shapes the extractors accept
// (DateExpressionAcceptingTimeZone::parse): a bare expression, a single-element array, a {date}
// object, or an embedded operator object ({$add: [<date>, 0]}) treated as the date — plus the three
// parse-error shapes (unknown option 40535, missing date 40539, array arity 40536). A timezone is
// never generated: this chunk is UTC-only and loud-fails a specified zone (the next chunk lifts it).
func genDateArg(t *rapid.T, operand string) any {
	switch rapid.IntRange(0, 7).Draw(t, "dshape") {
	case 0, 1:
		return operand
	case 2:
		return bson.A{operand}
	case 3:
		return bD(bE("date", operand))
	case 4:
		return bD(bE("$add", bson.A{operand, int32(0)}))
	case 5:
		return bD(bE("date", operand), bE("bogus", int32(1))) // 40535
	case 6:
		return bD(bE("timezone", "UTC")) // 40539 (no 'date'; a parse error before any tz resolution)
	default:
		return bson.A{operand, operand} // 40536
	}
}

// TestDiffDateExtractorsRapid: the UTC date component extractors ($year/$month/$dayOfMonth/$hour/
// $minute/$second/$millisecond/$dayOfWeek/$dayOfYear/$week/$isoDayOfWeek/$isoWeek/$isoWeekYear) over
// a corpus of Date/Timestamp/ObjectID/non-date/null fields must agree with the oracle byte-for-byte —
// the component value (NumberInt, except $isoWeekYear's NumberLong), nullish → null, the 16006
// coercion error for a non-date, and the 40535/40539/40536 parse errors across all argument shapes.
func TestDiffDateExtractorsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	ops := []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
		"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present (so missing is exercised)
					d.Set(f, genDateFieldV(t))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom(ops).Draw(t, "dop")
		operand := rapid.SampledFrom([]string{"$a", "$b", "$c", "$nope", "$$ROOT"}).Draw(t, "doperand")
		expr := bD(bE(op, genDateArg(t, operand)))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// dateTZGood is the curated, oracle-verified set of timezone identifiers (UTC/GMT aliases, the legacy
// abbreviation zones, IANA region zones across all continents incl. half-/45-min and 30-min-DST zones,
// Etc/GMT±N with POSIX sign, and UTC-offset specs incl. the unusual ±HHMM minute-overflow and a huge
// offset) that Go's time package and mongod's timelib resolve identically inside the curated date
// envelope (docs/issues/date-tz-snapshot.md). dateTZBad is identifiers both reject with 40485.
var dateTZGood = []string{
	"UTC", "GMT", "Etc/UTC", "Zulu", "Universal", "Etc/GMT+5", "Etc/GMT-5", "Etc/GMT+12",
	"US/Eastern", "US/Pacific", "GB", "EST", "CET", "MET", "PRC", "Japan",
	"America/New_York", "America/Los_Angeles", "America/Sao_Paulo", "America/Argentina/Buenos_Aires",
	"America/St_Johns", "America/Ciudad_Juarez", "America/Nuuk",
	"Europe/London", "Europe/Paris", "Europe/Moscow", "Europe/Kyiv", "Europe/Lisbon",
	"Asia/Kolkata", "Asia/Kathmandu", "Asia/Tokyo", "Asia/Shanghai", "Asia/Tehran",
	"Australia/Sydney", "Australia/Lord_Howe", "Pacific/Chatham", "Pacific/Kiritimati", "Antarctica/Troll",
	"+05", "+0530", "+05:30", "-08", "-0800", "-08:00", "+14", "-12", "+0560", "+99:99", "+00",
}
var dateTZBad = []string{"America/Bogus", "Foo/Bar", "+5", "+5:30", "05:30", "GMT+5", "Z", "", "Local", "utc"}

// dateTZ1990 / dateTZ2200 bound the curated date window for named-zone tz tests (millis).
const (
	dateTZ1990 = int64(631152000000)
	dateTZ2200 = int64(7258118400000)
)

// genDateTZFieldV draws the doc 'tz' field for the dynamic ($tz) timezone path: a good id, a bad id
// (40485 at eval), a non-string (40533 at eval), null (→ null), or missing (→ null).
func genDateTZFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "tzfv") {
	case 0, 1, 2, 3:
		return value.Str(rapid.SampledFrom(dateTZGood).Draw(t, "tzfg"))
	case 4:
		return value.Str(rapid.SampledFrom(dateTZBad).Draw(t, "tzfb"))
	case 5:
		return value.Int32(42)
	case 6:
		return value.Null{}
	default:
		return value.Missing{}
	}
}

// genDateTZArg draws the timezone operand for the {date, timezone} form: an inline constant (a good
// or bad id — resolved at parse, so a bad constant errors 40485/40533 at optimize like mongod — a
// non-string 40533, or null → null), or the dynamic field path "$tz".
func genDateTZArg(t *rapid.T) any {
	switch rapid.IntRange(0, 9).Draw(t, "tzarg") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom(dateTZGood).Draw(t, "tzag")
	case 4, 5:
		return "$tz"
	case 6:
		return rapid.SampledFrom(dateTZBad).Draw(t, "tzab")
	case 7:
		return int32(42)
	case 8:
		return nil
	default:
		return "$tz"
	}
}

// TestDiffDateTZRapid: the date component extractors with a {date, timezone} argument over fixed-offset
// and IANA-named zones must agree with the oracle byte-for-byte — the component value, a nullish
// timezone → null, the 40533 non-string-timezone error, and the 40485 unrecognized-zone error (at
// parse for a constant zone, per-document for a dynamic $tz). Dates are curated to [1990, 2200] and
// zones to the oracle-verified common set, the agreed-faithful envelope (docs/issues/date-tz-snapshot.md);
// UTC and the full int64 date range are covered by TestDiffDateExtractorsRapid.
func TestDiffDateTZRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	ops := []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
		"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			switch rapid.IntRange(0, 9).Draw(t, "dkind") {
			case 0:
				d.Set("d", value.Null{}) // nullish date → null regardless of tz (exercises the short-circuit)
			case 1:
				// missing date → null (leave 'd' unset)
			default:
				d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "dt")))
			}
			if v := genDateTZFieldV(t); !value.IsMissing(v) {
				d.Set("tz", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom(ops).Draw(t, "dop")
		expr := bD(bE(op, bD(bE("date", "$d"), bE("timezone", genDateTZArg(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genDatePartsDateV draws the corpus 'd' field for $dateToParts: a modern-range Date (so a named tz is
// byte-exact — docs/issues/date-tz-snapshot.md), a modern Timestamp / ObjectID (both coerceToDate at a
// post-1990 instant), a non-date scalar (→ 16006), or null. Missing is the caller omitting the field.
func genDatePartsDateV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "dpv") {
	case 0, 1, 2, 3:
		return value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "dpdt"))
	case 4:
		return value.Timestamp{T: uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, "dpts")), I: rapid.Uint32().Draw(t, "dpi")}
	case 5:
		secs := uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, "dpoid"))
		var o value.ObjectID
		o[0], o[1], o[2], o[3] = byte(secs>>24), byte(secs>>16), byte(secs>>8), byte(secs)
		return o
	case 6:
		return value.Int32(rapid.Int32().Draw(t, "dpint"))
	case 7:
		return value.Null{}
	default:
		return value.Str(genStr(t, "dps"))
	}
}

// genIso8601Arg draws the iso8601 operand for $dateToParts: a constant bool, a constant null (→ null),
// a constant non-bool (40521), or the dynamic field path "$flag".
func genIso8601Arg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "isoarg") {
	case 0, 1:
		return rapid.Bool().Draw(t, "isob")
	case 2:
		return "$flag"
	case 3:
		return nil
	default:
		return int32(5)
	}
}

// TestDiffDateToPartsRapid: $dateToParts decomposition over Date/Timestamp/ObjectID/non-date/null
// inputs, with constant/dynamic named-or-offset timezones and the iso8601 flag (constant/dynamic/
// nullish/non-bool), must agree with the oracle byte-for-byte — the {year,month,…} or
// {isoWeekYear,isoWeek,…} document (all NumberInt), nullish → null, 16006 coercion, 40517 non-string
// timezone, 40485 bad zone, 40521 non-bool iso8601, and the 40520/40522/40524 parse errors. Dates are
// modern-range so named zones are byte-exact (docs/issues/date-tz-snapshot.md).
func TestDiffDateToPartsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if rapid.IntRange(0, 5).Draw(t, "p_d") != 0 {
				d.Set("d", genDatePartsDateV(t))
			}
			if v := genDateTZFieldV(t); !value.IsMissing(v) {
				d.Set("tz", v)
			}
			switch rapid.IntRange(0, 4).Draw(t, "p_flag") {
			case 0:
				d.Set("flag", value.Bool(rapid.Bool().Draw(t, "fb")))
			case 1:
				d.Set("flag", value.Null{})
			case 2:
				d.Set("flag", value.Int32(7))
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// Build the argument: a valid {date, [timezone], [iso8601]} object, or a parse-error form.
		var arg any
		switch rapid.IntRange(0, 9).Draw(t, "shape") {
		case 0:
			arg = "notanobject" // 40524
		case 1:
			arg = bD(bE("timezone", "UTC")) // 40522 missing date
		case 2:
			arg = bD(bE("date", "$d"), bE("bogus", int32(1))) // 40520
		default:
			fields := bson.D{bE("date", rapid.SampledFrom([]string{"$d", "$nope", "$$ROOT"}).Draw(t, "dop"))}
			if rapid.Bool().Draw(t, "havetz") {
				fields = append(fields, bE("timezone", genDateTZArg(t)))
			}
			if rapid.Bool().Draw(t, "haveiso") {
				fields = append(fields, bE("iso8601", genIso8601Arg(t)))
			}
			arg = fields
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$dateToParts", arg)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// dfpOffsetZones is the DST-free timezone set for $dateFromParts (UTC/fixed offsets have no transitions,
// so the wall-clock→instant map is total at any year — letting this test cover the full [1,9999] year
// range without touching named-zone snapshot divergence, docs/issues/date-tz-snapshot.md), plus bad/non-
// string cases. Named DST zones (with their wall→instant gap/overlap resolution) are covered by
// TestDiffDateFromPartsTZRapid.
var dfpOffsetZones = []any{"UTC", "+05:30", "-08:00", "+00", "-0930", "+14", nil, int32(5), "Bogus/Zone", "$tz"}

// genDatePartV draws a value for a $dateFromParts component: an int32/int64 in a rollover-friendly
// range, an integral or fractional double, a value outside the int16 bound, null, or a non-numeric.
func genDatePartV(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 9).Draw(t, label) {
	case 0, 1, 2, 3:
		return int32(rapid.IntRange(-5, 60).Draw(t, label+"i"))
	case 4:
		return int64(rapid.IntRange(-100, 2030).Draw(t, label+"l"))
	case 5:
		return float64(rapid.IntRange(-5, 60).Draw(t, label+"d")) // integral double
	case 6:
		return rapid.SampledFrom([]any{2.5, -1.5}).Draw(t, label+"f") // fractional → 40515
	case 7:
		return rapid.SampledFrom([]any{int32(40000), int32(-40000)}).Draw(t, label+"oob") // → 31034 (if bounded)
	case 8:
		return nil // → null
	default:
		return "x" // → 40515
	}
}

// TestDiffDateFromPartsRapid: $dateFromParts construction — natural {year,month,day,…} and ISO
// {isoWeekYear,isoWeek,isoDayOfWeek,…}, with component rollover, the int16 part bounds (31034), the
// [1,9999] year bounds (40523/31095), non-integral parts (40515), the natural/ISO mixing errors
// (40489/40525/40516), nullish propagation, and a UTC/offset timezone (40517 non-string / 40485 bad)
// — must agree with the oracle byte-for-byte. Timezones are DST-free here so the full [1,9999] year
// range is exercised; named DST zones are covered by TestDiffDateFromPartsTZRapid.
func TestDiffDateFromPartsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	// A small corpus carries the dynamic "$tz" field; the parts are inline constants.
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		switch rapid.IntRange(0, 3).Draw(t, "tzf") {
		case 0:
			d.Set("tz", value.Str(rapid.SampledFrom([]string{"UTC", "+05:30", "-08:00", "Bogus/Z"}).Draw(t, "tzfs")))
		case 1:
			d.Set("tz", value.Null{})
		case 2:
			d.Set("tz", value.Int32(5))
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		fields := bson.D{}
		iso := rapid.Bool().Draw(t, "iso")
		if iso {
			fields = append(fields, bE("isoWeekYear", rapid.SampledFrom([]any{int32(1), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "iwy")))
			if rapid.Bool().Draw(t, "hiw") {
				fields = append(fields, bE("isoWeek", genDatePartV(t, "iw")))
			}
			if rapid.Bool().Draw(t, "hidw") {
				fields = append(fields, bE("isoDayOfWeek", genDatePartV(t, "idw")))
			}
		} else {
			fields = append(fields, bE("year", rapid.SampledFrom([]any{int32(1), int32(1990), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "yr")))
			if rapid.Bool().Draw(t, "hmo") {
				fields = append(fields, bE("month", genDatePartV(t, "mo")))
			}
			if rapid.Bool().Draw(t, "hd") {
				fields = append(fields, bE("day", genDatePartV(t, "dy")))
			}
		}
		for _, tc := range []struct {
			key  string
			have string
		}{{"hour", "hh"}, {"minute", "mi"}, {"second", "se"}, {"millisecond", "ms"}} {
			if rapid.Bool().Draw(t, tc.have) {
				fields = append(fields, bE(tc.key, genDatePartV(t, tc.have+"v")))
			}
		}
		if rapid.Bool().Draw(t, "htz") {
			fields = append(fields, bE("timezone", rapid.SampledFrom(dfpOffsetZones).Draw(t, "tzc")))
		}
		// Occasionally inject a mixing/unknown error.
		switch rapid.IntRange(0, 8).Draw(t, "err") {
		case 0:
			if iso {
				fields = append(fields, bE("month", int32(5))) // ISO + month → 40525
			} else {
				fields = append(fields, bE("isoWeek", int32(5))) // natural + isoWeek → 40489
			}
		case 1:
			fields = append(fields, bE("bogus", int32(1))) // 40518
		}

		expr := bD(bE("$dateFromParts", fields))
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// dfpDstZones are named DST zones (both hemispheres, half-hour and 30-min-DST and southern zones)
// exercised by $dateFromParts construction at modern dates, where moncko's wallToInstant port of
// timelib's do_adjust_timezone must match the oracle even for ambiguous wall times (DST gaps/overlaps).
var dfpDstZones = []string{
	"America/New_York", "America/Los_Angeles", "America/Chicago", "America/Denver", "America/St_Johns",
	"America/Sao_Paulo", "America/Santiago", "Europe/London", "Europe/Paris", "Europe/Berlin", "Europe/Dublin",
	"Australia/Sydney", "Australia/Lord_Howe", "Australia/Adelaide", "Pacific/Auckland", "Pacific/Chatham",
	"Asia/Tehran", "Africa/Cairo",
}

// TestDiffDateFromPartsTZRapid: $dateFromParts construction in a curated named DST zone/date envelope
// (docs/issues/date-tz-snapshot.md) must match the oracle byte-for-byte, including wall times that fall
// in a spring-forward gap or fall-back overlap (where moncko's wallToInstant replicates timelib's
// sign-asymmetric DST resolution). Months are biased toward the transition months and hours toward 0–3 so
// gaps/overlaps are hit often.
func TestDiffDateFromPartsTZRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	insertBoth(t, b, coll, []bson.Raw{idDoc(0)})
	rapid.Check(t, func(t *rapid.T) {
		z := rapid.SampledFrom(dfpDstZones).Draw(t, "z")
		mo := rapid.SampledFrom([]int{1, 3, 3, 4, 4, 6, 9, 10, 10, 11, 11, 12}).Draw(t, "mo") // transition months weighted
		hr := rapid.SampledFrom([]int{0, 1, 2, 2, 3, 12, 23}).Draw(t, "hr")                   // gap/overlap hours weighted
		var fields bson.D
		if rapid.Bool().Draw(t, "iso") {
			fields = bson.D{
				bE("isoWeekYear", rapid.IntRange(1990, 2200).Draw(t, "iwy")),
				bE("isoWeek", rapid.IntRange(1, 53).Draw(t, "iw")),
				bE("isoDayOfWeek", rapid.IntRange(1, 7).Draw(t, "idw")),
				bE("hour", hr), bE("minute", rapid.SampledFrom([]int{0, 15, 30, 45}).Draw(t, "mi")),
				bE("timezone", z),
			}
		} else {
			fields = bson.D{
				bE("year", rapid.IntRange(1990, 2200).Draw(t, "yr")),
				bE("month", mo),
				bE("day", rapid.IntRange(1, 31).Draw(t, "day")),
				bE("hour", hr), bE("minute", rapid.SampledFrom([]int{0, 15, 30, 45}).Draw(t, "mi")),
				bE("second", rapid.IntRange(0, 59).Draw(t, "se")),
				bE("timezone", z),
			}
		}
		pipeline := bson.A{bD(bE("$project", bD(bE("r", bD(bE("$dateFromParts", fields))))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// dateMathZones / dateMathUnits / dateMathSOW drive the date-arithmetic differential. Named zones are
// paired only with the curated modern zone/date envelope (docs/issues/date-tz-snapshot.md); wall→instant
// in DST gaps is handled by wallToInstant.
var dateMathZones = []any{"UTC", "America/New_York", "Europe/Paris", "Australia/Sydney", "Australia/Lord_Howe",
	"Asia/Kolkata", "+05:30", "-08:00", "+00", nil, int32(5), "Bogus/Z", "$tz"}

// dateMathSafeZones is the DST-free timezone set for the result-producing ops ($dateAdd/$dateSubtract/
// $dateTrunc): a large amount or binSize can move the result outside the curated named-zone envelope
// (docs/issues/date-tz-snapshot.md). Offsets have no transitions, so they are exact at any instant.
// Named-zone wall→instant (dateAdd/dateTrunc) is verified by the wallToInstant tests; the dateDiff offset
// correction keeps named zones in the curated input envelope.
var dateMathSafeZones = []any{nil, "UTC", "+05:30", "-08:00", "+00", "-0930", int32(5), "Bogus/Z"}
var dateMathUnits = []any{"year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond",
	"fortnight", nil, int32(7)}
var dateMathSOW = []any{"monday", "sunday", "wednesday", "sat", "funday", nil}

// genDateMathDate draws a date operand: a modern Date, a Timestamp/ObjectID (coercible), a non-date
// (→ type error), null, or the dynamic field path "$d".
func genDateMathDate(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0, 1, 2, 3:
		return bson.DateTime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, label+"dt"))
	case 4:
		return "$d"
	case 5:
		return nil
	case 6:
		return int32(5) // non-date → coercion error
	default:
		return bson.Timestamp{T: uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, label+"ts")), I: 1}
	}
}

// genDateAmount draws an 'amount' for $dateAdd/$dateSubtract: a small int, a constant null, a
// non-integral double, or a field path.
func genDateAmount(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "amt") {
	case 0, 1, 2, 3:
		return rapid.IntRange(-4000, 4000).Draw(t, "amti")
	case 4:
		return nil
	case 5:
		return 1.5 // non-integral → 5166405
	default:
		return "$amt"
	}
}

// TestDiffDateMathRapid: $dateAdd / $dateSubtract / $dateDiff / $dateTrunc over modern dates and the
// curated zone set must agree with the oracle byte-for-byte — the computed date/diff (a NumberLong for
// $dateDiff, a Date for the others), nullish propagation, and the parse/eval error codes (unknown unit
// FailedToParse, non-string unit 5439013, bad startOfWeek 5439015/5439016, non-string/bad timezone
// 40517/40485, non-date 5166403/5166307/5439012, non-integer amount 5166405, binSize 5439017/5439018,
// and the per-operator parse errors). DST gaps/overlaps and last-day-of-month are exercised via the
// modern-date range; offsets and UTC are exact at any date.
func TestDiffDateMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "docd")))
		d.Set("amt", value.Int64(rapid.Int64Range(-4000, 4000).Draw(t, "docamt")))
		if v := genDateTZFieldV(t); !value.IsMissing(v) {
			d.Set("tz", v)
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		var expr bson.D
		switch rapid.IntRange(0, 3).Draw(t, "op") {
		case 0, 1:
			op := "$dateAdd"
			if rapid.Bool().Draw(t, "sub") {
				op = "$dateSubtract"
			}
			args := bson.D{
				bE("startDate", genDateMathDate(t, "sd")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
				bE("amount", genDateAmount(t)),
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
			}
			if rapid.IntRange(0, 9).Draw(t, "drop") == 0 { // occasionally drop a required arg / add unknown
				args = args[:rapid.IntRange(0, len(args)).Draw(t, "n")]
			}
			expr = bD(bE(op, args))
		case 2:
			args := bson.D{
				bE("startDate", genDateMathDate(t, "sd")),
				bE("endDate", genDateMathDate(t, "ed")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathZones).Draw(t, "tz")))
			}
			if rapid.Bool().Draw(t, "hsow") {
				args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
			}
			expr = bD(bE("$dateDiff", args))
		default:
			args := bson.D{
				bE("date", genDateMathDate(t, "dd")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
			}
			if rapid.Bool().Draw(t, "hbin") {
				args = append(args, bE("binSize", rapid.SampledFrom([]any{int32(1), int32(5), int32(0), int32(-3), int64(15), 2.5, nil, "$amt"}).Draw(t, "bin")))
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
			}
			if rapid.Bool().Draw(t, "hsow") {
				args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
			}
			expr = bD(bE("$dateTrunc", args))
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// TestDiffDateConstNullFold pins the date operators' optimize-time constant-nullish handling, which
// differs by operator: a constant-null timezone folds $dateToParts/$dateFromParts/$dateAdd/$dateDiff/
// $dateTrunc to null (the isNullOrConstant→const-null branch), pre-empting later validations and even a
// non-coercible dynamic date — but the component extractors do NOT fold (they still coerce the date,
// erroring 16006). A constant-null unit/startOfWeek likewise folds the arithmetic ops to null. These
// combos (a constant-nullish arg with a dynamic/bad sibling) are not produced by the rapid generators.
func TestDiffDateConstNullFold(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mk := func(d bson.D) bson.Raw { r, _ := bson.Marshal(d); return r }
	insertBoth(t, b, coll, []bson.Raw{mk(bson.D{{"_id", 0}, {"d", bson.DateTime(1717000000000)}, {"bad", "x"}})})

	cases := []any{
		bD(bE("$hour", bD(bE("date", "$bad"), bE("timezone", nil)))),                                                      // extractor: 16006 (no fold)
		bD(bE("$dateToParts", bD(bE("date", "$bad"), bE("timezone", nil)))),                                               // fold → null
		bD(bE("$dateFromParts", bD(bE("year", "$bad"), bE("timezone", nil)))),                                             // fold → null
		bD(bE("$dateDiff", bD(bE("startDate", "$d"), bE("endDate", "$d"), bE("unit", nil), bE("startOfWeek", "funday")))), // null unit pre-empts bad sow
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "year"), bE("startOfWeek", nil)))),                            // null sow folds even for non-week
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "year"), bE("timezone", nil), bE("binSize", "x")))),           // null tz pre-empts bad binSize
		bD(bE("$dateAdd", bD(bE("startDate", "$d"), bE("unit", nil), bE("amount", 1), bE("timezone", "Bogus/Z")))),        // null unit pre-empts bad tz
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "hour")))),                                                    // sanity: real value
	}
	for i, expr := range cases {
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		})
	}
}

// d2sSpecifiers are the $dateToString format pieces (every valid specifier + literal separators) the
// differential composes into random format strings.
var d2sSpecifiers = []string{"%Y", "%G", "%m", "%d", "%H", "%M", "%S", "%L", "%j", "%w", "%u", "%U",
	"%V", "%b", "%B", "%z", "%Z", "%%", "%Q", "-", ":", " ", "T", "x", "%"}

// d2sZones spans UTC, named (no "Z" in the default format), and offset (zero → "Z") zones plus
// bad/non-string cases, exercising the isUtcZone branch of the default format.
var d2sZones = []any{"UTC", "America/New_York", "Europe/Paris", "Australia/Lord_Howe", "Asia/Kathmandu",
	"GMT", "Etc/UTC", "+00", "+05:30", "-08:00", nil, int32(5), "Bogus/Z", "$tz"}

// TestDiffDateToStringRapid: $dateToString over modern dates with random format strings (all valid
// specifiers, literals, and the bad '%Q'/dangling '%' cases) and the UTC/named/offset zones must agree
// with the oracle byte-for-byte — the rendered string, the default-format "Z" suffix (UTC/zero-offset
// only), nullish/onNull handling, the 18533/18535/18536 format errors, 18537 out-of-range components,
// 16006 non-date, and the timezone errors. Modern dates keep named zones byte-exact
// (docs/issues/date-tz-snapshot.md); occasional far dates exercise the 18537 range guard.
func TestDiffDateToStringRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		switch rapid.IntRange(0, 6).Draw(t, "dk") {
		case 0:
			d.Set("d", value.Null{})
		case 1:
			// missing date
		case 2:
			d.Set("d", value.Str("x")) // non-date → 16006
		case 3:
			d.Set("d", value.Datetime(rapid.Int64Range(253402300800000, 290000000000000).Draw(t, "far"))) // year ≥10000 → 18537
		default:
			d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "d")))
		}
		if v := genDateTZFieldV(t); !value.IsMissing(v) {
			d.Set("tz", v)
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		args := bson.D{bE("date", rapid.SampledFrom([]any{"$d", "$nope"}).Draw(t, "dop"))}
		switch rapid.IntRange(0, 4).Draw(t, "fk") { // format: random string / null / non-string / absent
		case 0, 1, 2:
			n := rapid.IntRange(0, 6).Draw(t, "flen")
			var f string
			for i := 0; i < n; i++ {
				f += rapid.SampledFrom(d2sSpecifiers).Draw(t, "fs")
			}
			args = append(args, bE("format", f))
		case 3:
			args = append(args, bE("format", nil))
		}
		if rapid.Bool().Draw(t, "htz") {
			args = append(args, bE("timezone", rapid.SampledFrom(d2sZones).Draw(t, "tz")))
		}
		if rapid.Bool().Draw(t, "honnull") {
			args = append(args, bE("onNull", rapid.SampledFrom([]any{"N/A", int32(7), nil}).Draw(t, "on")))
		}
		expr := bD(bE("$dateToString", args))
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genTsFieldV draws a corpus field for $tsSecond/$tsIncrement: a Timestamp (incl. the uint32 extremes),
// null, or a non-timestamp scalar (→ 5687301/5687302). Missing is the caller omitting the field.
func genTsFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "tsv") {
	case 0, 1, 2, 3:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "T"), I: rapid.Uint32().Draw(t, "I")}
	case 4:
		return value.Null{}
	case 5:
		return value.Int32(rapid.Int32().Draw(t, "tsi"))
	default:
		return value.Datetime(rapid.Int64().Draw(t, "tsd"))
	}
}

// TestDiffTsRapid: $tsSecond / $tsIncrement extract a Timestamp's seconds / increment field as a
// NumberLong; a nullish argument is null and any non-timestamp is 5687301 / 5687302. Must agree with
// the oracle byte-for-byte.
func TestDiffTsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b"} {
				if rapid.IntRange(0, 4).Draw(t, "p_"+f) != 0 {
					d.Set(f, genTsFieldV(t))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$tsSecond", "$tsIncrement"}).Draw(t, "op")
		operand := rapid.SampledFrom([]any{"$a", "$b", "$nope", "$$ROOT"}).Draw(t, "operand")
		expr := bD(bE(op, operand))
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// convStrings is the curated string corpus for string→number/objectId cells (well-behaved numbers,
// signs, scientific, inf/nan, hex 0x/0X, 24-hex ObjectIDs, underflow/overflow, and garbage).
var convStrings = []string{"123", "1.5", "0x1F", "0X1f", "0X1.8p3", "1e3", "+5", "-5", "inf", "Infinity",
	"nan", "NaN", "-0", "9999999999999999999", "3.14", "1.5e10", "", "abc", "12abc", "  ", "2147483648",
	"1e-400", "1e309", "0", "5ab9cbfa31c2ab715d42129e", "5AB9CBFA31C2AB715D42129E", "XYZ", "-2147483648"}

// genConvInput draws a $convert input: numerics (with NaN/±Inf and overflow-prone magnitudes), bool,
// date (incl. out-of-printable-range), ObjectID, Timestamp, string (curated corpus), null. BinData is
// excluded (its cells are deferred to a later chunk).
func genConvInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 10).Draw(t, "ci") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "i32"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "i64"))
	case 2:
		return value.Double(rapid.SampledFrom([]float64{0, 1.5, -2.5, 3e9, 1e30, 1e16, 1e15,
			1234567.0, math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), 5e-324, 2.5e-8}).Draw(t, "f"))
	case 3:
		return value.Double(rapid.Float64().Draw(t, "rf"))
	case 4:
		return rapid.SampledFrom(decimalSamples).Draw(t, "dec")
	case 5:
		return value.Bool(rapid.Bool().Draw(t, "b"))
	case 6:
		return value.Datetime(rapid.SampledFrom([]int64{0, 1717003600123, -2208988800000, 253402300799000, 253402300800000, math.MaxInt64}).Draw(t, "dt"))
	case 7:
		return genOID(t)
	case 8:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "T"), I: rapid.Uint32().Draw(t, "I")}
	case 9:
		return value.Str(rapid.SampledFrom(convStrings).Draw(t, "s"))
	default:
		return value.Null{}
	}
}

// convDeferred reports whether (input, target alias) is skipped by the differential: a still-deferred
// cell — string→date (the free-form parser) and string→binData (the BinData chunk), which loud-fail 115
// — or double-NaN→decimal, whose decimal NaN payload is non-contractual (docs/issues/decimal-update-bytes.md).
func convDeferred(in value.Value, to string) bool {
	if _, ok := in.(value.Str); ok {
		return to == "date" || to == "binData"
	}
	if d, ok := in.(value.Double); ok {
		return to == "decimal" && math.IsNaN(float64(d))
	}
	return false
}

// TestDiffConvertRapid: $convert and the $to* shorthands over the implemented matrix (numeric/bool/date/
// objectId/timestamp inputs → double/int/long/decimal/string/bool/date/objectId targets) must agree with
// the oracle byte-for-byte — converted values, the overflow/NaN/Inf ConversionFailure (241), onError
// (catches 241) / onNull, the 'to' forms (alias / numeric code / {type} / missing / invalid / null), and
// the parse errors. String/BinData inputs and the decimal↔double cells are deferred to a later chunk.
func TestDiffConvertRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	aliases := []string{"double", "int", "long", "decimal", "string", "bool", "date", "objectId"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		in := genConvInput(t)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("v", in)
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})
		var expr bson.D
		switch rapid.IntRange(0, 8).Draw(t, "shape") {
		case 0, 1, 2, 3: // $convert with an alias 'to' (+ optional onError/onNull)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return
			}
			args := bson.D{bE("input", "$v"), bE("to", to)}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", rapid.SampledFrom([]any{"ERR", int32(-1), nil}).Draw(t, "oe")))
			}
			if rapid.Bool().Draw(t, "hon") {
				args = append(args, bE("onNull", rapid.SampledFrom([]any{"NULL", int32(0), nil}).Draw(t, "on")))
			}
			expr = bD(bE("$convert", args))
		case 4: // 'to' as a numeric code / 2.5 / 99 / {type} / missing / invalid / null
			tov := rapid.SampledFrom([]any{int32(1), int32(2), int32(16), int32(18), int32(19), int32(7), int32(8), int32(9),
				int32(99), 2.0, 2.5, bson.D{{"type", "string"}}, "missing", "bogusType", "object", nil}).Draw(t, "tov")
			if c, ok := tov.(int32); ok {
				codeAlias := map[int32]string{1: "double", 2: "string", 16: "int", 18: "long", 19: "decimal", 7: "objectId", 8: "bool", 9: "date"}
				if a := codeAlias[c]; a != "" && convDeferred(in, a) {
					return // a still-deferred cell reached via a numeric type code
				}
			}
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", tov)}))
		case 5: // format present (validation; ignored by non-BinData cells)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return
			}
			f := rapid.SampledFrom([]any{"auto", "base64", "hex", "nope", int32(5), nil}).Draw(t, "fmt")
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", to), bE("format", f)}))
		case 6: // parse-error shapes
			expr = bD(bE("$convert", rapid.SampledFrom([]any{
				"x", bson.D{{"to", "int"}}, bson.D{{"input", int32(5)}}, bson.D{{"input", int32(5)}, {"to", "int"}, {"bogus", 1}},
			}).Draw(t, "perr")))
		default: // $to* aliases
			al := rapid.SampledFrom([]string{"$toString", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toBool", "$toDate", "$toObjectId"}).Draw(t, "al")
			aliasTarget := map[string]string{"$toString": "string", "$toInt": "int", "$toLong": "long",
				"$toDouble": "double", "$toDecimal": "decimal", "$toBool": "bool", "$toDate": "date", "$toObjectId": "objectId"}
			if convDeferred(in, aliasTarget[al]) {
				return // string→date (free-form) or double-NaN→decimal (non-contractual)
			}
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE(al, bson.A{"$v"}))
			} else {
				expr = bD(bE(al, "$v"))
			}
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

func isStrV(v value.Value) bool { _, ok := v.(value.Str); return ok }

// convBinFormats / convBin*Subtypes / convBinStrings drive the BinData $convert differential. Subtypes
// are kept to those accepting arbitrary bytes without mongod's per-subtype output/insert validation
// (general 0 / user-defined 128,255) plus the invalid cases; 4=newUUID is used only where the data is a
// valid 16-byte UUID. The full valid-subtype range (incl. 5/8/9) is pinned by a probe, not here.
var convBinFormats = []any{"auto", "base64", "base64url", "hex", "utf8", "uuid", "bogus", int32(5), nil}
var convBinStrSubtypes = []any{int32(0), int32(4), int32(128), int32(255), int32(10), int32(127), int32(-1), 2.5, "x"}
var convBinBinSubtypes = []any{int32(0), int32(128), int32(255), int32(10), int32(127), int32(-1), 2.5, "x"}
var convBinStrings = []string{"AQIDBAU=", "AQIDBAU", "0102030405", "hello", "01234567-89ab-cdef-0123-456789abcdef",
	"not-a-uuid", "!!!bad", "0G", "", "AB-_", "f0f0"}

// TestDiffConvertBinRapid: the BinData $convert cells — string→BinData and BinData→string (formats
// base64/base64url/hex/utf8/uuid/auto) and BinData→BinData (subtype change) plus $toUUID — must agree
// with the oracle byte-for-byte: the encoded/decoded value, the format-required error (4341115), the
// subtype validation (4341106/4341107/4341108), the uuid/subtype mismatch and decode failures
// (ConversionFailure 241), and onError.
func TestDiffConvertBinRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("bin", value.Binary{Subtype: byte(rapid.SampledFrom([]int{0, 128, 255}).Draw(t, "binsub")), Data: rapid.SliceOfN(rapid.Byte(), 0, 18).Draw(t, "bindata")})
		d.Set("uuid", value.Binary{Subtype: 4, Data: rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(t, "uuiddata")})
		d.Set("s", value.Str(rapid.SampledFrom(convBinStrings).Draw(t, "s")))
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		var expr bson.D
		switch rapid.IntRange(0, 4).Draw(t, "shape") {
		case 0: // string → BinData {type, subtype} with format
			to := bson.D{{"type", "binData"}, {"subtype", rapid.SampledFrom(convBinStrSubtypes).Draw(t, "st")}}
			args := bson.D{bE("input", "$s"), bE("to", to)}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 1: // BinData → string with format
			args := bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", "string")}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 2: // BinData → BinData (subtype change)
			to := bson.D{{"type", "binData"}, {"subtype", rapid.SampledFrom(convBinBinSubtypes).Draw(t, "st")}}
			expr = bD(bE("$convert", bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", to)}))
		case 3: // $toUUID
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE("$toUUID", bson.A{"$s"}))
			} else {
				expr = bD(bE("$toUUID", "$s"))
			}
		default: // BinData → bool / numeric code targets
			expr = bD(bE("$convert", bson.D{bE("input", "$bin"), bE("to", rapid.SampledFrom([]any{"bool", "int", "string", int32(5)}).Draw(t, "tt"))}))
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// genHashOperand draws the argument expression for $toHashedIndexKey over the inserted field "v": the
// field path itself, a missing field (→ null hash), $$ROOT (the whole document), an array operand (a
// two-element array value — parseOperand treats it as ONE value, never an argument list), an object
// literal operand, and a nested operator. These exercise the recursive walk over every value kind plus
// the squash, and confirm the no-arity-check operand parse.
func genHashOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "op") {
	case 0:
		return "$v"
	case 1:
		return "$nope" // missing → hashed as null
	case 2:
		return "$$ROOT"
	case 3:
		return bson.A{"$v", "$v"} // a single array value to hash, not two arguments
	case 4:
		return bD(bE("a", "$v"), bE("b", "$nope")) // object literal: a missing sub-field is dropped
	default:
		return bD(bE("$ifNull", bson.A{"$nope", "$v"})) // nested operator operand
	}
}

// TestDiffToHashedIndexKeyRapid: $toHashedIndexKey (BSONElementHasher::hash64, seed 0) over the full
// spread of stored value kinds must agree with the oracle. The SBE arm ($project) compares the emitted
// NumberLong byte-for-byte — the exact hash. The classic arm (find with $expr) compares the hash to a
// random int64 threshold so the match set depends on the exact hash, exercising the classic engine path
// and confirming both mongod engines (and moncko's single engine) compute the same value.
func TestDiffToHashedIndexKeyRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("v", genValue(2).Draw(t, "v"))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// SBE: $project the exact hash.
		operand := genHashOperand(t)
		pipe := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", bD(bE("$toHashedIndexKey", operand))))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipe), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())

		// Classic: find with $expr comparing the hash to a random threshold (match set depends on the value).
		cmpOp := rapid.SampledFrom([]string{"$lt", "$lte", "$gt", "$gte", "$eq", "$ne"}).Draw(t, "cmp")
		thr := rapid.SampledFrom([]int64{0, math.MinInt64, math.MaxInt64,
			rapid.Int64().Draw(t, "thr_rand"), 2338878944348059895}).Draw(t, "thr")
		filter := bson.D{bE("$expr", bD(bE(cmpOp, bson.A{bD(bE("$toHashedIndexKey", "$v")), thr})))}
		compareResults(t, runFind(t, b.oracle, coll, filter), runFind(t, b.moncko, coll, filter), byteExactSpec())
	})
}

// randArg is a $rand argument candidate and whether mongod accepts it ($rand requires an EMPTY object;
// an empty array is also accepted, since BSONElement::Obj() reads an array as a BSONObj). Non-empty
// object/array → 3040501; any non-object/array → 10065.
type randArg struct {
	arg   any
	valid bool
}

var randArgs = []randArg{
	{bD(), true},                   // {} — the canonical form
	{bson.A{}, true},               // [] — empty array, accepted
	{bD(bE("x", int32(1))), false}, // non-empty object → 3040501
	{bson.A{int32(1)}, false},      // non-empty array → 3040501
	{int32(5), false},              // non-object/array → 10065
	{"x", false},                   // non-object/array → 10065
	{nil, false},                   // null → 10065
	{2.5, false},                   // non-object/array → 10065
	{true, false},                  // non-object/array → 10065
}

// assertRandResult checks a $rand result document's field "r": it must be a double in [0.0, 1.0) — the
// kMinValue/kMaxValue contract. Returns the value (NaN sentinel on failure) for non-folding checks.
func assertRandResult(t failer, who string, doc bson.Raw) float64 {
	t.Helper()
	f, ok := doc.Lookup("r").DoubleOK()
	if !ok {
		t.Errorf("%s: $rand result is not a double: %s", who, doc.String())
		return math.NaN()
	}
	if !(f >= 0.0 && f < 1.0) {
		t.Errorf("%s: $rand result %v is outside [0,1)", who, f)
	}
	return f
}

// TestDiffRandRapid: $rand's PARSE contract must match the oracle byte-for-byte across both the SBE
// ($project) and classic ($match $expr) pipeline shapes — empty object/array succeed, a non-empty
// object/array is 3040501, a non-object/array is 10065. The VALUE is non-deterministic (a uniform
// double in [0,1) drawn per evaluation), so it cannot be compared to the oracle; instead, when parsing
// succeeds, both backends must independently return a double in [0,1) for every document.
func TestDiffRandRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		ra := rapid.SampledFrom(randArgs).Draw(t, "randarg")
		expr := bD(bE("$rand", ra.arg))

		// SBE shape: $project the value.
		pcmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		po := runAggregate(t, b.oracle, pcmd)
		pm := runAggregate(t, b.moncko, pcmd)
		if ra.valid {
			if po.failed || pm.failed {
				t.Errorf("$rand(%v) project: unexpected failure oracle=%v(%d) moncko=%v(%d)", ra.arg, po.failed, po.code, pm.failed, pm.code)
			} else {
				for _, d := range po.docs {
					assertRandResult(t, "oracle", d)
				}
				for _, d := range pm.docs {
					assertRandResult(t, "moncko", d)
				}
			}
		} else {
			compareResults(t, po, pm, byteExactSpec()) // both must fail with the same parse-error code
		}

		// Classic shape: $match $expr (always true for valid rand, since rand < 2.0); error parity otherwise.
		mcmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
			bD(bE("$match", bD(bE("$expr", bD(bE("$lt", bson.A{expr, 2.0})))))),
			bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("_id", 1)))),
		}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, mcmd), runAggregate(t, b.moncko, mcmd), byteExactSpec())
	})
}

// TestDiffRandNotFolded pins the entailed invariant that $rand is NOT constant-folded: evaluated over
// many documents it yields more than one distinct value (a folded $rand would emit one shared value to
// every document). Verified independently on each backend (the values are non-deterministic), and each
// value lies in [0,1).
func TestDiffRandNotFolded(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearColl(t, b, coll)
	const n = 50
	docs := make([]bson.Raw, n)
	for i := range docs {
		d := value.NewDocument()
		d.Set("_id", value.Int32(int32(i)))
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatal(err)
		}
		docs[i] = raw
	}
	insertBoth(t, b, coll, docs)
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", bD(bE("$rand", bD()))))))}), bE("cursor", bD()))
	for _, who := range []struct {
		name string
		c    *mongo.Client
	}{{"oracle", b.oracle}, {"moncko", b.moncko}} {
		res := runAggregate(t, who.c, cmd)
		if res.failed {
			t.Fatalf("%s: $rand project failed code=%d", who.name, res.code)
		}
		seen := map[float64]bool{}
		for _, d := range res.docs {
			seen[assertRandResult(t, who.name, d)] = true
		}
		if len(seen) < 2 {
			t.Errorf("%s: $rand produced %d distinct value(s) over %d docs — looks constant-folded", who.name, len(seen), n)
		}
	}
}
