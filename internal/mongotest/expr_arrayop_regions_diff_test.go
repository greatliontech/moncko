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

// arrayOpRegionRun is the conformance realization of one array parity region (docs/design/surface.md §3.1,
// §11.5): a spine-declared region (name + compare from catalogue.ArrayOpPartitions) bound to the corpus +
// $project-spec generators. The compare is derived from the spine.
type arrayOpRegionRun struct {
	binding arrayOpRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genArrayOpDoc builds {_id, a, b, c} where each field is an array-op corpus value (usually an array of small
// cross-type scalars, sometimes a bare scalar/null/absent to exercise the non-array/null paths).
func genArrayOpDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genArrayOpSpec applies one of $reverseArray/$slice/$indexOfArray to an array operand (+ the op's index/
// count/search args) → {r: expr}. The op is drawn from arrayOpExprOps (so the differential's operator set
// matches the rows the bindings declare). Non-array operands and bad args ride free through the outcome-aware
// compareResults.
func genArrayOpSpec(t *rapid.T) bson.D {
	var expr bson.D
	switch rapid.SampledFrom(arrayOpExprOps).Draw(t, "aop") {
	case "$reverseArray":
		expr = bD(bE("$reverseArray", genArrayOperandB(t)))
	case "$slice":
		args := bson.A{genArrayOperandB(t), genSliceIntArg(t)}
		if rapid.Bool().Draw(t, "slice3") {
			args = append(args, genSliceIntArg(t))
		}
		expr = bD(bE("$slice", args))
	default: // $indexOfArray
		args := bson.A{genArrayOperandB(t), genSetScalarB(t)}
		if rapid.Bool().Draw(t, "idxStart") {
			args = append(args, genIdxArg(t))
			if rapid.Bool().Draw(t, "idxEnd") {
				args = append(args, genIdxArg(t))
			}
		}
		expr = bD(bE("$indexOfArray", args))
	}
	return bD(bE("r", expr))
}

// arrayOpRegionRuns binds each spine-declared array parity region (arrayOpRegionBindings) to its mongotest
// generators. The region — and thus the compare — is read from catalogue.ArrayOpPartitions.
func arrayOpRegionRuns(t *testing.T) []arrayOpRegionRun {
	t.Helper()
	parts := catalogue.ArrayOpPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"array": {"$reverseArray", genArrayOpDoc, genArrayOpSpec},
	}
	var runs []arrayOpRegionRun
	for _, b := range arrayOpRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for array-op region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, arrayOpRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffArrayOpRegions is the §11.5 run-them-all differential for the byteExact array family: it reads each
// parity region from the spine (catalogue.ArrayOpPartitions), runs that region's bound generator over both
// backends, and applies the compare the spine declares — replacing the hand-rolled TestDiffArrayOpsRapid. A
// leading $sort fixes the stream so a content-dependent error code is deterministic.
func TestDiffArrayOpRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range arrayOpRegionRuns(t) {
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
