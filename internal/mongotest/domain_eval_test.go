package mongotest

import (
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
)

// satisfies evaluates a region's Domain predicate over an argument tuple (docs/design/domain-algebra.md §5) —
// the test-side evaluator the data-only spine cannot host (it needs value evaluation). A KindAt leaf checks the
// selected arg(s)' OperandKind ∈ its set (static); a ValueAt leaf applies the test-side predicate its
// token+params construct to the selected arg(s) (dynamic); Wildcard is always true. (And/Or/Not and WholeTuple
// land here additively with the first family that needs them.)
func satisfies(dom surface.Domain, args []value.Value) bool {
	switch d := dom.(type) {
	case surface.KindAt:
		return selectorHolds(d.Sel, args, func(v value.Value) bool { return slices.Contains(d.Kinds, operandKind(v)) })
	case surface.ValueAt:
		return selectorHolds(d.Sel, args, valueTokenPred(d.Token, d.Params))
	case surface.Wildcard:
		return true
	default:
		panic("mongotest: unknown Domain variant in satisfies")
	}
}

// selectorHolds applies an arg-predicate per the selector: Pos i → the arg at i; AllArgs → every arg (∀); AnyArg
// → some arg (∃). An out-of-range Pos does not satisfy (a missing positional arg fails a kind/value
// constraint); the quantifiers follow vacuous truth on an empty tuple (∀→true, ∃→false), matching how a 0-ary
// variadic evaluates.
func selectorHolds(sel surface.Selector, args []value.Value, pred func(value.Value) bool) bool {
	switch s := sel.(type) {
	case surface.Pos:
		i := int(s)
		if i < 0 || i >= len(args) {
			return false
		}
		return pred(args[i])
	case surface.AllArgs:
		for _, v := range args {
			if !pred(v) {
				return false
			}
		}
		return true
	case surface.AnyArg:
		return slices.ContainsFunc(args, pred)
	default:
		panic("mongotest: unknown Selector in selectorHolds")
	}
}

// valueTokenPred is the test-side binding of a ValueAt token name to its predicate CONSTRUCTOR over the params
// (docs/design/domain-algebra.md §2, decision 3) — the dynamic half a ValueAt names but the data-only spine
// cannot hold. It GROWS as value-level families land; today only "inRange" is registered (math/bitwise use
// KindAt only — the registry + evaluator are proven here, by TestDomainSatisfies, before any value-level family
// relies on them). "inRange(lo,hi)" holds on a numeric arg whose value lies in [lo,hi].
func valueTokenPred(token string, params []surface.ValueParam) func(value.Value) bool {
	switch token {
	case "inRange":
		lo, hi := intParam(params, 0), intParam(params, 1)
		return func(v value.Value) bool {
			if !value.IsNumeric(v) {
				return false
			}
			f := value.CoerceToDouble(v)
			return float64(lo) <= f && f <= float64(hi)
		}
	default:
		panic("mongotest: unknown ValueAt token " + token)
	}
}

func intParam(params []surface.ValueParam, i int) int64 {
	if i >= len(params) {
		panic("mongotest: ValueAt token has too few params")
	}
	ip, ok := params[i].(surface.IntParam)
	if !ok {
		panic("mongotest: ValueAt param is not an IntParam")
	}
	return int64(ip)
}

// TestDomainSatisfies pins the Domain evaluator across every leaf+selector the foundation hosts (the static
// KindAt path that math/bitwise use, the dynamic parameterized ValueAt path that value-level families will use,
// and Wildcard) — the proof that the abstraction works before a value-level family relies on it
// (docs/design/domain-algebra.md §7 step 4). Cases DISCRIMINATE each selector's semantics (hit/miss, the ∀/∃
// vacuous-truth edges, out-of-range Pos, non-numeric ValueAt) so a mis-wired evaluator changes a verdict.
func TestDomainSatisfies(t *testing.T) {
	kAll := func(ks ...surface.OperandKind) surface.Domain { return surface.KindsAll(ks) }
	kAt := func(sel surface.Selector, ks ...surface.OperandKind) surface.Domain {
		return surface.KindAt{Sel: sel, Kinds: ks}
	}
	inRange := func(sel surface.Selector, lo, hi int64) surface.Domain {
		return surface.ValueAt{Sel: sel, Token: "inRange", Params: []surface.ValueParam{surface.IntParam(lo), surface.IntParam(hi)}}
	}
	for _, c := range []struct {
		name string
		dom  surface.Domain
		args []value.Value
		want bool
	}{
		{"allargs-kind-hit", kAll(surface.OperandInt), []value.Value{value.Int32(1), value.Int32(2)}, true},
		{"allargs-kind-miss", kAll(surface.OperandInt), []value.Value{value.Int32(1), value.Double(2)}, false},
		{"allargs-empty-vacuous-true", kAll(surface.OperandInt), nil, true},
		{"pos0-hit", kAt(surface.Pos(0), surface.OperandOther), []value.Value{value.Str("x"), value.Int32(1)}, true},
		{"pos1-miss", kAt(surface.Pos(1), surface.OperandOther), []value.Value{value.Str("x"), value.Int32(1)}, false},
		{"pos-out-of-range", kAt(surface.Pos(5), surface.OperandInt), []value.Value{value.Int32(1)}, false},
		{"anyarg-hit", kAt(surface.AnyArg{}, surface.OperandNullish), []value.Value{value.Int32(1), value.Null{}}, true},
		{"anyarg-miss", kAt(surface.AnyArg{}, surface.OperandNullish), []value.Value{value.Int32(1)}, false},
		{"anyarg-empty-vacuous-false", kAt(surface.AnyArg{}, surface.OperandNullish), nil, false},
		{"value-inrange-allargs-hit", inRange(surface.AllArgs{}, -20, 100), []value.Value{value.Int32(5), value.Int32(50)}, true},
		{"value-inrange-allargs-miss", inRange(surface.AllArgs{}, -20, 100), []value.Value{value.Int32(5), value.Int32(500)}, false},
		{"value-inrange-pos-nonnumeric", inRange(surface.Pos(0), 0, 10), []value.Value{value.Str("x")}, false},
		{"wildcard", surface.Wildcard{}, []value.Value{value.Str("anything")}, true},
	} {
		if got := satisfies(c.dom, c.args); got != c.want {
			t.Errorf("%s: satisfies = %v, want %v", c.name, got, c.want)
		}
	}
}
