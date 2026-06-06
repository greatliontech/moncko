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

// dateExtractRegionRun is the conformance realization of one date-extractor parity region (§3.1, §11.5): a
// spine-declared region (name + compare from catalogue.DateExtractPartitions) bound to the corpus +
// $project-spec generators. The compare is derived from the spine.
type dateExtractRegionRun struct {
	binding dateExtractRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genDateExtractDoc builds {_id, a, b, c} with ~83% field presence (so a missing operand is exercised), each
// field a date corpus value (Date/Timestamp/ObjectID coerce to a date; non-date → 16006; null → null).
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

// dateExtractRegionRuns binds each spine-declared date-extractor parity region to its mongotest generators.
func dateExtractRegionRuns(t *testing.T) []dateExtractRegionRun {
	t.Helper()
	parts := catalogue.DateExtractPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"date": {"$year", genDateExtractDoc, genDateExtractSpec},
	}
	var runs []dateExtractRegionRun
	for _, b := range dateExtractRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for date-extractor region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, dateExtractRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffDateExtractRegions is the §11.5 run-them-all differential for the UTC date-component extractors: it
// reads each parity region from the spine (catalogue.DateExtractPartitions), runs that region's bound
// generator over both backends, and applies the spine-declared compare — replacing the hand-rolled
// TestDiffDateExtractorsRapid. A leading $sort makes a content-dependent error code deterministic.
func TestDiffDateExtractRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range dateExtractRegionRuns(t) {
		run := run
		t.Run(run.binding.label, func(t *testing.T) {
			spec := compareSpecForRegion(t, run.region)
			rapid.Check(t, func(t *rapid.T) {
				clearColl(t, b, coll)
				n := rapid.IntRange(1, 6).Draw(t, "ndocs")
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
