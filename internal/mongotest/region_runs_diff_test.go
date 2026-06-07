//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// regionRunGen is the conformance half of a region-run: the corpus generators that drive the live differential
// for the run identified by (family, label) in regionFamilies. genDoc builds one corpus doc; genSpec builds the
// $project applying the region's operators; ndocs caps the per-check corpus size (default 8 when zero).
type regionRunGen struct {
	family  string
	label   string
	ndocs   int
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
}

// regionRunGens attaches each region-run's corpus generators, joined to regionFamilies by (family, label) and
// pinned 1:1 by TestRegionRunGenBijection. It GROWS with regionFamilies as families migrate.
func regionRunGens() []regionRunGen {
	return []regionRunGen{
		{"math", "exact int-long-double", 8, genMathDoc, genMathSpecExact},
		{"math", "exact decimal", 8, genDecMathDoc, genDecMathSpec},
		{"math", "transcendental int-long-double", 8, genMathDoc, genMathSpecTranscendental},
		{"math", "trig int-long-double", 8, genTrigDoc, genTrigSpec},
		{"arith", "decimal byte-exact", 8, genDecArithDoc, genDecArithSpec},
		{"typeOp", "any type", 6, genTypeOpDoc, genTypeOpSpec},
		{"bitwise", "int/long", 6, genBitwiseDoc, genBitwiseSpec},
		{"arrayOp", "array", 6, genArrayOpDoc, genArrayOpSpec},
		{"reduce", "array", 5, genReduceDoc, genReduceSpec},
		{"mapFilter", "array", 8, genArrayAccessorDoc, genMapFilterSpec},
		{"stringConcat", "string", 6, genStringConcatDoc, genStringConcatSpec},
		{"stringCase", "string-coercible", 6, genStringCaseDoc, genStringCaseSpec},
		{"dateExtract", "date", 6, genDateExtractDoc, genDateExtractSpec},
	}
}

// regionByName returns the named region of a partition.
func regionByName(p surface.Partition, name string) (surface.Region, bool) {
	for _, r := range p.Regions {
		if r.Name == name {
			return r, true
		}
	}
	return surface.Region{}, false
}

// compareSpecForRegion derives the differential compare from the region's spine compare strength. The three
// strengths every declared region uses; an unhandled one is a spine/driver mismatch and fails loudly.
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
		t.Fatalf("region %q: unsupported compare %q", r.Name, r.Compare)
		return compareSpec{}
	}
}

// TestDiffRegions is the single §11.5 run-them-all parity differential: for every region-run in regionFamilies
// it reads the declared region from the spine, runs that run's bound corpus generators over both backends, and
// applies the compare the spine declares — the one driver that collapses the ~36 per-family TestDiffXRegions
// (docs/design/surface.md §11 step 5, §12.3). A leading $sort fixes the stream so a content-dependent error
// code is deterministic.
func TestDiffRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	gens := map[[2]string]regionRunGen{}
	for _, g := range regionRunGens() {
		gens[[2]string{g.family, g.label}] = g
	}
	for _, fam := range regionFamilies() {
		t.Run(fam.name, func(t *testing.T) {
			for _, run := range fam.runs {
				g, ok := gens[[2]string{fam.name, run.label}]
				if !ok {
					t.Fatalf("no generator for region run %s/%s", fam.name, run.label)
				}
				region, ok := regionByName(fam.parts[run.atom], run.region)
				if !ok {
					t.Fatalf("%s/%s: region %q not declared in %s partition", fam.name, run.label, run.region, run.atom)
				}
				spec := compareSpecForRegion(t, region)
				ndocs := g.ndocs
				if ndocs == 0 {
					ndocs = 8
				}
				t.Run(run.label, func(t *testing.T) {
					rapid.Check(t, func(t *rapid.T) {
						clearColl(t, b, coll)
						n := rapid.IntRange(1, ndocs).Draw(t, "ndocs")
						docs := make([]bson.Raw, n)
						for i := range docs {
							docs[i] = g.genDoc(t, i)
						}
						insertBoth(t, b, coll, docs)
						pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", g.genSpec(t)))}
						cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
						compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
					})
				})
			}
		})
	}
}

// TestRegionRunGenBijection pins that every region-run in regionFamilies has exactly one conformance generator
// in regionRunGens and vice versa — the per-run deletion signal the collapse would otherwise lose (the §11.4d
// RunnerDef↔runner bijection analog).
func TestRegionRunGenBijection(t *testing.T) {
	metas := map[[2]string]bool{}
	for _, fam := range regionFamilies() {
		for _, run := range fam.runs {
			k := [2]string{fam.name, run.label}
			if metas[k] {
				t.Errorf("duplicate region-run meta %v", k)
			}
			metas[k] = true
		}
	}
	gens := map[[2]string]bool{}
	for _, g := range regionRunGens() {
		k := [2]string{g.family, g.label}
		if gens[k] {
			t.Errorf("duplicate region-run gen %v", k)
		}
		gens[k] = true
	}
	for k := range metas {
		if !gens[k] {
			t.Errorf("region-run %v has a meta but no generator", k)
		}
	}
	for k := range gens {
		if !metas[k] {
			t.Errorf("region-run %v has a generator but no meta", k)
		}
	}
}
