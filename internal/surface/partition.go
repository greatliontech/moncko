package surface

import "slices"

// OperandKind classifies an input value by BSON-type class — the data half of a region's input
// characterization (docs/design/surface.md §3.1). A generic evaluator in internal/mongotest maps a concrete
// value to its kind; a region claims a set of kinds. Value-level boundaries *within* a kind (which decimals
// are byte-exact) are not kinds — they are established by the widening discipline, not a static predicate.
type OperandKind string

const (
	OperandInt     OperandKind = "int"     // int32
	OperandLong    OperandKind = "long"    // int64
	OperandDouble  OperandKind = "double"  // double
	OperandDecimal OperandKind = "decimal" // decimal128
	OperandNullish OperandKind = "nullish" // null or a missing field
	OperandOther   OperandKind = "other"   // any other BSON type (non-numeric, non-nullish)
)

// Region is one layer of an atom's input-space partition (docs/design/surface.md §3.1): a guarantee of a
// definite strength, the characterization of the inputs it claims, and the runner contract that shapes its
// derived row. The guarantee is realized in internal/mongotest by a per-region generator + compare, joined
// by the region Name. A region is built into a Guarantee row through its runner contract (Partition.Rows),
// so a region cannot drift from its runner.
//
// The input characterization is the §3.1 classifier in its three forms — and exactly one applies:
//   - Kinds set, Classifier empty: TYPE-BASED — a generic OperandKind evaluator routes (decimal vs double …).
//   - Classifier set, Kinds empty: VALUE/STRUCTURAL — a token bound to a predicate function in mongotest
//     (a negative operand, a divergent double, an out-of-bounds $merge spec). The spine stays data-only: the
//     predicate lives in the test layer, joined by the token, exactly as Exec and runners are.
//   - both empty: WILDCARD — claims the whole input space; the weakest layer of a concern (§3.1), the region
//     a stronger nested region refines.
type Region struct {
	Name       string
	Kinds      []OperandKind // type-based characterization; set ⟺ Classifier == ""
	Classifier string        // value/structural classifier token (bound in mongotest); set ⟺ len(Kinds) == 0
	Runner     EvidenceRunner
	Compare    Compare // within the runner's permitted set (exprParity varies compare by region)
	Placement  Placement
	Cases      []EvidenceCase
	Issue      string
}

// Wildcard reports whether the region claims the whole input space (no type or token characterization).
func (r Region) Wildcard() bool { return len(r.Kinds) == 0 && r.Classifier == "" }

// Partition is an atom's input-space partition: a strength-ordered, possibly-overlapping **layered cover**
// of its domain (docs/design/surface.md §3.1), not a flat no-overlap tiling. Each region claims as much of
// the space as its strength survives; the weakest region of a concern covers its whole sub-space. Rows
// derives one guarantee row per region; Consistent checks that overlapping regions are strength-consistent.
type Partition struct {
	Regions []Region
}

// Rows derives the guarantee rows for an atom from its partition — one row per region, built through the
// runner contract (RowAt) so a region cannot drift from its runner; the region Name becomes the row Region
// and the region Issue carries through. It panics on a malformed region (an out-of-contract compare or
// placement, invalid evidence), exactly as a hand-authored row would.
func (p Partition) Rows(atom Atom) []Guarantee {
	rows := make([]Guarantee, 0, len(p.Regions))
	for _, r := range p.Regions {
		if len(r.Kinds) > 0 && r.Classifier != "" {
			panic("surface: region " + r.Name + " has both Kinds and Classifier; a region's characterization is one or the other")
		}
		g := RowAt(r.Runner, atom, r.Name, r.Compare, r.Placement, r.Cases...)
		g.Issue = r.Issue
		rows = append(rows, g)
	}
	return rows
}

// Kinds returns the union of input kinds the partition's regions claim, deduplicated, in declaration order.
func (p Partition) Kinds() []OperandKind {
	var out []OperandKind
	for _, r := range p.Regions {
		for _, k := range r.Kinds {
			if !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
	}
	return out
}

// guaranteeStrength ranks a region's guarantee for the §3.1 strength order: a stronger guarantee implies a
// weaker one, so byteExact ⟹ logicalOrdered ⟹ boundedDoubleApprox within parity. Non-parity guarantees
// (fail-loud, error, command-outcome, logical-set) sit in their own singleton class — they imply only
// themselves, never a parity compare — so an input cannot carry both a parity and a non-parity guarantee.
// Returns (rank, true) for the ordered parity compares; (0, false) for a singleton-class compare.
func guaranteeStrength(c Compare) (int, bool) {
	switch c {
	case CompareByteExact:
		return 3, true
	case CompareLogicalOrdered:
		return 2, true
	case CompareBoundedDoubleApprox:
		return 1, true
	default:
		return 0, false
	}
}

// regionImplies reports whether region a's guarantee implies region b's — a is at least as strong as b, so
// a result that satisfies a trivially satisfies b. Within the ordered parity compares it is the strength
// order; otherwise the guarantees imply each other only when identical.
func regionImplies(a, b Region) bool {
	ra, oka := guaranteeStrength(a.Compare)
	rb, okb := guaranteeStrength(b.Compare)
	if oka && okb {
		return ra >= rb
	}
	return a.Compare == b.Compare
}

// Consistent reports whether the partition's overlapping regions are strength-consistent (docs/design/
// surface.md §3.1, §8): any two regions that could claim a common input must be strength-comparable — one
// guarantee implies the other — so no input carries contradictory claims. Overlap is judged conservatively
// by mightOverlap (type-based regions overlap iff they share a kind; wildcard and token regions are treated
// as possibly-overlapping). It does not check coverage (no gaps), which needs a generator over the domain
// (the §8 coverage meta-test); for token regions, true overlap is value-dependent and is confirmed
// dynamically in mongotest. Returns the first inconsistency, or nil.
func (p Partition) Consistent() error {
	for i := range p.Regions {
		for j := i + 1; j < len(p.Regions); j++ {
			a, b := p.Regions[i], p.Regions[j]
			if !mightOverlap(a, b) {
				continue
			}
			if !regionImplies(a, b) && !regionImplies(b, a) {
				return &PartitionError{A: a.Name, B: b.Name}
			}
		}
	}
	return nil
}

// mightOverlap reports, conservatively, whether two regions could claim a common input. Type-based regions
// overlap iff they share a kind; a wildcard claims everything; a value/structural Classifier region's
// membership is opaque to the spine, so it is treated as possibly-overlapping. The conservative direction is
// safe for Consistent — it never misses a real inconsistency. Same-compare regions always imply each other,
// so this only constrains genuinely different-strength regions, which should be strength-comparable anyway.
func mightOverlap(a, b Region) bool {
	if a.Wildcard() || b.Wildcard() {
		return true
	}
	if a.Classifier != "" || b.Classifier != "" {
		return true
	}
	return sharesKind(a, b)
}

func sharesKind(a, b Region) bool {
	for _, k := range a.Kinds {
		if slices.Contains(b.Kinds, k) {
			return true
		}
	}
	return false
}

// PartitionError reports two overlapping regions whose guarantees are not strength-comparable.
type PartitionError struct{ A, B string }

func (e *PartitionError) Error() string {
	return "surface: regions " + e.A + " and " + e.B + " overlap but their guarantees are not strength-comparable"
}
