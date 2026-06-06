package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// reduceExprOps is the $reduce fold operator driven by the "array" region.
var reduceExprOps = []string{"$reduce"}

// genReduceOperand roams the $reduce input region's claimed operand domain — an array (byteExact success,
// OperandOther), an int/long/double or non-array "other" (→ 40080, rides free), and null (→ null) — one
// value of each numericKind so the §3.1 coverage proof has teeth. Hermetic coverage analog of the
// conformance input generator (the corpus array field + genSetScalarB/genSetScalarArrayB constants).
func genReduceOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "rok") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "roi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "rol")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "rod")))
	case 3:
		return value.Null{}
	default:
		return value.Array([]value.Value{value.Int32(1), value.Int32(2)}) // the success case → OperandOther
	}
}

// reduceRegionBinding ties the $reduce parity region (catalogue.ReducePartitions) to the per-region
// differential subtest that proves it (§11.5).
type reduceRegionBinding struct {
	label  string
	ops    []string
	region string
}

// reduceRegionBindings is the spine-driven binding for the $reduce parity region: the single byteExact
// "array" region.
func reduceRegionBindings() []reduceRegionBinding {
	return []reduceRegionBinding{
		{label: "array", ops: reduceExprOps, region: "array"},
	}
}

func reduceRegionEvidenceLabel(binding string) string { return "TestDiffReduceRegions/" + binding }

// addReduceRegionEvidence binds the $reduce parity row to its region differential.
func addReduceRegionEvidence(m map[string][]string) {
	for _, b := range reduceRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], reduceRegionEvidenceLabel(b.label))
		}
	}
}

// TestReducePartitionConsistency pins that the $reduce partition is strength-consistent (docs/design/
// surface.md §3.1, §8). Single-region, so trivially satisfied.
func TestReducePartitionConsistency(t *testing.T) {
	parts := catalogue.ReducePartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.ReducePartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestReducePartitionCoverage is the §8 coverage proof: a generator roams the "array" region's claimed input
// domain and every sampled operand's kind is claimed — no gaps. Dropping a kind would fail here.
func TestReducePartitionCoverage(t *testing.T) {
	for name, p := range catalogue.ReducePartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genReduceOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestReduceRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways.
func TestReduceRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range reduceRegionBindings() {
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
	for name := range catalogue.ReducePartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: $reduce parity row driven by no region run", describeSurface(row))
		}
	}
}
