package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// --- the generator⊆Domain honesty registries (docs/design/surface.md §3.1, domain-algebra.md §5) ---

// valueLevelRun binds a VALUE-LEVEL (ClassifierToken) region run to its full argument-tuple generator — the
// single SOURCE the conformance differential lowers to a $project spec (rangeArgsSpec) AND the honesty meta-test
// reads directly. Positional / multi-arg validity (e.g. $range's rangeValid) is expressed as the whole tuple.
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

// kindRegionRun binds a symmetric KIND (KindSet) region run to its single operand SOURCE — the source
// regionFieldDoc derives the run's corpus from AND the honesty meta-test asserts stays inside the region's
// KindSet Domain. The region is symmetric (every operand the same kind set), so checking one representative
// operand confirms the source; a multi-operand doc fills each field from the same source.
type kindRegionRun struct {
	family, label, atom, region string
	operand                     func(*rapid.T) value.Value
}

func kindRegionRuns() []kindRegionRun {
	return []kindRegionRun{
		{family: "math", label: "exact int-long-double", atom: "$abs", region: "int/long/double", operand: genMathNum},
		{family: "math", label: "exact decimal", atom: "$abs", region: "decimal", operand: genDecMathNum},
		{family: "math", label: "transcendental int-long-double", atom: "$exp", region: "int/long/double", operand: genMathNum},
		{family: "math", label: "trig int-long-double", atom: "$sin", region: "int/long/double", operand: genTrigNum},
		{family: "math", label: "null", atom: "$abs", region: "null", operand: genMathNullishV},
		{family: "math", label: "non-numeric error", atom: "$abs", region: "non-numeric error", operand: genNonNumeric},
		{family: "bitwise", label: "int/long", atom: "$bitAnd", region: "int/long", operand: genBitIntLong},
		{family: "bitwise", label: "null", atom: "$bitAnd", region: "null", operand: genBitNullishV},
		{family: "bitwise", label: "non-integer error", atom: "$bitAnd", region: "non-integer error", operand: genBitNonInteger},
	}
}

// regionForRun resolves a run's spine Region from the family registry (the partition for its representative atom,
// by region name). Panics on a run that names no declared region — a wiring error.
func regionForRun(family, atom, region string) surface.Region {
	for _, fam := range regionFamilies() {
		if fam.name != family {
			continue
		}
		for _, r := range fam.parts[atom].Regions {
			if r.Name == region {
				return r
			}
		}
	}
	panic("mongotest: run names no declared region: " + family + "/" + atom + "/" + region)
}

// honestyCase is one region run's contribution to the generator⊆Domain proof: its region and a generator of the
// argument tuple the run feeds the atom — value-level runs supply the full tuple, kind runs one operand wrapped
// as a 1-tuple (regionPred over a KindSet checks every element, so one representative confirms the source).
type honestyCase struct {
	label  string
	region surface.Region
	inputs func(*rapid.T) []value.Value
}

func honestyCases() []honestyCase {
	var cs []honestyCase
	for _, v := range valueLevelRuns() {
		cs = append(cs, honestyCase{v.family + "/" + v.label, regionForRun(v.family, v.atom, v.region), v.tupleGen})
	}
	for _, k := range kindRegionRuns() {
		op := k.operand
		cs = append(cs, honestyCase{
			label:  k.family + "/" + k.label,
			region: regionForRun(k.family, k.atom, k.region),
			inputs: func(t *rapid.T) []value.Value { return []value.Value{op(t)} },
		})
	}
	return cs
}

// TestRegionRunGeneratorsHonest enforces §3.1 honesty as a TEST rather than a convention (docs/design/domain-
// algebra.md §5): every argument tuple a region run GENERATES must satisfy that region's Domain predicate
// (regionPred). A generator that drifts from its region's claim — a "valid" $range run emitting a step-0 tuple,
// a math "int/long/double" run emitting a decimal — fails here. Because the differential derives the SAME source
// this asserts over (regionFieldDoc for kind runs, rangeArgsSpec for value-level), the generator's input and the
// region's Domain claim cannot diverge — the teeth every region run otherwise lacks (convention-linked).
func TestRegionRunGeneratorsHonest(t *testing.T) {
	for _, c := range honestyCases() {
		pred := regionPred(c.region)
		t.Run(c.label, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				in := c.inputs(t)
				if !pred(in) {
					t.Fatalf("%s: generated input %v is NOT in region %q's Domain — the generator drifted from its §3.1 claim",
						c.label, in, c.region.Name)
				}
			})
		})
	}
}

// TestRegionRunSourcesTiedToSpine pins both honesty registries to the spine so they cannot drift: every entry
// keys a real region run (regionRuns) and names a region whose Domain matches the registry's form —
// valueLevelRuns → ClassifierToken (value-level), kindRegionRuns → KindSet (symmetric kind). A typo'd
// family/label/region, or a registry/region-form mismatch, fails here.
func TestRegionRunSourcesTiedToSpine(t *testing.T) {
	runs := map[[2]string]bool{}
	for r := range regionRuns() {
		runs[[2]string{r.family, r.run.label}] = true
	}
	check := func(family, label, atom, region string, wantClassifier bool) {
		if !runs[[2]string{family, label}] {
			t.Errorf("%s/%s is not a declared region run", family, label)
		}
		dom := regionForRun(family, atom, region).Domain
		if _, ok := dom.(surface.ClassifierToken); wantClassifier && !ok {
			t.Errorf("%s/%s region %q: want ClassifierToken Domain, got %T", family, label, region, dom)
		}
		if _, ok := dom.(surface.KindSet); !wantClassifier && !ok {
			t.Errorf("%s/%s region %q: want KindSet Domain, got %T", family, label, region, dom)
		}
	}
	for _, v := range valueLevelRuns() {
		check(v.family, v.label, v.atom, v.region, true)
	}
	for _, k := range kindRegionRuns() {
		check(k.family, k.label, k.atom, k.region, false)
	}
}
