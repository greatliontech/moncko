//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// reduceRegionRun is the conformance realization of the $reduce parity region (§3.1, §11.5): a spine-declared
// region (name + compare from catalogue.ReducePartitions) bound to the corpus + $project-spec generators.
type reduceRegionRun struct {
	binding reduceRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genReduceDoc builds {_id, a, b} where a is the fold-input field (array / nullish / non-array scalar) and b
// is a spare element used as an initialValue / element.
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

// reduceRegionRuns binds the spine-declared $reduce parity region to its mongotest generators.
func reduceRegionRuns(t *testing.T) []reduceRegionRun {
	t.Helper()
	parts := catalogue.ReducePartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"array": {"$reduce", genReduceDoc, genReduceSpec},
	}
	var runs []reduceRegionRun
	for _, b := range reduceRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for $reduce region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, reduceRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffReduceRegions is the §11.5 run-them-all differential for $reduce: it reads the parity region from
// the spine (catalogue.ReducePartitions), runs the bound generator over both backends, and applies the
// spine-declared compare — replacing the hand-rolled TestDiffReduceRapid. A leading $sort makes a
// content-dependent error code deterministic.
func TestDiffReduceRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range reduceRegionRuns(t) {
		run := run
		t.Run(run.binding.label, func(t *testing.T) {
			spec := compareSpecForRegion(t, run.region)
			rapid.Check(t, func(t *rapid.T) {
				clearColl(t, b, coll)
				n := rapid.IntRange(1, 5).Draw(t, "ndocs")
				docs := make([]bson.Raw, n)
				for i := range docs {
					docs[i] = run.genDoc(t, i)
				}
				insertBoth(t, b, coll, docs)
				pipeline := bson.A{
					bD(bE("$sort", bD(bE("_id", 1)))),
					bD(bE("$project", run.genSpec(t))),
				}
				cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
				compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
			})
		})
	}
}
