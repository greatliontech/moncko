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

// bitwiseRegionRun is the conformance realization of one bitwise parity region (docs/design/surface.md §3.1,
// §11.5): a spine-declared region (name + compare from catalogue.BitwisePartitions) bound to the corpus +
// $project-spec generators. The compare is derived from the spine.
type bitwiseRegionRun struct {
	binding bitwiseRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genBitwiseDoc builds {_id, a, b, c} where each field is a bitwise corpus value (int/long exercising the
// int∘int→int vs any-long→long rule, double → TypeMismatch, string/bool → error, null/missing → null).
func genBitwiseDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genBitFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genBitwiseSpec applies a bitwise op → {r: expr}. $bitNot is unary; $bitAnd/$bitOr/$bitXor are variadic
// (0..3 operands, folding from -1/0/0). A non-integer constant in a variadic run surfaces a merge-time
// TypeMismatch — the error parity rides free through the outcome-aware compareResults.
func genBitwiseSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(bitwiseExprOps).Draw(t, "bitop")
	var expr any
	if op == "$bitNot" {
		expr = bD(bE(op, genBitOperand(t)))
	} else {
		expr = bD(bE(op, bson.A(rapid.SliceOfN(rapid.Custom(genBitOperand), 0, 3).Draw(t, "nops"))))
	}
	return bD(bE("r", expr))
}

// bitwiseRegionRuns binds each spine-declared bitwise parity region (bitwiseRegionBindings) to its mongotest
// generators. The region — and thus the compare — is read from catalogue.BitwisePartitions.
func bitwiseRegionRuns(t *testing.T) []bitwiseRegionRun {
	t.Helper()
	parts := catalogue.BitwisePartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"int/long": {"$bitAnd", genBitwiseDoc, genBitwiseSpec},
	}
	var runs []bitwiseRegionRun
	for _, b := range bitwiseRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for bitwise region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, bitwiseRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffBitwiseRegions is the §11.5 run-them-all differential for the bitwise family: it reads each parity
// region from the spine (catalogue.BitwisePartitions), runs that region's bound generator over both backends,
// and applies the compare the spine declares — replacing the hand-rolled TestDiffBitwiseRapid. A leading
// $sort fixes the stream so a content-dependent error code is deterministic.
func TestDiffBitwiseRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range bitwiseRegionRuns(t) {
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
