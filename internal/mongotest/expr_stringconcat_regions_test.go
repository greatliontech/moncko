package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// stringConcatExprOps are the string-required operators driven by the "string" region.
var stringConcatExprOps = []string{"$concat", "$strLenBytes", "$strLenCP"}

// genStringConcatOperand roams the string region's claimed operand domain — a string (byteExact success,
// OperandOther), an int (→ non-string error, rides free), and null (→ null) — one value of each claimed kind
// drawn so the §3.1 coverage proof has teeth. It is the hermetic coverage analog of the conformance corpus
// generator (genStrFieldV).
func genStringConcatOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "sck") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "sci")))
	case 1:
		return value.Null{}
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "日本語"}).Draw(t, "scs")) // OperandOther
	}
}

// stringConcatRegionBinding ties the string-required parity region (catalogue.StringConcatPartitions) to the
// per-region differential subtest that proves it (§11.5).
type stringConcatRegionBinding struct {
	label  string
	ops    []string
	region string
}

// stringConcatRegionBindings is the spine-driven binding for the string-required parity region: the single
// byteExact "string" region, run over $concat/$strLenBytes/$strLenCP.
func stringConcatRegionBindings() []stringConcatRegionBinding {
	return []stringConcatRegionBinding{
		{label: "string", ops: stringConcatExprOps, region: "string"},
	}
}

func stringConcatRegionEvidenceLabel(binding string) string {
	return "TestDiffStringConcatRegions/" + binding
}

// addStringConcatRegionEvidence binds each string-required parity row to its region differential.
func addStringConcatRegionEvidence(m map[string][]string) {
	for _, b := range stringConcatRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], stringConcatRegionEvidenceLabel(b.label))
		}
	}
}

// TestStringConcatPartitionConsistency pins that every string-required atom's partition is
// strength-consistent (docs/design/surface.md §3.1, §8). Single-region, so trivially satisfied.
func TestStringConcatPartitionConsistency(t *testing.T) {
	parts := catalogue.StringConcatPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.StringConcatPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestStringConcatPartitionCoverage is the §8 coverage proof: a generator roams the "string" region's claimed
// operand domain and every sampled operand's kind is claimed — no gaps. Dropping a kind would fail here.
func TestStringConcatPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.StringConcatPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genStringConcatOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestStringConcatRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways.
func TestStringConcatRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range stringConcatRegionBindings() {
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
	for name := range catalogue.StringConcatPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: string-required parity row driven by no region run", describeSurface(row))
		}
	}
}
