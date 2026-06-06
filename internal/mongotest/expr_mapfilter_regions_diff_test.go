//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// mapFilterRegionRun is the conformance realization of the $map/$filter parity region (§3.1, §11.5): a
// spine-declared region (name + compare from catalogue.MapFilterPartitions) bound to the corpus + spec
// generators. The compare is derived from the spine (logicalOrdered → logicalSpec).
type mapFilterRegionRun struct {
	binding mapFilterRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// mapFilterRegionRuns binds the spine-declared $map/$filter parity region to its mongotest generators —
// genArrayAccessorDoc (the array-or-not corpus) and genMapFilterSpec (the $map/$filter spec incl. the
// deliberately-invalid parse-error specs).
func mapFilterRegionRuns(t *testing.T) []mapFilterRegionRun {
	t.Helper()
	parts := catalogue.MapFilterPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"array": {"$map", genArrayAccessorDoc, genMapFilterSpec},
	}
	var runs []mapFilterRegionRun
	for _, b := range mapFilterRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for $map/$filter region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, mapFilterRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffMapFilterRegions is the §11.5 run-them-all differential for $map/$filter: it reads the parity
// region from the spine (catalogue.MapFilterPartitions), runs the bound generator over both backends, and
// applies the spine-declared compare (logicalOrdered) — replacing the hand-rolled TestDiffMapFilterRapid. A
// leading $sort makes a content-dependent error code deterministic.
func TestDiffMapFilterRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range mapFilterRegionRuns(t) {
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
