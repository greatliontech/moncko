package surface

import "slices"

// OperandKind classifies an input value by BSON-type class — the data half of a region's input
// characterization (docs/design/surface.md §3.1). A generic evaluator in internal/conformance maps a concrete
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

// AllOperandKinds is every OperandKind — the set a Wildcard region claims, and the closed enumeration the
// coverage proof ranges. A new kind is added here.
var AllOperandKinds = []OperandKind{OperandInt, OperandLong, OperandDouble, OperandDecimal, OperandNullish, OperandOther}

// Domain is a region's input-space characterization (docs/design/surface.md §3.1) — a CLOSED SUM of the three
// forms, exactly one of which a region carries. The sealed interface makes the illegal "two forms at once"
// state UNREPRESENTABLE (the prior two-field Kinds/Classifier encoding admitted it and caught it with a runtime
// panic in Partition.Rows). It stays data-only: each variant carries only data; a ClassifierToken's predicate
// lives in internal/conformance, joined by the token, exactly as Exec and runners are.
type Domain interface{ isDomain() }

// KindSet is the TYPE-BASED form: a generic OperandKind evaluator routes (decimal vs double …); it claims a set
// of BSON-type-class kinds — exactly the inputs on which the region's strength holds.
type KindSet []OperandKind

// ClassifierToken is the VALUE/STRUCTURAL form: a token bound to a predicate function in internal/conformance (a
// negative operand, a divergent double, an out-of-bounds $merge spec) where the boundary is not type-decidable.
type ClassifierToken string

// Wildcard is the whole-input-space form: the weakest layer of a concern (§3.1), the region a stronger nested
// region refines.
type Wildcard struct{}

func (KindSet) isDomain()         {}
func (ClassifierToken) isDomain() {}
func (Wildcard) isDomain()        {}

// Region is one layer of an atom's input-space partition (docs/design/surface.md §3.1): a guarantee of a
// definite strength, the Domain of inputs it claims, and the runner contract that shapes its derived row. The
// guarantee is realized in internal/conformance by a per-region generator + compare, joined by the region Name.
// A region is built into a Guarantee row through its runner contract (Partition.Rows), so it cannot drift.
type Region struct {
	Name      string
	Domain    Domain // closed sum: KindSet | ClassifierToken | Wildcard
	Runner    EvidenceRunner
	Compare   Compare // within the runner's permitted set (exprParity varies compare by region)
	Placement Placement
	Cases     []EvidenceCase
	Issue     string
}

// Partition is an atom's input-space partition: a strength-ordered, possibly-overlapping **layered cover**
// of its domain (docs/design/surface.md §3.1), not a flat no-overlap tiling. Each region claims as much of
// the space as its strength survives; the weakest region of a concern covers its whole sub-space. Rows
// derives one guarantee row per region; consistency (overlapping regions are strength-comparable) and
// coverage (no gaps) are confirmed DYNAMICALLY by property tests over per-region predicates in
// internal/conformance (CompareImplies supplies the strength order) — the data-only spine reasons about neither.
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
		g := RowAt(r.Runner, atom, r.Name, r.Compare, r.Placement, r.Cases...)
		g.Issue = r.Issue
		rows = append(rows, g)
	}
	return rows
}

// Kinds returns the union of input kinds the partition's KindSet regions claim, deduplicated, in declaration
// order. Wildcard and ClassifierToken regions contribute no statically-enumerable kinds.
func (p Partition) Kinds() []OperandKind {
	var out []OperandKind
	for _, r := range p.Regions {
		ks, ok := r.Domain.(KindSet)
		if !ok {
			continue
		}
		for _, k := range ks {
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

// CompareImplies reports whether strength a implies b — a is at least as strong, so a result satisfying a
// trivially satisfies b. Within the ordered parity compares it is the strength order (byteExact ⟹
// logicalOrdered ⟹ boundedDoubleApprox); a non-parity compare (error, fail-loud, command-outcome, logical-set)
// is its own singleton class — it implies only an identical compare. It is the strength order the test-side
// consistency property test uses (docs/design/domain-algebra.md): two regions that both claim a common input
// must be strength-comparable, and overlap is confirmed DYNAMICALLY (a property test over per-region
// predicates) rather than reasoned about statically on the data-only spine.
func CompareImplies(a, b Compare) bool {
	ra, oka := guaranteeStrength(a)
	rb, okb := guaranteeStrength(b)
	if oka && okb {
		return ra >= rb
	}
	return a == b
}
