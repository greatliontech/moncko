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

// arithRegionRun is the conformance realization of one arithmetic parity region (docs/design/surface.md
// §3.1, §11.5): a spine-declared region (its name + compare from catalogue.ArithPartitions) bound to a
// mongotest generator pair — the operand-corpus doc generator and the $project spec generator. The driver
// runs them all; the compare is derived from the spine, not hand-declared.
type arithRegionRun struct {
	binding arithRegionBinding
	region  surface.Region
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// genDecArithDoc builds {_id, a, b} where a roams decimal/int/long (genDecArithNum) and b is always a
// decimal, so every op promotes to a byte-comparable decimal result — the byteExact region's widened
// boundary (doubles are excluded; see genDecArithNum).
func genDecArithDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", genDecArithNum(t))
	d.Set("b", rapid.SampledFrom(decimalSamples).Draw(t, "bdec"))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genDecArithSpec applies a decimal arithmetic op (byte-exact set) to [$a, $b] → {r: {op: [$a,$b]}}.
func genDecArithSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(exprDecimalArithByteExactOps).Draw(t, "dop")
	return bD(bE("r", bD(bE(op, bson.A{"$a", "$b"}))))
}

// arithRegionRuns binds each spine-declared arithmetic parity region (arithRegionBindings) to its mongotest
// generators. The region — and thus the compare the differential applies — is read from
// catalogue.ArithPartitions; only the operand corpus and the op-application spec are mongotest's.
func arithRegionRuns(t *testing.T) []arithRegionRun {
	t.Helper()
	parts := catalogue.ArithPartitions()
	type gen struct {
		atom    string
		genDoc  func(*rapid.T, int) bson.Raw
		genSpec func(*rapid.T) bson.D
	}
	gens := map[string]gen{
		"decimal byte-exact": {"$add", genDecArithDoc, genDecArithSpec},
	}
	var runs []arithRegionRun
	for _, b := range arithRegionBindings() {
		g, ok := gens[b.label]
		if !ok {
			t.Fatalf("no generator binding for arith region run %q", b.label)
		}
		region, ok := regionByName(parts[g.atom], b.region)
		if !ok {
			t.Fatalf("%s: region %q not declared in %s partition", b.label, b.region, g.atom)
		}
		runs = append(runs, arithRegionRun{binding: b, region: region, genDoc: g.genDoc, genSpec: g.genSpec})
	}
	return runs
}

// TestDiffArithRegions is the §11.5 run-them-all differential for the arithmetic family: it reads each parity
// region from the spine (catalogue.ArithPartitions), runs that region's bound generator over both backends,
// and applies the compare the spine declares for the region — replacing the hand-narrowed
// TestDiffDecimalArithBytesRapid with a spine-driven driver. A leading $sort fixes the stream so a
// divide/mod-by-zero error code is deterministic.
func TestDiffArithRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	for _, run := range arithRegionRuns(t) {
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
