package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// typeOpExprOps are the type-inspection operators driven by the "any type" region (the family's operator
// set; the spine owns the region, mongotest owns the generators — docs/design/surface.md §3.1).
var typeOpExprOps = []string{"$type", "$isArray", "$isNumber", "$binarySize", "$bsonSize"}

// genAnyTypeOperand roams the type-op region's claimed operand domain — one value of each OperandKind
// (int/long/double/decimal/nullish/other) drawn uniformly so the §3.1 coverage proof has teeth on every
// kind. It is the hermetic coverage analog of the conformance differential's operand corpus (genValue),
// whose kind range it covers; the "other" arm stands in for every non-numeric, non-nullish BSON type.
func genAnyTypeOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "tk") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "ti"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "tl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "td")
	case 4:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"x", "abc", ""}).Draw(t, "ts")) // an "other" (non-numeric) kind
	}
}

// typeOpRegionBinding ties the type-op parity region (named on the spine, catalogue.TypeOpPartitions) to the
// per-region differential subtest that proves it — the same join as math/arith (§11.5).
type typeOpRegionBinding struct {
	label  string // the TestDiffTypeOpRegions subtest name
	ops    []string
	region string // the spine region name within the family's partition
}

// typeOpRegionBindings is the spine-driven binding for the type-op parity region: the single byteExact
// "any type" region, run over the five type-inspection operators.
func typeOpRegionBindings() []typeOpRegionBinding {
	return []typeOpRegionBinding{
		{label: "any type", ops: typeOpExprOps, region: "any type"},
	}
}

func typeOpRegionEvidenceLabel(binding string) string { return "TestDiffTypeOpRegions/" + binding }

// addTypeOpRegionEvidence binds each type-op parity row to its region differential (TestDiffTypeOpRegions).
func addTypeOpRegionEvidence(m map[string][]string) {
	for _, b := range typeOpRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], typeOpRegionEvidenceLabel(b.label))
		}
	}
}

// TestTypeOpPartitionConsistency pins that every type-op atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). The type-op partitions are single-region (one full-kind concern), so
// this is trivially satisfied; the strength-nesting mechanism it runs is exercised non-trivially by the
// multi-region math partitions.
func TestTypeOpPartitionConsistency(t *testing.T) {
	parts := catalogue.TypeOpPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.TypeOpPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestTypeOpPartitionCoverage is the §8 coverage proof for the type-op family: a generator roams the "any
// type" region's claimed operand domain (every OperandKind) and every sampled operand's kind is claimed by at
// least one region — no gaps. Dropping a kind from the region (anyTypeKinds) would (correctly) fail here,
// the model demanding the next region be declared.
func TestTypeOpPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.TypeOpPartitions() {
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

// TestTypeOpRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the type-op
// region bindings name is a declared exprParity row (matching runner), and every declared type-op exprParity
// row is covered by exactly one binding.
func TestTypeOpRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range typeOpRegionBindings() {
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
	// Every exprParity row the type-op region driver owns (a type-op atom from the spine partitions) must be
	// covered. Rows other partitions own are covered by their own region runs.
	owned := map[string]bool{}
	for name := range catalogue.TypeOpPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: type-op parity row driven by no region run", describeSurface(row))
		}
	}
}
