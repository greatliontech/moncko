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

// stringConcatRegionRun is the conformance realization of one string-required parity region (§3.1, §11.5):
// a spine-declared region (name + compare from catalogue.StringConcatPartitions) bound to the corpus +
// $project-spec generators. The compare is derived from the spine.
type stringConcatRegionRun struct {
	binding stringConcatRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genStringConcatDoc builds {_id, a, b, c} where each field is a string corpus value (string incl. multibyte
// UTF-8, int/bool → non-string error, null/missing → null).
func genStringConcatDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genStrFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genStringConcatSpec applies a string-required op → {r: expr}. $concat is variadic (0..3 operands); $strLen*
// are unary. A non-string operand or nullish rides free through the outcome-aware compareResults.
func genStringConcatSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringConcatExprOps).Draw(t, "strop")
	var expr any
	if op == "$concat" {
		expr = bD(bE(op, bson.A(rapid.SliceOfN(rapid.Custom(genStrOperand), 0, 3).Draw(t, "nops"))))
	} else {
		expr = bD(bE(op, genStrOperand(t)))
	}
	return bD(bE("r", expr))
}

// stringConcatRegionRuns binds each spine-declared string-required parity region to its mongotest generators.
func stringConcatRegionRuns(t *testing.T) []stringConcatRegionRun {
	t.Helper()
	parts := catalogue.StringConcatPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"string": {"$concat", genStringConcatDoc, genStringConcatSpec},
	}
	var runs []stringConcatRegionRun
	for _, b := range stringConcatRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for string-required region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, stringConcatRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffStringConcatRegions is the §11.5 run-them-all differential for the string-required family: it reads
// each parity region from the spine (catalogue.StringConcatPartitions), runs that region's bound generator
// over both backends, and applies the spine-declared compare — replacing the hand-rolled
// TestDiffStringLenConcatRapid. A leading $sort makes a content-dependent error code deterministic.
func TestDiffStringConcatRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range stringConcatRegionRuns(t) {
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
