//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRangeDoc builds {_id, a, b} with $range corpus values (a number, a string/null/absent to exercise the
// non-numeric/null arg paths via a field-path argument).
func genRangeDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b"} {
		if v := genRangeField(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genRangeSpec applies $range to 2 or 3 args (start/end[/step]) → {r: {$range: [...]}}. Non-integral/non-
// numeric/null args ride free through the outcome-aware compareResults.
func genRangeSpec(t *rapid.T) bson.D {
	args := bson.A{genRangeArg(t), genRangeArg(t)}
	if rapid.Bool().Draw(t, "range3") {
		args = append(args, genRangeArg(t))
	}
	return bD(bE("r", bD(bE("$range", args))))
}

// TestDiffRangeRegions is the §11.5 run-them-all differential for $range, reading the byteExact "int/long"
// region from catalogue.RangePartitions and replacing the deleted TestDiffRangeRapid.
func TestDiffRangeRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	parts := catalogue.RangePartitions()
	for _, bind := range rangeRegionBindings {
		region, ok := regionByName(parts["$range"], bind.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in $range partition", bind.label, bind.region)
		}
		spec := compareSpecForRegion(t, region)
		t.Run(bind.label, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				clearColl(t, b, coll)
				n := rapid.IntRange(1, 4).Draw(t, "ndocs")
				docs := make([]bson.Raw, n)
				for i := range docs {
					docs[i] = genRangeDoc(t, i)
				}
				insertBoth(t, b, coll, docs)
				pipeline := bson.A{
					bD(bE("$sort", bD(bE("_id", 1)))),
					bD(bE("$project", genRangeSpec(t))),
				}
				cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
				compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
			})
		})
	}
}
