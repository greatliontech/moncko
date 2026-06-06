package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// genArithByteOperand roams the decimal-arithmetic byte-exact region's claimed operand domain
// (decimal/int/long) for the §3.1 coverage proof — the hermetic analog of the conformance differential's
// operand generator (genDecArithNum). It stays within the byte-exact concern's domain on purpose: a double
// has no clean byte-fidelity contract (its value+error parity is owned by TestDiffArithmeticRapid, not this
// partition), so it is not a claimed kind — widening this generator to one would (correctly) fail
// TestArithPartitionCoverage.
func genArithByteOperand(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "ak") {
	case 0:
		return rapid.SampledFrom(decimalSamples).Draw(t, "adec")
	case 1:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "ai")))
	default:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "al")))
	}
}

// arithRegionBinding ties an arithmetic parity region (named on the spine, catalogue.ArithPartitions) to the
// per-region differential subtest that proves it — the same join as math's mathRegionBinding (§11.5). The
// region/compare are the spine's; ops is the family's operator set (mongotest owns the generators).
type arithRegionBinding struct {
	label  string // the TestDiffArithRegions subtest name
	ops    []string
	region string // the spine region name within the family's partition
}

// arithRegionBindings is the spine-driven binding for the arithmetic parity region: the single byteExact
// decimal+int/long region, run over the five decimal arithmetic operators. The compare the driver applies is
// read from the spine (catalogue.ArithPartitions), not from here.
func arithRegionBindings() []arithRegionBinding {
	return []arithRegionBinding{
		{label: "decimal byte-exact", ops: exprDecimalArithByteExactOps, region: "decimal+int/long"},
	}
}

func arithRegionEvidenceLabel(binding string) string { return "TestDiffArithRegions/" + binding }

// addArithRegionEvidence binds each arithmetic parity row to its region differential (TestDiffArithRegions):
// the §11.5 inversion replacing the $add-family's former hand-narrowed rapid-spec evidence. The evidence
// label comes from the per-region driver; the region comes from the spine.
func addArithRegionEvidence(m map[string][]string) {
	for _, b := range arithRegionBindings() {
		for _, op := range b.ops {
			key := evidenceKey(surface.FamilyExpr, op, b.region)
			m[key] = append(m[key], arithRegionEvidenceLabel(b.label))
		}
	}
}

// TestArithPartitionConsistency pins that every arithmetic atom's input-space partition is
// strength-consistent (docs/design/surface.md §3.1, §8): overlapping regions are strength-comparable. The
// arithmetic partitions are single-region (the byte-exact concern), so this is trivially satisfied; the
// strength-nesting mechanism it runs is exercised non-trivially by the multi-region math partitions.
func TestArithPartitionConsistency(t *testing.T) {
	parts := catalogue.ArithPartitions()
	if len(parts) == 0 {
		t.Fatal("catalogue.ArithPartitions() is empty")
	}
	for name, p := range parts {
		if err := p.Consistent(); err != nil {
			t.Errorf("%s partition inconsistent: %v", name, err)
		}
	}
}

// TestArithPartitionCoverage is the §8 coverage proof for the arithmetic family: a generator roams the
// byte-exact region's claimed operand domain (decimal/int/long) and every sampled operand's kind is claimed
// by at least one region of the atom's partition — no gaps. Widening genArithByteOperand to a kind no region
// claims would (correctly) fail here, the model demanding the next region be declared.
func TestArithPartitionCoverage(t *testing.T) {
	for name, p := range catalogue.ArithPartitions() {
		claimed := map[surface.OperandKind]bool{}
		for _, r := range p.Regions {
			for _, k := range r.Kinds {
				claimed[k] = true
			}
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := genArithByteOperand(t)
				if k := operandKind(v); !claimed[k] {
					t.Fatalf("%s: operand kind %q (value %#v) is claimed by no region; partition does not cover it", name, k, v)
				}
			})
		})
	}
}

// TestArithRegionsCoverDeclaredParityRows pins the §11.5 inversion both ways: every (op, region) the arith
// region bindings name is a declared exprParity row (matching runner), and every declared arith exprParity
// row is covered by exactly one binding. An arith parity row that no region run drives — or a binding naming
// a non-existent row — fails here.
func TestArithRegionsCoverDeclaredParityRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, b := range arithRegionBindings() {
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
	// Every exprParity row the arith region driver owns (an arith atom from the spine partitions) must be
	// covered. Math rows (owned by ExprPartitions) are covered by mathRegionBindings instead.
	owned := map[string]bool{}
	for name := range catalogue.ArithPartitions() {
		owned[name] = true
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: arith parity row driven by no region run", describeSurface(row))
		}
	}
}
