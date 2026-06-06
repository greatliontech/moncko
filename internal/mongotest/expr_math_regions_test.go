package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// operandKind classifies a value by the BSON-type class a math region's input characterization splits on
// (docs/design/surface.md §3.1) — the generic, type-based half of the §3.1 classifier. Value-level splits
// (a negative operand, a divergent double) are NOT kinds; they are absorbed by the region's outcome-aware
// compare and tightened by the widening pass.
func operandKind(v value.Value) surface.OperandKind {
	switch v.(type) {
	case value.Int32:
		return surface.OperandInt
	case value.Int64:
		return surface.OperandLong
	case value.Double:
		return surface.OperandDouble
	case value.Decimal:
		return surface.OperandDecimal
	case value.Null, nil:
		return surface.OperandNullish
	default:
		return surface.OperandOther
	}
}

// genMathOperand roams the WHOLE math input domain (the §11.5 widening pass): int32 / int64 / double /
// decimal / null / non-numeric. The §3.1 coverage meta-test asserts every sample is claimed by some region;
// the math partition's two regions cover it (decimal → the decimal region; everything else → the
// "int/long/double" region, whose claimed kinds widen to include nullish/other since its generator roams
// them and compareResults realizes the per-outcome guarantee). Widening this to a kind no region claims
// would (correctly) fail coverage — the model demanding the next region be declared.
func genMathOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "mk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "i")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-1000, 1000).Draw(t, "l")))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "d")
	case 4:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"x", "5", "nope"}).Draw(t, "s"))
	}
}

// mathRegionBinding ties a math parity region (named on the spine, catalogue.ExprPartitions) to the
// per-region differential subtest that proves it. The (region, compare) are the spine's; ops is the family's
// operator set (mongotest owns the generators, §3.1's generator+compare attachment). This is the §11.5
// inversion of the former hand-narrowed per-mode math evidence: the binding reads the region from the
// spine, and the conformance driver (TestDiffMathRegions) attaches the generators.
type mathRegionBinding struct {
	label  string // the TestDiffMathRegions subtest name
	ops    []string
	region string // the spine region name within the family's partition
}

// mathRegionBindings is the spine-driven binding for the math parity regions — the four run-them-all region
// generators. The decimal regions of the transcendental/trig families are fail-loud (not parity) and ride
// the failLoud runner, so they are not here. exact and transcendental share region NAMES but differ in
// compare (logicalOrdered vs boundedDoubleApprox), which the driver reads from the spine, not from here.
func mathRegionBindings() []mathRegionBinding {
	return []mathRegionBinding{
		{label: "exact int-long-double", ops: exprExactMathOps, region: "int/long/double"},
		{label: "exact decimal", ops: exprExactMathOps, region: "decimal"},
		{label: "transcendental int-long-double", ops: exprTranscendentalOps, region: "int/long/double"},
		{label: "trig int-long-double", ops: exprTrigOps, region: "int/long/double"},
	}
}

func mathRegionEvidenceLabel(binding string) string { return "TestDiffMathRegions/" + binding }

// addMathRegionEvidence binds each math parity row to its run-them-all region differential
// (TestDiffMathRegions): the §11.5 inversion replacing the former hand-narrowed per-mode math evidence.
// The evidence label comes from the per-region driver; the region/compare come from the spine.
func addMathRegionEvidence(m map[string][]string) {
	for _, b := range mathRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], mathRegionEvidenceLabel(b.label))
		}
	}
}

// mathRegionBoundedPaths supplies the bounded-double approximation path ("r", the driver's result field) for
// every math region row whose spine compare is boundedDoubleApprox — read from the spine, not hand-declared.
func mathRegionBoundedPaths() map[string][]string {
	rows := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		rows[row.Key()] = row
	}
	m := map[string][]string{}
	for _, b := range mathRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			if rows[key].Compare == surface.CompareBoundedDoubleApprox {
				m[key] = []string{"r"}
			}
		}
	}
	return m
}

// TestExprPartitionConsistency pins that every math expression atom's input-space partition is
// strength-consistent (docs/design/surface.md §3.1, §8): overlapping regions are strength-comparable. The
// math partitions are disjoint by kind, so this is trivially satisfied today — it exercises the mechanism the
// widening pass (decimal byteExact ⊂ approx) will rely on.
func TestExprPartitionConsistency(t *testing.T) {
	parts := catalogue.ExprPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.ExprPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestExprPartitionCoverage is the §8 coverage proof for the math families: a broad generator roams the
// WHOLE math input domain (int/long/double/decimal/null/non-numeric) and every sampled input's operand kind
// is claimed by at least one region of the atom's partition — no gaps. Widening genMathOperand to a kind no
// region claims would (correctly) fail here, the model demanding the next region be declared.
func TestExprPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.ExprPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genMathOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestMathRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the math
// region bindings name is a declared exprParity row (matching runner), and every declared math exprParity
// row is covered by exactly one binding. A math parity row that no region run drives — or a binding naming a
// non-existent row — fails here.
func TestMathRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range mathRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			row, ok := declared[key]
			if !ok || row.Evidence.Runner != surface.EvidenceExprParity {
				t.Fatalf("%s: binding names undeclared/non-parity row %q", b.label, key)
			}
			if prev := covered[key]; prev != "" {
				t.Fatalf("row %s driven by both %q and %q", describeSurface(row), prev, b.label)
			}
			covered[key] = b.label
		}
	}
	// Every exprParity row that the region driver owns (a math atom from the spine partitions) must be
	// covered. Rows ExprPartitions does not own (e.g. $add, owned by ArithPartitions) are covered by their
	// own region runs (TestArithRegionsCoverDeclaredParityRows).
	owned := map[string]bool{}
	for name := range catalogue.ExprPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: math parity row driven by no region run", describeSurface(row))
		}
	}
}
