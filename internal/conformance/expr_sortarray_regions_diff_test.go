//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $sortArray: honest per-outcome region runs (array success / null / non-array error) ---

// The three region corpora DERIVE the input field "a" from the per-region operand SOURCE (genArrayV — an array;
// genStrNullishV — null/missing; genNonArrayV — a non-array non-nullish scalar), so the corpus cannot drift from
// the region's Domain claim (domain-algebra.md §5). genArrayV emits arrays of ≤4 elements, well under mongod's
// 16-element stable-sort bound, so byteExact holds for the success region even when an array carries
// value-equal-but-byte-distinct entries (e.g. 1 vs NumberLong(1)) — both backends' stable sort preserves their
// input order. The sortBy spec is held at the whole-element ascending constant (1), so $a alone drives the outcome.
func genSortArraySuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genArrayV, "a")
}
func genSortArrayNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genSortArrayErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonArrayV, "a")
}

// genSortArrayRegionSpec applies $sortArray to the input field $a with a VALID constant sortBy (1, whole-element
// ascending) — so $a alone drives the outcome: an array → the byteExact sorted result, nullish → null, a
// non-array → the CodeSortArrayInputNotArray eval error. The same spec serves all three region runs.
func genSortArrayRegionSpec(*rapid.T) bson.D {
	return bD(bE("r", bD(bE("$sortArray", bD(bE("input", "$a"), bE("sortBy", 1))))))
}

// --- $sortArray: the agreement run's mixed corpus + spec generators ---

// genSortArrayDoc builds {_id, a} with a $sortArray corpus value (array of mixed scalar/document, or a
// non-array scalar/null/absent to exercise the error/null paths). It feeds the agreement run
// TestDiffSortArrayAgreement (the sortBy direction / by-field / parse-error space the region runs hold constant).
func genSortArrayDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genSortArrayFieldV(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	return mustRawDoc(d)
}

// genSortArraySpec applies $sortArray to the corpus field $a with a sortBy drawn across the valid (whole-element
// ±1, one/two by-field) and invalid (non-±1 number → 2942506, wrong type → 2942507, empty/non-±1 field →
// 2942505) space → {r: expr}. It feeds the agreement run TestDiffSortArrayAgreement, which asserts both backends
// agree on the outcome (a byteExact sorted array or the same rejection code) — restoring the sortBy coverage the
// per-outcome region runs hold at a valid constant (regions ⊥ agreement, domain-algebra.md §6).
func genSortArraySpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$sortArray", bD(bE("input", "$a"), bE("sortBy", genSortBy(t)))))))
}

// TestDiffSortArrayAgreement is $sortArray's agreement differential (regions ⊥ agreement, domain-algebra.md §6):
// the full sortBy direction / by-field-path / parse-error space (genSortBy) over a mixed array-of-scalar/document
// corpus (genSortArrayFieldV), asserting both backends agree on the outcome (a byteExact sorted array or the same
// rejection code) — restoring the sortBy coverage the per-outcome region runs hold at the constant 1. Compared
// byteExact: $sortArray copies its elements unchanged and reorders, and the corpus arrays are ≤6 elements (under
// mongod's 16-element stable-sort bound), so the surviving byte order is deterministic on both backends.
func TestDiffSortArrayAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genSortArrayDoc, genSortArraySpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
