//go:build conformance

package mongotest

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// TestDiffTsRegions drives $tsSecond/$tsIncrement per region from the spine (docs/design/surface.md §11.5):
// the single byteExact "timestamp" region. It replaces the deleted TestDiffTsRapid (reusing genTsFieldV) —
// extract a Timestamp's seconds / increment field as a NumberLong; a nullish argument is null and any
// non-timestamp is 5687301 / 5687302, byte-for-byte.
func TestDiffTsRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.TsPartitions()["$tsSecond"], "timestamp")
	if !ok {
		t.Fatal("timestamp region \"timestamp\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("timestamp", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
			docs := make([]bson.Raw, ndocs)
			for i := range docs {
				d := value.NewDocument()
				d.Set("_id", value.Int32(int32(i)))
				for _, f := range []string{"a", "b"} {
					if rapid.IntRange(0, 4).Draw(t, "p_"+f) != 0 {
						d.Set(f, genTsFieldV(t))
					}
				}
				raw, err := d.ToRaw()
				if err != nil {
					panic(err)
				}
				docs[i] = raw
			}
			insertBoth(t, b, coll, docs)
			op := rapid.SampledFrom([]string{"$tsSecond", "$tsIncrement"}).Draw(t, "op")
			operand := rapid.SampledFrom([]any{"$a", "$b", "$nope", "$$ROOT"}).Draw(t, "operand")
			expr := bD(bE(op, operand))
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffToHashedIndexKeyRegions drives $toHashedIndexKey per region from the spine (§11.5): the single
// byteExact "any type" region. It replaces the deleted TestDiffToHashedIndexKeyRapid (reusing genHashOperand)
// — the SBE arm ($project) compares the emitted NumberLong byte-for-byte; the classic arm (find with $expr)
// compares the hash to a random int64 threshold so the match set depends on the exact hash, confirming both
// mongod engines (and moncko's single engine) compute the same value.
func TestDiffToHashedIndexKeyRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.HashedPartitions()["$toHashedIndexKey"], "any type")
	if !ok {
		t.Fatal("hashed region \"any type\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("any type", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
			docs := make([]bson.Raw, ndocs)
			for i := range docs {
				d := value.NewDocument()
				d.Set("_id", value.Int32(int32(i)))
				d.Set("v", genValue(2).Draw(t, "v"))
				raw, err := d.ToRaw()
				if err != nil {
					panic(err)
				}
				docs[i] = raw
			}
			insertBoth(t, b, coll, docs)

			// SBE: $project the exact hash.
			operand := genHashOperand(t)
			pipe := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", bD(bE("$toHashedIndexKey", operand))))))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipe), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)

			// Classic: find with $expr comparing the hash to a random threshold (match set depends on the value).
			cmpOp := rapid.SampledFrom([]string{"$lt", "$lte", "$gt", "$gte", "$eq", "$ne"}).Draw(t, "cmp")
			thr := rapid.SampledFrom([]int64{0, math.MinInt64, math.MaxInt64,
				rapid.Int64().Draw(t, "thr_rand"), 2338878944348059895}).Draw(t, "thr")
			filter := bson.D{bE("$expr", bD(bE(cmpOp, bson.A{bD(bE("$toHashedIndexKey", "$v")), thr})))}
			compareResults(t, runFind(t, b.oracle, coll, filter), runFind(t, b.moncko, coll, filter), spec)
		})
	})
}
