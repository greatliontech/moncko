package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// valueLevelRun binds a value-level (ClassifierToken) region run to its argument-tuple generator — the single
// SOURCE the conformance differential lowers to a $project spec (rangeArgsSpec) AND the generator⊆Domain
// honesty meta-test reads directly. It is the registry TestRegionRunGeneratorsHonest ranges; it GROWS as
// value-level families land ($range first). The (family, label) keys a real region run in regionFamilies, and
// the region it names carries a ClassifierToken Domain (pinned by TestValueLevelRunsAreClassifierRuns).
type valueLevelRun struct {
	family, label, atom, region string
	tupleGen                    func(*rapid.T) []value.Value
}

func valueLevelRuns() []valueLevelRun {
	return []valueLevelRun{
		{family: "range", label: "valid", atom: "$range", region: "valid", tupleGen: genRangeValidTuple},
		{family: "range", label: "invalid", atom: "$range", region: "invalid", tupleGen: genRangeInvalidTuple},
	}
}

// regionForValueLevelRun resolves a value-level run's spine Region from the family registry (the partition for
// its representative atom, by region name). Panics on a run that names no declared region — a wiring error.
func regionForValueLevelRun(v valueLevelRun) surface.Region {
	for _, fam := range regionFamilies() {
		if fam.name != v.family {
			continue
		}
		for _, r := range fam.parts[v.atom].Regions {
			if r.Name == v.region {
				return r
			}
		}
	}
	panic("mongotest: value-level run names no declared region: " + v.family + "/" + v.atom + "/" + v.region)
}

// TestRegionRunGeneratorsHonest enforces §3.1 honesty as a TEST rather than a convention (docs/design/domain-
// algebra.md §5): every argument tuple a value-level region run GENERATES must satisfy that region's Domain
// predicate (regionPred). A generator that drifts from its region's claim — e.g. a "valid" run emitting a
// step-0 tuple, or an "invalid" run emitting an all-valid one — fails here. Because the differential lowers the
// SAME tuple this asserts over (rangeArgsSpec ∘ genRange*Tuple), the generator's input and the region's Domain
// claim cannot diverge — these are the teeth the value-level ClassifierToken closures (e.g. $range's rangeValid)
// otherwise lack (convention-linked, like every region whose generator⊆Domain check has not yet landed).
func TestRegionRunGeneratorsHonest(t *testing.T) {
	for _, v := range valueLevelRuns() {
		pred := regionPred(regionForValueLevelRun(v))
		t.Run(v.family+"/"+v.label, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				tup := v.tupleGen(t)
				if !pred(tup) {
					t.Fatalf("%s/%s: generated tuple %v is NOT in region %q's Domain — the generator drifted from its §3.1 claim",
						v.family, v.label, tup, v.region)
				}
			})
		})
	}
}

// TestValueLevelRunsAreClassifierRuns ties valueLevelRuns to the spine so the registry cannot drift: every entry
// keys a real region run (regionRuns) and names a region whose Domain is a ClassifierToken — the value-level
// form the honesty check is for (a KindSet region's honesty is already the §8 coverage proof, not this).
func TestValueLevelRunsAreClassifierRuns(t *testing.T) {
	runs := map[[2]string]bool{}
	for r := range regionRuns() {
		runs[[2]string{r.family, r.run.label}] = true
	}
	for _, v := range valueLevelRuns() {
		if !runs[[2]string{v.family, v.label}] {
			t.Errorf("value-level run %s/%s is not a declared region run", v.family, v.label)
		}
		if _, ok := regionForValueLevelRun(v).Domain.(surface.ClassifierToken); !ok {
			t.Errorf("value-level run %s/%s region %q is not a ClassifierToken Domain", v.family, v.label, v.region)
		}
	}
}
