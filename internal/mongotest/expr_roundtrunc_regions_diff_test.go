//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRoundTruncDoc builds {_id, n} with a $round/$trunc corpus value (int/long/double/decimal, or a
// non-numeric/null to exercise the 51081/null paths).
func genRoundTruncDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genRoundNum(t); !value.IsMissing(v) {
		d.Set("n", v)
	}
	return mustRawDoc(d)
}

// genRoundTruncSpec applies $round/$trunc to $n with an optional precision (+ an occasional wrong arity) →
// {r: {op: inner}}. The precision-arg and arity errors ride free through the outcome-aware compareResults.
func genRoundTruncSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(roundTruncExprOps).Draw(t, "rtop")
	var inner any = "$n"
	if prec, has := genRoundPrecision(t); has {
		inner = bson.A{"$n", prec}
	}
	if rapid.IntRange(0, 9).Draw(t, "rtarity") == 0 {
		inner = bson.A{"$n", 1, 2}
	}
	return bD(bE("r", bD(bE(op, inner))))
}

// TestDiffRoundTruncRegions is the §11.5 differential for $round/$trunc (logicalOrdered "numeric" region),
// replacing the deleted TestDiffRoundTruncRapid.
func TestDiffRoundTruncRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.RoundTruncPartitions()["$round"], "numeric")
	if !ok {
		t.Fatal("$round: region \"numeric\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("numeric", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(1, 8).Draw(t, "ndocs")
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genRoundTruncDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genRoundTruncSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
