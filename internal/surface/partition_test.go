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

func TestPartitionConsistent(t *testing.T) {
	exprP := func(name string, kinds KindSet, cmp Compare) Region {
		return Region{Name: name, Domain: kinds, Runner: EvidenceExprParity, Compare: cmp, Placement: PlacementEvalTime}
	}
	cases := []struct {
		name string
		p    Partition
		ok   bool
	}{
		{
			name: "disjoint kinds are trivially consistent",
			p: Partition{Regions: []Region{
				exprP("int/long/double", KindSet{OperandInt, OperandLong, OperandDouble}, CompareLogicalOrdered),
				exprP("decimal", KindSet{OperandDecimal}, CompareByteExact),
			}},
			ok: true,
		},
		{
			name: "overlapping but strength-ordered is consistent (byteExact ⊂ approx)",
			p: Partition{Regions: []Region{
				exprP("decimal byte-exact subset", KindSet{OperandDecimal}, CompareByteExact),
				exprP("decimal approx", KindSet{OperandDecimal}, CompareBoundedDoubleApprox),
			}},
			ok: true,
		},
		{
			name: "overlapping but not strength-comparable is inconsistent",
			p: Partition{Regions: []Region{
				exprP("decimal byte-exact", KindSet{OperandDecimal}, CompareByteExact),
				{Name: "decimal fail-loud", Domain: KindSet{OperandDecimal}, Runner: EvidenceFailLoud,
					Compare: CompareOracleOKMonckoUnsupported, Placement: PlacementEvalTime},
			}},
			ok: false,
		},
		{
			name: "wildcard weakest layer with a stronger nested region is consistent",
			p: Partition{Regions: []Region{
				{Name: "all approx", Domain: Wildcard{}, Runner: EvidenceExprParity, Compare: CompareBoundedDoubleApprox, Placement: PlacementEvalTime},
				exprP("decimal byte-exact subset", KindSet{OperandDecimal}, CompareByteExact),
			}},
			ok: true,
		},
		{
			name: "wildcard overlapping a non-comparable token region is inconsistent",
			p: Partition{Regions: []Region{
				{Name: "all approx", Domain: Wildcard{}, Runner: EvidenceExprParity, Compare: CompareBoundedDoubleApprox, Placement: PlacementEvalTime},
				{Name: "structural fail-loud", Domain: ClassifierToken("someStructuralShape"), Runner: EvidenceFailLoud,
					Compare: CompareOracleOKMonckoUnsupported, Placement: PlacementEvalTime},
			}},
			ok: false,
		},
		{
			name: "token regions are possibly-overlapping; same strength is consistent",
			p: Partition{Regions: []Region{
				{Name: "structural a", Domain: ClassifierToken("shapeA"), Runner: EvidenceExprParity, Compare: CompareByteExact, Placement: PlacementEvalTime},
				{Name: "structural b", Domain: ClassifierToken("shapeB"), Runner: EvidenceExprParity, Compare: CompareByteExact, Placement: PlacementEvalTime},
			}},
			ok: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.p.Consistent()
			if c.ok && err != nil {
				t.Fatalf("Consistent() = %v, want nil", err)
			}
			if !c.ok && err == nil {
				t.Fatalf("Consistent() = nil, want an inconsistency error")
			}
		})
	}
}
