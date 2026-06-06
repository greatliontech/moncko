package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// regionBinding ties a single-region expr family's parity region (named on the spine) to the per-region
// differential subtest that proves it (docs/design/surface.md §3.1, §11.5): label is the TestDiffXRegions
// subtest name, ops the family's operator set, region the spine region name. Shared by the §11.5 single-region
// expr families migrated after the hermetic meta-tests were generalized; the earlier-landed families
// (math/arith/type-op/bitwise/array-op/string/date-extract/reduce/map-filter) keep their own equivalent
// per-family binding types and meta-tests (left as-is; the end-state generalization retrofits them).
type regionBinding struct {
	label  string // the TestDiffXRegions subtest name
	ops    []string
	region string // the spine region name within the family's partition
}

// genNumericKindsOperand roams the numericKinds domain — int/long/double (success or ride-free per family),
// null (nullish), and a non-numeric string ("other") — one value of each kind drawn uniformly, for the §8
// coverage proof of any single-region family whose operand domain is numericKinds (no decimal). A family
// whose "other" success is specifically an array (e.g. $sortArray/$zip) still coverages here via the string
// "other" — coverage is kind-level, and array also maps to OperandOther.
func genNumericKindsOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "nko") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "nki"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "nkl"))
	case 2:
		return value.Double(genFloat(t))
	case 3:
		return value.Null{}
	default:
		return value.Str("x")
	}
}

// addRegionEvidence binds each (op, region) the bindings name to its region differential's evidence label
// (driver + "/" + binding label), for surfaceEvidence().
func addRegionEvidence(m map[string][]string, bindings []regionBinding, driver string) {
	for _, b := range bindings {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], driver+"/"+b.label)
		}
	}
}

// checkPartitionConsistency pins that every atom's partition in parts is strength-consistent (§3.1, §8):
// overlapping regions are strength-comparable. Single-region partitions satisfy it trivially; the mechanism
// is exercised non-trivially by the multi-region math partitions.
func checkPartitionConsistency(t *testing.T, parts map[string]surface.Partition) {
	t.Helper()
	if len(parts) == 0 {
		t.Fatal("empty partition map")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// checkPartitionCoverage is the §8 coverage proof: gen roams the claimed operand domain and every sampled
// operand's kind is claimed by at least one region of the atom's partition — no gaps. Dropping a claimed kind
// (so gen emits a kind no region claims) fails this, the model demanding the next region be declared.
func checkPartitionCoverage(t *testing.T, parts map[string]surface.Partition, gen func(*rapid.T) value.Value) {
	t.Helper()
	for name, p := range parts {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := gen(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// checkRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the bindings name
// is a declared exprParity row (matching runner), and every declared exprParity row whose atom is in parts is
// covered by exactly one binding.
func checkRegionsCoverDeclaredParityRows(t *testing.T, bindings []regionBinding, parts map[string]surface.Partition) {
	t.Helper()
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range bindings {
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
	for name := range parts {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: parity row driven by no region run", describeSurface(row))
		}
	}
}
