package surface

import (
	"slices"
	"testing"
)

func TestPartitionRowsDerivation(t *testing.T) {
	p := Partition{Regions: []Region{
		{Name: "int/long/double", Domain: KindSet{OperandInt, OperandLong, OperandDouble},
			Runner: EvidenceExprParity, Compare: CompareLogicalOrdered, Placement: PlacementEvalTime},
		{Name: "decimal", Domain: KindSet{OperandDecimal},
			Runner: EvidenceFailLoud, Compare: CompareOracleOKMonckoUnsupported, Placement: PlacementEvalTime,
			Issue: "docs/issues/decimal-math-ops.md"},
	}}
	rows := p.Rows(Atom{Name: "$exp"})
	if len(rows) != 2 {
		t.Fatalf("Rows len = %d, want 2", len(rows))
	}
	// Each derived row is RunnerConsistent and identical to the hand-authored RowAt form.
	wantNum := RowAt(EvidenceExprParity, Atom{Name: "$exp"}, "int/long/double", CompareLogicalOrdered, PlacementEvalTime)
	if !rows[0].Equal(wantNum) {
		t.Fatalf("numeric row = %#v, want %#v", rows[0], wantNum)
	}
	wantDec := RowAt(EvidenceFailLoud, Atom{Name: "$exp"}, "decimal", CompareOracleOKMonckoUnsupported, PlacementEvalTime)
	wantDec.Issue = "docs/issues/decimal-math-ops.md"
	if !rows[1].Equal(wantDec) {
		t.Fatalf("decimal row = %#v, want %#v", rows[1], wantDec)
	}
	for _, g := range rows {
		if !g.RunnerConsistent() {
			t.Fatalf("derived row %s not RunnerConsistent", g.Region)
		}
	}
}

// (The prior TestRegionWildcard and TestPartitionRowsRejectsBothCharacterizations are gone: the Domain sum type
// makes "neither/both characterization" a compile concern, not a runtime predicate/panic to test — a region's
// form is now KindSet | ClassifierToken | Wildcard by construction.)

// TestPartitionKinds: only KindSet regions contribute to Kinds(); a Wildcard or ClassifierToken claims kinds
// that are not statically enumerable, so they add nothing.
func TestPartitionKinds(t *testing.T) {
	p := Partition{Regions: []Region{
		{Name: "a", Domain: KindSet{OperandInt, OperandLong}},
		{Name: "b", Domain: KindSet{OperandLong, OperandDecimal}}, // OperandLong repeated
		{Name: "w", Domain: Wildcard{}},                           // no statically-enumerable kinds
		{Name: "t", Domain: ClassifierToken("tok")},               // no statically-enumerable kinds
	}}
	got := p.Kinds()
	want := []OperandKind{OperandInt, OperandLong, OperandDecimal}
	if !slices.Equal(got, want) {
		t.Fatalf("Kinds() = %v, want %v (KindSet only, deduped, declaration order)", got, want)
	}
}

// TestCompareImplies pins the strength order the test-side consistency property test uses (the spine no
// longer reasons about overlap statically; docs/design/domain-algebra.md): byteExact ⟹ logicalOrdered ⟹
// boundedDoubleApprox within parity, and a non-parity compare is its own singleton class.
func TestCompareImplies(t *testing.T) {
	for _, c := range []struct {
		a, b Compare
		want bool
	}{
		{CompareByteExact, CompareByteExact, true},
		{CompareByteExact, CompareLogicalOrdered, true}, // stronger ⟹ weaker
		{CompareByteExact, CompareBoundedDoubleApprox, true},
		{CompareLogicalOrdered, CompareBoundedDoubleApprox, true},
		{CompareLogicalOrdered, CompareByteExact, false}, // weaker ⋫ stronger
		{CompareBoundedDoubleApprox, CompareLogicalOrdered, false},
		{CompareByteExact, CompareErrorCode, false}, // parity ⋫ non-parity
		{CompareErrorCode, CompareErrorCode, true},  // singleton class implies itself
		{CompareErrorCode, CompareByteExact, false},
		{CompareOracleOKMonckoUnsupported, CompareErrorCode, false},
	} {
		if got := CompareImplies(c.a, c.b); got != c.want {
			t.Errorf("CompareImplies(%s, %s) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
