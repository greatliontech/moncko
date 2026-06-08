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
// operand is claimed by at least one region of the atom's partition — no gaps. It evaluates each region's
// Domain predicate over the sampled operand as a 1-tuple (satisfies): a KindAt leaf decides statically by kind,
// a ValueAt leaf dynamically by its test-side predicate, a Wildcard always claims. Dropping a claimed kind (so
// gen emits an operand no region's predicate accepts) fails this, the model demanding the next region be
// declared. (Multi-operand families pass a tuple-valued generator when they migrate; the single-operand
// families pass a value generator, lifted to a 1-tuple here — AllArgs over a 1-tuple is that operand's kind.)
func checkPartitionCoverage(t *testing.T, parts map[string]surface.Partition, gen func(*rapid.T) value.Value) {
	t.Helper()
	for name, p := range parts {
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				v := gen(t)
				args := []value.Value{v}
				for _, r := range p.Regions {
					if satisfies(r.Domain, args) {
						return
					}
				}
				t.Fatalf("%s: operand %#v (kind %q) is claimed by no region; partition does not cover it", name, v, operandKind(v))
			})
		})
	}
}
