//go:build conformance

package mongotest

import (
	"math"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genTsDoc builds {_id, a?, b?} (~80% field presence) with Timestamp corpus values for $tsSecond/$tsIncrement
// — the corpus generator regionRunGens binds to the ts "timestamp" run (TestDiffRegions).
func genTsDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b"} {
		if rapid.IntRange(0, 4).Draw(t, "p_"+f) != 0 {
			d.Set(f, genTsFieldV(t))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genTsSpec applies $tsSecond/$tsIncrement to a field path / missing path / $$ROOT → {r: {op: operand}}; a
// nullish argument is null and any non-timestamp is 5687301/5687302, riding free through compareResults.
func genTsSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$tsSecond", "$tsIncrement"}).Draw(t, "op")
	operand := rapid.SampledFrom([]any{"$a", "$b", "$nope", "$$ROOT"}).Draw(t, "operand")
	return bD(bE("r", bD(bE(op, operand))))
}

// hashedTrial is the multi-arm lowering of $toHashedIndexKey (differential-core.md §6 class ii): the single
// byteExact "any type" region. It runs a DUAL-ENGINE differential per check over one shared corpus — the two
// Checks the independent single-$project shape cannot express:
//   - SBE arm: $project the emitted hash NumberLong, compared byte-for-byte (an aggProbe).
//   - Classic arm: find with $expr comparing the hash to a random int64 threshold, so the match set depends
//     on the exact hash — confirming both mongod engines (and moncko's single engine) compute the same value.
//
// It folds the former bespoke driver onto the typed core (chunk 2.4). One change from that driver: the classic
// arm is a findProbe, which injects the unique {_id:1} tiebreak (I6) the bespoke find lacked — an order-
// comparing probe with no total sort. The match set and per-doc bytes are unchanged (a fresh corpus returns in
// _id order on both backends either way); the tiebreak only makes the order discipline structural.
func hashedTrial(spec bsoncompare.Spec) Trial {
	return func(t *rapid.T, coll string) ([]bson.Raw, []Check) {
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		corpus := make([]bson.Raw, ndocs)
		for i := range corpus {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("v", genValue(2).Draw(t, "v"))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			corpus[i] = raw
		}

		// SBE: $project the exact hash (projectPipeline injects the leading $sort{_id:1}, as the bespoke pipe did).
		operand := genHashOperand(t)
		sbe := aggProbe(coll, projectPipeline(bD(bE("r", bD(bE("$toHashedIndexKey", operand))))), spec)

		// Classic: find with $expr comparing the hash to a random threshold (match set depends on the value).
		cmpOp := rapid.SampledFrom([]string{"$lt", "$lte", "$gt", "$gte", "$eq", "$ne"}).Draw(t, "cmp")
		thr := rapid.SampledFrom([]int64{0, math.MinInt64, math.MaxInt64,
			rapid.Int64().Draw(t, "thr_rand"), 2338878944348059895}).Draw(t, "thr")
		filter := bson.D{bE("$expr", bD(bE(cmpOp, bson.A{bD(bE("$toHashedIndexKey", "$v")), thr})))}
		classic := findProbe(coll, filter, bson.D{}, spec)

		return corpus, []Check{sbe, classic}
	}
}
