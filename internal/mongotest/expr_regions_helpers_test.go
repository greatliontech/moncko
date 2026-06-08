package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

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
			switch d := r.Domain.(type) {
			case surface.KindSet:
				for _, k := range d {
					claimed[k] = true
				}
			case surface.Wildcard:
				for _, k := range surface.AllOperandKinds {
					claimed[k] = true
				}
				// A ClassifierToken's membership is not statically decidable (§3.1): coverage for a classifier
				// region falls back to generator-fires + the differential, not this static kind check.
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
