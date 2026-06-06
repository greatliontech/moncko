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

// stringCaseRegionRun is the conformance realization of one string-case parity region (§3.1, §11.5): a
// spine-declared region (name + compare from catalogue.StringCasePartitions) bound to the corpus +
// $project-spec generators. The compare is derived from the spine.
type stringCaseRegionRun struct {
	binding stringCaseRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genStringCaseDoc builds {_id, a, b, c} where each field is a case corpus value (strings with mixed case +
// multibyte, int/long/double/decimal that coerce to a string, null/missing → "", and a bool → the 16007
// no-coercion error).
func genStringCaseDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genCaseFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genStringCaseSpec applies a string-case op → {r: expr}. $strcasecmp is binary; $toLower/$toUpper are
// unary. A bool operand errors (16007); numbers/decimal coerce; null/missing → "" — all riding free through
// the outcome-aware compareResults.
func genStringCaseSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringCaseExprOps).Draw(t, "caseop")
	var expr any
	if op == "$strcasecmp" {
		expr = bD(bE(op, bson.A{genStrOperand(t), genStrOperand(t)}))
	} else {
		expr = bD(bE(op, genStrOperand(t)))
	}
	return bD(bE("r", expr))
}

// stringCaseRegionRuns binds each spine-declared string-case parity region to its mongotest generators.
func stringCaseRegionRuns(t *testing.T) []stringCaseRegionRun {
	t.Helper()
	parts := catalogue.StringCasePartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"string-coercible": {"$toLower", genStringCaseDoc, genStringCaseSpec},
	}
	var runs []stringCaseRegionRun
	for _, b := range stringCaseRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for string-case region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, stringCaseRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffStringCaseRegions is the §11.5 run-them-all differential for the string-case family: it reads each
// parity region from the spine (catalogue.StringCasePartitions), runs that region's bound generator over both
// backends, and applies the spine-declared compare — replacing the hand-rolled TestDiffStringCaseRapid. A
// leading $sort makes a content-dependent error code deterministic.
func TestDiffStringCaseRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range stringCaseRegionRuns(t) {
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
