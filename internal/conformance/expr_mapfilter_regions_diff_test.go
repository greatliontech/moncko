//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- mapFilter: honest per-outcome region runs (single-operand: the array input $a, transform held identity) ---

// The region corpora DERIVE the array input field "a" from the per-region source (genArrayV / genStrNullishV /
// genNonArrayV), so the corpus cannot drift from the region's Domain claim (domain-algebra.md §5). The element
// transform ('in'/'cond') is held at an IDENTITY so the INPUT $a alone drives the outcome.
func genMfArrayDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genArrayV, "a") }
func genMfNullDoc(t *rapid.T, id int) bson.Raw  { return regionFieldDoc(t, id, genStrNullishV, "a") }
func genMfErrDoc(t *rapid.T, id int) bson.Raw   { return regionFieldDoc(t, id, genNonArrayV, "a") }

// genMapFilterRegionSpec applies $map (identity 'in' $$this) or $filter (constant true 'cond') to the input $a —
// the transform returns the array unchanged, so $a alone drives the outcome: an array → the logicalOrdered
// result, nullish → null, a non-array → an argument error.
func genMapFilterRegionSpec(t *rapid.T) bson.D {
	if rapid.Bool().Draw(t, "mfop") {
		return bD(bE("r", bD(bE("$map", bD(bE("input", "$a"), bE("in", "$$this"))))))
	}
	return bD(bE("r", bD(bE("$filter", bD(bE("input", "$a"), bE("cond", true))))))
}

// TestDiffMapFilterAgreement is the $map/$filter agreement differential (regions ⊥ agreement, domain-algebra.md
// §6): the full element-transform / 'as' / limit / arg-shape parse space (genMapFilterSpec) over the mixed array
// corpus (genArrayAccessorDoc), asserting both backends agree on the outcome — restoring the transform coverage
// the per-outcome region runs hold at the identity. Compared logicalOrdered (a transformed element may be a doc).
func TestDiffMapFilterAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, false, genArrayAccessorDoc, genMapFilterSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
