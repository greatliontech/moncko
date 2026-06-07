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

// typeOpRegionRun is the conformance realization of one type-op parity region (docs/design/surface.md §3.1,
// §11.5): a spine-declared region (its name + compare from catalogue.TypeOpPartitions) bound to the
// operand-corpus + $project-spec generators. The compare is derived from the spine. (Per-family form pending
// migration to the generic region_runs registry.)
type typeOpRegionRun struct {
	binding typeOpRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genTypeOpDoc builds {_id, a, b, c, d} with ~83% field presence (so a missing operand, → "missing"/null, is
// exercised), each field an arbitrary-typed value (the full genValue space, incl. subdocuments/arrays/
// BinData) — the type-inspection corpus.
func genTypeOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c", "d"} {
		if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present
			d.Set(f, genValue(2).Draw(t, "v_"+f))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genTypeOpSpec applies a type-inspection op to a field path, a missing path ($nope), or the whole document
// ($$ROOT) → {r: {op: operand}}. $type/$isArray/$isNumber are total; $binarySize (else 51276) and $bsonSize
// (else 31393) reject the kinds they cannot size and a missing operand yields a defined result — the error
// and null outcomes ride free through the outcome-aware compareResults.
func genTypeOpSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(typeOpExprOps).Draw(t, "top")
	operand := rapid.SampledFrom([]any{"$a", "$b", "$c", "$d", "$nope", "$$ROOT"}).Draw(t, "toperand")
	return bD(bE("r", bD(bE(op, operand))))
}

// typeOpRegionRuns binds each spine-declared type-op parity region (typeOpRegionBindings) to its mongotest
// generators. The region — and thus the compare — is read from catalogue.TypeOpPartitions.
func typeOpRegionRuns(t *testing.T) []typeOpRegionRun {
	t.Helper()
	parts := catalogue.TypeOpPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"any type": {"$type", genTypeOpDoc, genTypeOpSpec},
	}
	var runs []typeOpRegionRun
	for _, b := range typeOpRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for type-op region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, typeOpRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffTypeOpRegions is the §11.5 run-them-all differential for the type-inspection family: it reads each
// parity region from the spine (catalogue.TypeOpPartitions), runs that region's bound generator over both
// backends, and applies the compare the spine declares — replacing the hand-rolled TestDiffTypeOpsRapid with
// a spine-driven driver. A leading $sort fixes the stream so a content-dependent error code is deterministic.
func TestDiffTypeOpRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range typeOpRegionRuns(t) {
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
