package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// bitwiseExprOps are the integer bitwise operators driven by the "int/long" region.
var bitwiseExprOps = []string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}

// genBitwiseOperand roams the bitwise region's claimed operand domain — int/long (byteExact success), double
// (→ TypeMismatch, rides free), null (→ null), and a non-numeric "other" (→ error, rides free) — one value
// of each numericKind drawn uniformly so the §3.1 coverage proof has teeth on every claimed kind. It is the
// hermetic coverage analog of the conformance corpus generator (genBitFieldV); decimal is deliberately
// absent (the differential corpus emits none, so the region does not claim it).
func genBitwiseOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "bk") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "bi"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "bl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x") // an "other" (non-numeric) kind
	}
}

// bitwiseRegionBinding ties the bitwise parity region (named on the spine, catalogue.BitwisePartitions) to
// the per-region differential subtest that proves it — the same join as math/arith/type-op (§11.5).
type bitwiseRegionBinding struct {
	label  string
	ops    []string
	region string
}

// bitwiseRegionBindings is the spine-driven binding for the bitwise parity region: the single byteExact
// "int/long" region, run over the four bitwise operators.
func bitwiseRegionBindings() []bitwiseRegionBinding {
	return []bitwiseRegionBinding{
		{label: "int/long", ops: bitwiseExprOps, region: "int/long"},
	}
}

func bitwiseRegionEvidenceLabel(binding string) string { return "TestDiffBitwiseRegions/" + binding }

// addBitwiseRegionEvidence binds each bitwise parity row to its region differential (TestDiffBitwiseRegions).
func addBitwiseRegionEvidence(m map[string][]string) {
	for _, b := range bitwiseRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], bitwiseRegionEvidenceLabel(b.label))
		}
	}
}

// TestBitwisePartitionConsistency pins that every bitwise atom's partition is strength-consistent
// (docs/design/surface.md §3.1, §8). The bitwise partitions are single-region, so this is trivially
// satisfied; the strength-nesting mechanism it runs is exercised non-trivially by the multi-region math
// partitions.
func TestBitwisePartitionConsistency(t *testing.T) {
	parts := catalogue.BitwisePartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.BitwisePartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestBitwisePartitionCoverage is the §8 coverage proof for the bitwise family: a generator roams the
// "int/long" region's claimed operand domain (numericKinds) and every sampled operand's kind is claimed by at
// least one region — no gaps. Dropping a kind from the region would (correctly) fail here.
func TestBitwisePartitionCoverage(t *testing.T) {
	for name, p := range catalogue.BitwisePartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genBitwiseOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestBitwiseRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the
// bitwise region bindings name is a declared exprParity row, and every declared bitwise exprParity row is
// covered by exactly one binding.
func TestBitwiseRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range bitwiseRegionBindings() {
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
	for name := range catalogue.BitwisePartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: bitwise parity row driven by no region run", describeSurface(row))
		}
	}
}
