//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genArrayOpDoc builds {_id, a, b, c} where each field is an array-op corpus value (usually an array of small
// cross-type scalars, sometimes a bare scalar/null/absent to exercise the non-array/null paths). The corpus
// generator regionRunGens binds to the arrayOp "array" run (TestDiffRegions).
func genArrayOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genArrayOpSpec applies one of $reverseArray/$slice/$indexOfArray to an array operand (+ the op's index/
// count/search args) → {r: expr}. The op is drawn from arrayOpExprOps (so the differential's operator set
// matches the rows the bindings declare). Non-array operands and bad args ride free through the outcome-aware
// compareResults.
func genArrayOpSpec(t *rapid.T) bson.D {
	var expr bson.D
	switch rapid.SampledFrom(arrayOpExprOps).Draw(t, "aop") {
	case "$reverseArray":
		expr = bD(bE("$reverseArray", genArrayOperandB(t)))
	case "$slice":
		args := bson.A{genArrayOperandB(t), genSliceIntArg(t)}
		if rapid.Bool().Draw(t, "slice3") {
			args = append(args, genSliceIntArg(t))
		}
		expr = bD(bE("$slice", args))
	default: // $indexOfArray
		args := bson.A{genArrayOperandB(t), genSetScalarB(t)}
		if rapid.Bool().Draw(t, "idxStart") {
			args = append(args, genIdxArg(t))
			if rapid.Bool().Draw(t, "idxEnd") {
				args = append(args, genIdxArg(t))
			}
		}
		expr = bD(bE("$indexOfArray", args))
	}
	return bD(bE("r", expr))
}
