package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// mapFilterExprOps are the array loop operators driven by the "array" region.
var mapFilterExprOps = []string{"$map", "$filter"}

// genMapFilterOperand roams the $map/$filter input region's claimed domain — an array (logicalOrdered
// success, OperandOther), an int or non-array "other" (→ argument error, rides free), and null (→ null) —
// one value of each claimed kind so the §3.1 coverage proof has teeth. Hermetic coverage analog of the
// conformance corpus generator (genArrayAccessorDoc's "arr" field).
func genMapFilterOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "mfk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "mfi")))
	case 1:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}

// mapFilterRegionBinding ties the $map/$filter parity region (catalogue.MapFilterPartitions) to the
// per-region differential subtest that proves it (§11.5).
type mapFilterRegionBinding struct {
	label  string
	ops    []string
	region string
}

// mapFilterRegionBindings is the spine-driven binding for the $map/$filter parity region: the single
// logicalOrdered "array" region, run over $map/$filter.
func mapFilterRegionBindings() []mapFilterRegionBinding {
	return []mapFilterRegionBinding{
		{label: "array", ops: mapFilterExprOps, region: "array"},
	}
}

func mapFilterRegionEvidenceLabel(binding string) string {
	return "TestDiffMapFilterRegions/" + binding
}

// addMapFilterRegionEvidence binds each $map/$filter parity row to its region differential.
func addMapFilterRegionEvidence(m map[string][]string) {
	for _, b := range mapFilterRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], mapFilterRegionEvidenceLabel(b.label))
		}
	}
}

// TestMapFilterPartitionConsistency pins that every $map/$filter atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). Single-region, so trivially satisfied.
func TestMapFilterPartitionConsistency(t *testing.T) {
	parts := catalogue.MapFilterPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.MapFilterPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestMapFilterPartitionCoverage is the §8 coverage proof: a generator roams the "array" region's claimed
// input domain and every sampled operand's kind is claimed — no gaps. Dropping a kind would fail here.
func TestMapFilterPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.MapFilterPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genMapFilterOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestMapFilterRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways.
func TestMapFilterRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range mapFilterRegionBindings() {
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
	for name := range catalogue.MapFilterPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: $map/$filter parity row driven by no region run", describeSurface(row))
		}
	}
}
