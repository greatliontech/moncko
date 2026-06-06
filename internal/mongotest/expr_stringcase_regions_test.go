package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"pgregory.net/rapid"
)

// stringCaseExprOps are the coercing string-case operators driven by the "string-coercible" region.
var stringCaseExprOps = []string{"$toLower", "$toUpper", "$strcasecmp"}

// stringCaseRegionBinding ties the string-case parity region (catalogue.StringCasePartitions) to the
// per-region differential subtest that proves it (§11.5).
type stringCaseRegionBinding struct {
	label  string
	ops    []string
	region string
}

// stringCaseRegionBindings is the spine-driven binding for the string-case parity region: the single
// byteExact "string-coercible" region, run over $toLower/$toUpper/$strcasecmp.
func stringCaseRegionBindings() []stringCaseRegionBinding {
	return []stringCaseRegionBinding{
		{label: "string-coercible", ops: stringCaseExprOps, region: "string-coercible"},
	}
}

func stringCaseRegionEvidenceLabel(binding string) string {
	return "TestDiffStringCaseRegions/" + binding
}

// addStringCaseRegionEvidence binds each string-case parity row to its region differential.
func addStringCaseRegionEvidence(m map[string][]string) {
	for _, b := range stringCaseRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], stringCaseRegionEvidenceLabel(b.label))
		}
	}
}

// TestStringCasePartitionConsistency pins that every string-case atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). Single-region, so trivially satisfied.
func TestStringCasePartitionConsistency(t *testing.T) {
	parts := catalogue.StringCasePartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.StringCasePartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestStringCasePartitionCoverage is the §8 coverage proof: a generator roams the "string-coercible"
// region's claimed operand domain (anyTypeKinds — these ops coerce every kind, only a bool erroring) and
// every sampled operand's kind is claimed — no gaps. Dropping a kind would fail here.
func TestStringCasePartitionCoverage(t *testing.T) {
	for name, p := range catalogue.StringCasePartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genAnyTypeOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestStringCaseRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways.
func TestStringCaseRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range stringCaseRegionBindings() {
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
	for name := range catalogue.StringCasePartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: string-case parity row driven by no region run", describeSurface(row))
		}
	}
}
