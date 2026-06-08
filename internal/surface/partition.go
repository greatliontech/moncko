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

// AllOperandKinds is every OperandKind — the set a Wildcard region claims, and the closed enumeration the
// coverage proof ranges. A new kind is added here.
var AllOperandKinds = []OperandKind{OperandInt, OperandLong, OperandDouble, OperandDecimal, OperandNullish, OperandOther}

// Domain characterizes a SUBSET of an atom's argument-tuple input space — the inputs on which a region's
// strength holds (docs/design/domain-algebra.md). It is a CLOSED predicate algebra over the tuple: a KindAt
// leaf tests a selected argument's BSON-type-class (statically decidable); a ValueAt leaf tests a selected
// argument's value against a named, parameterized predicate bound test-side; Wildcard is the whole space. It
// stays data-only — a ValueAt names a test-side predicate constructor, joined by the token exactly as Exec and
// runners are. (Composition And/Or/Not and the WholeTuple selector are additive — they land with the first
// family that needs them, per docs/design/domain-algebra.md §7.)
type Domain interface{ isDomain() }

// Selector picks which argument(s) of the tuple a leaf constrains.
type Selector interface{ isSelector() }

// Pos selects the argument at this position (0-based).
type Pos int

// AllArgs selects every argument (∀ — variadic-symmetric; the single-operand case collapses to ∀ over a
// 1-tuple, which is what every pre-algebra single-operand region uses).
type AllArgs struct{}

// AnyArg selects some argument (∃).
type AnyArg struct{}

func (Pos) isSelector()     {}
func (AllArgs) isSelector() {}
func (AnyArg) isSelector()  {}

// KindSet is a set of BSON-type-class kinds — the data a KindAt leaf tests against.
type KindSet []OperandKind

// KindAt is the TYPE-BASED leaf: the selected arg(s)' BSON-type-class ∈ Kinds. Statically decidable (the kind
// enum is finite), so coverage/consistency reason about it without evaluation.
type KindAt struct {
	Sel   Selector
	Kinds KindSet
}

// ValueParam is a data-only parameter to a ValueAt token (inRange's bounds, convertibleTo's target).
type ValueParam interface{ isValueParam() }

// IntParam is a numeric parameter a ValueAt token carries on the spine (inRange's bounds; the predicate that
// consumes it is test-side). A string/type param form is additive — it lands with the first token that needs it
// (e.g. convertibleTo's target), keeping the foundation free of unexercised surface.
type IntParam int64

func (IntParam) isValueParam() {}

// ValueAt is the VALUE-BASED leaf: the selected arg(s) satisfy a named, PARAMETERIZED predicate
// (docs/design/domain-algebra.md §2, decision 3). The token name + its data Params live on the spine; the
// predicate is a function, so it binds test-side to a constructor `name → func(params) pred`, and its truth is
// confirmed dynamically (coverage/consistency treat a ValueAt leaf as opaque).
type ValueAt struct {
	Sel    Selector
	Token  string
	Params []ValueParam
}

// Wildcard is the whole-input-space leaf — the weakest layer of a concern (§3.1), the region a stronger nested
// region refines.
type Wildcard struct{}

func (KindAt) isDomain()   {}
func (ValueAt) isDomain()  {}
func (Wildcard) isDomain() {}

// KindsAll builds the common single/symmetric-operand leaf — every argument's kind ∈ kinds. It is the form
// every pre-algebra single-operand region collapses to (AllArgs over a 1-tuple is just that operand); the
// value-level/positional families build KindAt/ValueAt with explicit Pos/AnyArg selectors instead.
func KindsAll(kinds []OperandKind) KindAt {
	return KindAt{Sel: AllArgs{}, Kinds: kinds}
}

// Region is one layer of an atom's input-space partition (docs/design/surface.md §3.1): a guarantee of a
// definite strength, the Domain of inputs it claims, and the runner contract that shapes its derived row. The
// guarantee is realized in internal/mongotest by a per-region generator + compare, joined by the region Name.
// A region is built into a Guarantee row through its runner contract (Partition.Rows), so it cannot drift.
type Region struct {
	Name      string
	Domain    Domain // a predicate over the argument tuple (KindAt | ValueAt | Wildcard)
	Runner    EvidenceRunner
	Compare   Compare // within the runner's permitted set (exprParity varies compare by region)
	Placement Placement
	Cases     []EvidenceCase
	Issue     string
}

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
		g := RowAt(r.Runner, atom, r.Name, r.Compare, r.Placement, r.Cases...)
		g.Issue = r.Issue
		rows = append(rows, g)
	}
	return rows
}

// Kinds returns the union of input kinds the partition's KindAt leaves claim, deduplicated, in declaration
// order. ValueAt and Wildcard leaves contribute no statically-enumerable kinds.
func (p Partition) Kinds() []OperandKind {
	var out []OperandKind
	for _, r := range p.Regions {
		ka, ok := r.Domain.(KindAt)
		if !ok {
			continue
		}
		for _, k := range ka.Kinds {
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
// by mightOverlap (two AllArgs KindAt leaves overlap iff they share a kind; ValueAt, Wildcard, and
// positional/AnyArg leaves are treated as possibly-overlapping). It does not check coverage (no gaps), which
// needs a generator over the domain (the §8 coverage meta-test); for ValueAt leaves, true overlap is
// value-dependent and is confirmed dynamically in mongotest. Returns the first inconsistency, or nil.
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

// mightOverlap reports, conservatively, whether two regions could claim a common input. Two AllArgs KindAt
// leaves overlap iff their kind sets share a kind (the every-pre-algebra single/symmetric-operand case — the
// same heuristic as before the algebra); any other leaf combination — a ValueAt (value membership opaque to
// the spine), a Wildcard (claims everything), or a positional/AnyArg selector whose disjointness needs
// structural reasoning — is treated as possibly-overlapping. The conservative direction is safe for Consistent:
// it never misses a real inconsistency. (The structural reasoning that distinguishes, e.g., a Pos-0 vs Pos-1
// constraint, or an integral vs non-integral ValueAt, is added with the first family that needs the
// disjointness — docs/design/domain-algebra.md §5/§7.)
func mightOverlap(a, b Region) bool {
	ka, aok := a.Domain.(KindAt)
	kb, bok := b.Domain.(KindAt)
	if aok && bok && isAllArgs(ka.Sel) && isAllArgs(kb.Sel) {
		return sharesKind(ka.Kinds, kb.Kinds)
	}
	return true
}

func isAllArgs(s Selector) bool {
	_, ok := s.(AllArgs)
	return ok
}

func sharesKind(a, b KindSet) bool {
	for _, k := range a {
		if slices.Contains(b, k) {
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
