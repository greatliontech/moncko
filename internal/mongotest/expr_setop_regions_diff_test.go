//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genSetOpDoc builds {_id, a, b, c} with set-expression corpus values (array of small cross-type scalars, or
// a non-array scalar/null/absent to exercise the error/null paths). The corpus generator regionRunGens binds
// to the setOp "array" run (TestDiffRegions).
func genSetOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genSetOpSpec applies a set expression to its operands (arity per op) → {r: {op: operands}}. A non-array
// operand rejects and a nullish operand yields null, riding free through the outcome-aware compareResults.
func genSetOpSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(setOpExprOps).Draw(t, "setop")
	var nops int
	switch op {
	case "$setDifference", "$setIsSubset":
		nops = 2
	case "$setEquals":
		nops = rapid.IntRange(2, 3).Draw(t, "nops")
	default:
		nops = rapid.IntRange(1, 3).Draw(t, "nops")
	}
	operands := bson.A(rapid.SliceOfN(rapid.Custom(genSetOperand), nops, nops).Draw(t, "operands"))
	return bD(bE("r", bD(bE(op, operands))))
}
