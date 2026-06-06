//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genSetOpDoc builds {_id, a, b, c} with set-expression corpus values (array of small cross-type scalars, or
// a non-array scalar/null/absent to exercise the error/null paths).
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

// TestDiffSetOpRegions is the §11.5 differential for the set expressions (byteExact "array" region),
// replacing the deleted TestDiffSetOpsRapid.
func TestDiffSetOpRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.SetOpPartitions()["$setUnion"], "array")
	if !ok {
		t.Fatal("$setUnion: region \"array\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("array", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 6).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genSetOpDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genSetOpSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
