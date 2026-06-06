package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// arrayOpExprOps are the byteExact array operators driven by the "array" region.
var arrayOpExprOps = []string{"$reverseArray", "$slice", "$indexOfArray"}

// genArrayOpOperand roams the array region's claimed operand domain — an array (byteExact success, lands in
// OperandOther), int/long/double and a non-array "other" (→ error, ride free), and null (→ null) — one value
// of each numericKind drawn so the §3.1 coverage proof has teeth on every claimed kind. It is the hermetic
// coverage analog of the conformance corpus generator (genSetFieldV); decimal is deliberately absent (the
// corpus emits none).
func genArrayOpOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "aok") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "aoi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "aol")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "aod")))
	case 3:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}

// arrayOpRegionBinding ties the array parity region (named on the spine, catalogue.ArrayOpPartitions) to the
// per-region differential subtest that proves it (§11.5).
type arrayOpRegionBinding struct {
	label  string
	ops    []string
	region string
}

// arrayOpRegionBindings is the spine-driven binding for the array parity region: the single byteExact
// "array" region, run over $reverseArray/$slice/$indexOfArray.
func arrayOpRegionBindings() []arrayOpRegionBinding {
	return []arrayOpRegionBinding{
		{label: "array", ops: arrayOpExprOps, region: "array"},
	}
}

func arrayOpRegionEvidenceLabel(binding string) string { return "TestDiffArrayOpRegions/" + binding }

// addArrayOpRegionEvidence binds each array parity row to its region differential (TestDiffArrayOpRegions).
func addArrayOpRegionEvidence(m map[string][]string) {
	for _, b := range arrayOpRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], arrayOpRegionEvidenceLabel(b.label))
		}
	}
}

// TestArrayOpPartitionConsistency pins that every array-op atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). Single-region, so trivially satisfied; the strength-nesting mechanism
// is exercised non-trivially by the multi-region math partitions.
func TestArrayOpPartitionConsistency(t *testing.T) {
	parts := catalogue.ArrayOpPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.ArrayOpPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestArrayOpPartitionCoverage is the §8 coverage proof for the array-op family: a generator roams the
// "array" region's claimed operand domain (numericKinds) and every sampled operand's kind is claimed — no
// gaps. Dropping a kind from the region would (correctly) fail here.
func TestArrayOpPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.ArrayOpPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genArrayOpOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestArrayOpRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the
// array-op region bindings name is a declared exprParity row, and every declared array-op exprParity row is
// covered by exactly one binding.
func TestArrayOpRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range arrayOpRegionBindings() {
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
	owned := map[string]bool{}
	for name := range catalogue.ArrayOpPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: array-op parity row driven by no region run", describeSurface(row))
		}
	}
}
