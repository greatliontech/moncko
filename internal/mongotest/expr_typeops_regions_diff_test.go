//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genTypeOpDoc builds {_id, a, b, c, d} with ~83% field presence (so a missing operand, → "missing"/null, is
// exercised), each field an arbitrary-typed value (the full genValue space, incl. subdocuments/arrays/
// BinData) — the type-inspection corpus. The corpus generator regionRunGens binds to the typeOp "any type"
// run (TestDiffRegions).
func genTypeOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c", "d"} {
		if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present
			d.Set(f, genValue(2).Draw(t, "v_"+f))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genTypeOpSpec applies a type-inspection op to a field path, a missing path ($nope), or the whole document
// ($$ROOT) → {r: {op: operand}}. $type/$isArray/$isNumber are total; $binarySize (else 51276) and $bsonSize
// (else 31393) reject the kinds they cannot size and a missing operand yields a defined result — the error
// and null outcomes ride free through the outcome-aware compareResults.
func genTypeOpSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(typeOpExprOps).Draw(t, "top")
	operand := rapid.SampledFrom([]any{"$a", "$b", "$c", "$d", "$nope", "$$ROOT"}).Draw(t, "toperand")
	return bD(bE("r", bD(bE(op, operand))))
}
