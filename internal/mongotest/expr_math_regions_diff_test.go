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

// mathRegionRun is the conformance realization of one math parity region (docs/design/surface.md §3.1,
// §11.5): a spine-declared region (its name + compare come from catalogue.ExprPartitions) bound to a
// mongotest generator pair — the operand-corpus doc generator and the $project spec generator. The driver
// runs them all; the compare is derived from the spine, not hand-declared.
type mathRegionRun struct {
	binding mathRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

func regionByName(p surface.Partition, name string) (surface.Region, bool) {
	for _, r := range p.Regions {
		if r.Name == name {
			return r, true
		}
	}
	return surface.Region{}, false
}

// genDecMathDoc builds {_id, n} with a decimal operand for the decimal math region.
func genDecMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genDecMathNum(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// mathRegionRuns binds each spine-declared math parity region (mathRegionBindings) to its mongotest
// generators. The region — and thus the compare the differential applies — is read from
// catalogue.ExprPartitions; only the operand corpus and the op-application spec are mongotest's.
func mathRegionRuns(t *testing.T) []mathRegionRun {
	t.Helper()
	parts := catalogue.ExprPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"exact int-long-double":          {"$abs", genMathDoc, genMathSpecExact},
		"exact decimal":                  {"$abs", genDecMathDoc, genDecMathSpec},
		"transcendental int-long-double": {"$exp", genMathDoc, genMathSpecTranscendental},
		"trig int-long-double":           {"$sin", genTrigDoc, genTrigSpec},
	}
	var runs []mathRegionRun
	for _, b := range mathRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for math region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, mathRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// compareSpecForRegion derives the differential compare from the region's spine compare strength.
func compareSpecForRegion(t *testing.T, r surface.Region) compareSpec {
	t.Helper()
	switch r.Compare {
	case surface.CompareLogicalOrdered:
		return logicalSpec()
	case surface.CompareByteExact:
		return byteExactSpec()
	case surface.CompareBoundedDoubleApprox:
		return boundedDoubleApproxSpec("r")
	default:
		t.Fatalf("math region %q: unsupported compare %q", r.Name, r.Compare)
		return compareSpec{}
	}
}

// TestDiffMathRegions is the §11.5 run-them-all differential for the math families: it reads each parity
// region from the spine (catalogue.ExprPartitions), runs that region's bound generator over both backends,
// and applies the compare the spine declares for the region — replacing the four hand-narrowed per-mode
// tests (TestDiffMathExactRapid / TestDiffDecimalMathRapid / TestDiffMathRapid / TestDiffTrigRapid) with one
// spine-driven driver. A leading $sort fixes the stream so a content-dependent error code is deterministic.
func TestDiffMathRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range mathRegionRuns(t) {
		run := run
		t.Run(run.binding.label, func(t *testing.T) {
			spec := compareSpecForRegion(t, run.region)
			rapid.Check(t, func(t *rapid.T) {
				clearColl(t, b, coll)
				n := rapid.IntRange(1, 8).Draw(t, "ndocs")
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
