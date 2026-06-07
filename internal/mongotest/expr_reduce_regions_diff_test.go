//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genReduceDoc builds {_id, a, b} where a is the fold-input field (array / nullish / non-array scalar) and b
// is a spare element used as an initialValue / element. The corpus generator regionRunGens binds to the
// reduce "array" run (TestDiffRegions).
func genReduceDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genReduceField(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	d.Set("b", genReduceElem(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genReduceSpec builds {r: {$reduce: {input, initialValue, in}}}. input is usually the array field, sometimes
// a constant non-array/array; in folds $$value/$$this; a non-array input → 40080, nullish → null — riding
// free through the outcome-aware compareResults.
func genReduceSpec(t *rapid.T) bson.D {
	var input any = "$a"
	switch rapid.IntRange(0, 4).Draw(t, "rinput") {
	case 0:
		input = genSetScalarB(t) // constant non-array / null
	case 1:
		input = genSetScalarArrayB(t, "ricn")
	}
	initial := rapid.SampledFrom([]any{int32(0), int32(1), bson.A{}, "$b"}).Draw(t, "rinit")
	return bD(bE("r", bD(bE("$reduce", bD(bE("input", input), bE("initialValue", initial), bE("in", genReduceIn(t)))))))
}
