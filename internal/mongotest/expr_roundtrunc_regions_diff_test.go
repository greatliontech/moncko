//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRoundTruncDoc builds {_id, n} with a $round/$trunc corpus value (int/long/double/decimal, or a
// non-numeric/null to exercise the 51081/null paths). The corpus generator regionRunGens binds to the
// roundTrunc "numeric" run (TestDiffRegions).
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
