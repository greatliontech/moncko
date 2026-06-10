//go:build conformance

package conformance

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $binarySize / $bsonSize: honest per-outcome region runs (sizeable success / null / non-sizeable error) ---

// Each region corpus DERIVES the input field "a" from the per-region source (regionFieldDoc), so the corpus
// cannot drift from the region's Domain claim (domain-algebra.md §5). The ops are unary/bare — there is no
// index/length/options arg space — so $a alone drives the outcome and no agreement run is needed.

func genBinarySizeSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genBinarySizeableV, "a")
}
func genBinarySizeNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genBinarySizeErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonBinarySizeableV, "a")
}

func genBsonSizeSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genBsonDocV, "a")
}
func genBsonSizeNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genBsonSizeErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonBsonDocV, "a")
}

// genBinarySizeRegionSpec / genBsonSizeRegionSpec apply the size op to the single operand $a — a sizeable operand
// → the byteExact Int32 length/size, a non-sizeable operand → the 51276 / 31393 error. The same spec serves all
// three of the op's region runs.
func genBinarySizeRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$binarySize", "$a"))))
}
func genBsonSizeRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$bsonSize", "$a"))))
}
