//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- object operators: honest per-outcome region runs ---

// Each region corpus DERIVES the input field "a" from the per-region source (regionFieldDoc), so the corpus
// cannot drift from the region's Domain claim (domain-algebra.md §5). The ops are single-operand here (the
// $mergeObjects multi-argument merge / object-literal / $$REMOVE / $arrayToObject malformation space is the
// agreement run below), so $a alone drives the outcome.

// $mergeObjects: object-or-nullish success (a lone nullish → {}) / non-object error. NO null region.
func genMergeObjSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genObjectOrNullishV, "a")
}
func genMergeObjErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonObjectV, "a")
}
func genMergeObjRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$mergeObjects", bson.A{"$a"})))) // a single-element merge list isolates $a
}

// $objectToArray: object success / null / non-object error.
func genObjToArrSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genObjectV, "a")
}
func genObjToArrNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genObjToArrErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonObjectV, "a")
}
func genObjToArrRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$objectToArray", "$a"))))
}

// $arrayToObject: valid-pairs success / null / invalid (non-array or malformed pairs) error.
func genArrToObjSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genValidPairArrayV, "a")
}
func genArrToObjNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genArrToObjErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArrayToObjectErrV, "a")
}
func genArrToObjRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$arrayToObject", "$a"))))
}

// --- the object operators' agreement run (the old mixed gens, relocated) ---

// genObjDocField builds a value for an object-operator field: a document of distinct string keys →
// curated scalars, null, or a non-document scalar (the 40390/40400 error path).
func genObjDocField(t *rapid.T, label string) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, label) {
	case 0:
		return value.Null{}
	case 1:
		return value.Int32(int32(rapid.IntRange(0, 5).Draw(t, label+"sc"))) // non-document
	default:
		d := value.NewDocument()
		keys := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a", "b", "c", "x", "y"}), 0, 4, rapid.ID[string]).Draw(t, label+"keys")
		for _, k := range keys {
			d.Set(k, genGroupScalar(t))
		}
		return d
	}
}

// genObjectDoc builds {_id, o1?, o2?} where o1/o2 are document-or-not fields for the object operators.
func genObjectDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.IntRange(0, 4).Draw(t, "haso1") != 0 {
		d.Set("o1", genObjDocField(t, "o1"))
	}
	if rapid.IntRange(0, 4).Draw(t, "haso2") != 0 {
		d.Set("o2", genObjDocField(t, "o2"))
	}
	return mustRawDoc(d)
}

// genPairElem builds one $arrayToObject element, biased to the given format (array [k,v] or object
// {k,v}) but occasionally malformed to pin the per-format error codes (40395/40397/40396 for array;
// 40394/40392/40391 for object; 40398 for a scalar element). The first element fixes the format, so a
// malformed-as-other-format element trips the inconsistency code.
func genPairElem(t *rapid.T, arrayFormat bool) any {
	switch rapid.IntRange(0, 9).Draw(t, "pelem") {
	case 0:
		return int32(5) // scalar element → 40398 (first) or 40396/40391 (inconsistent)
	case 1:
		if arrayFormat {
			return bson.A{int32(1), 2} // non-string key → 40395
		}
		return bD(bE("k", int32(1)), bE("v", 2)) // non-string key → 40394
	case 2:
		if arrayFormat {
			return bson.A{"a", 1, 2} // size 3 → 40397
		}
		return bD(bE("k", "a"), bE("v", 1), bE("z", 2)) // 3 keys → 40392
	case 3:
		if arrayFormat {
			return bD(bE("k", "a"), bE("v", 1)) // object where array expected → 40396
		}
		return bson.A{"a", 1} // array where object expected → 40391
	default:
		k := rapid.SampledFrom([]string{"a", "b", "c", "x"}).Draw(t, "pk")
		v := genConst(t)
		if arrayFormat {
			return bson.A{k, v}
		}
		return bD(bE("k", k), bE("v", v))
	}
}

func genPairArray(t *rapid.T, arrayFormat bool) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return genPairElem(t, arrayFormat)
	}), 0, 4).Draw(t, "npairs"))
}

// genObjectSpec builds a $project spec exercising the object operators, including object-literal inputs
// with $$REMOVE (the missing-field-skipped path) and a $arrayToObject($objectToArray($o1)) round-trip.
func genObjectSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 6).Draw(t, "objop") {
	case 0:
		return bD(bE("r", bD(bE("$objectToArray", "$o1"))))
	case 1:
		return bD(bE("r", bD(bE("$mergeObjects", bson.A{"$o1", "$o2"}))))
	case 2:
		return bD(bE("r", bD(bE("$arrayToObject", bD(bE("$objectToArray", "$o1")))))) // round-trip
	case 3:
		return bD(bE("r", bD(bE("$arrayToObject", bson.A{genPairArray(t, rapid.Bool().Draw(t, "afmt"))}))))
	case 4:
		// $objectToArray over an object literal with a $$REMOVE field (tombstone skipped)
		return bD(bE("r", bD(bE("$objectToArray", bD(bE("a", "$$REMOVE"), bE("b", genConst(t)), bE("c", genConst(t)))))))
	default:
		// $mergeObjects over object literals with $$REMOVE (missing values do not overwrite)
		return bD(bE("r", bD(bE("$mergeObjects", bson.A{
			bD(bE("a", genConst(t)), bE("b", int32(1))),
			bD(bE("b", "$$REMOVE"), bE("c", genConst(t))),
		}))))
	}
}

// TestDiffObjectAgreement is the object operators' agreement differential (regions ⊥ agreement, domain-algebra.md
// §6): the multi-argument $mergeObjects merge (later-fields-win, first-occurrence position, $$REMOVE skipping),
// the $arrayToObject($objectToArray) round-trip, and the full $arrayToObject malformation sweep (40391-40398) that
// the honest per-outcome region runs hold at a single operand. Compared logicalOrdered (server-constructed field
// order) — the strength the per-outcome success regions declare.
func TestDiffObjectAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genObjectDoc, genObjectSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
