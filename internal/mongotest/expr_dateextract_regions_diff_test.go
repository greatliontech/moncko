//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genDateExtractDoc builds {_id, a, b, c} with ~83% field presence (so a missing operand is exercised), each
// field a date corpus value (Date/Timestamp/ObjectID coerce to a date; non-date → 16006; null → null). The
// corpus generator regionRunGens binds to the dateExtract "date" run (TestDiffRegions).
func genDateExtractDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present
			d.Set(f, genDateFieldV(t))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genDateExtractSpec applies a date extractor to an operand wrapped in one of the no-timezone argument shapes
// (incl. the 40535/40539/40536 parse-error shapes) → {r: {op: arg}}. The op is drawn from dateExtractExprOps.
func genDateExtractSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(dateExtractExprOps).Draw(t, "dop")
	operand := rapid.SampledFrom([]string{"$a", "$b", "$c", "$nope", "$$ROOT"}).Draw(t, "doperand")
	return bD(bE("r", bD(bE(op, genDateArg(t, operand)))))
}
