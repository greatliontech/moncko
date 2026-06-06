package surface

import (
	"slices"
	"testing"
)

func TestPartitionRowsDerivation(t *testing.T) {
	p := Partition{Regions: []Region{
		{Name: "int/long/double", Kinds: []OperandKind{OperandInt, OperandLong, OperandDouble},
			Runner: EvidenceExprParity, Compare: CompareLogicalOrdered, Placement: PlacementEvalTime},
		{Name: "decimal", Kinds: []OperandKind{OperandDecimal},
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

func TestRegionWildcard(t *testing.T) {
	if !(Region{Name: "w"}).Wildcard() {
		t.Fatal("a region with neither Kinds nor Classifier should be a wildcard")
	}
	if (Region{Kinds: []OperandKind{OperandInt}}).Wildcard() {
		t.Fatal("a type-based region is not a wildcard")
	}
	if (Region{Classifier: "tok"}).Wildcard() {
		t.Fatal("a token region is not a wildcard")
	}
}

func TestPartitionRowsRejectsBothCharacterizations(t *testing.T) {
	p := Partition{Regions: []Region{
		{Name: "bad", Kinds: []OperandKind{OperandInt}, Classifier: "tok",
			Runner: EvidenceExprParity, Compare: CompareByteExact, Placement: PlacementEvalTime},
	}}
	defer func() {
		if recover() == nil {
			t.Fatal("Rows did not panic on a region with both Kinds and Classifier")
		}
	}()
	p.Rows(Atom{Name: "$x"})
}

func TestPartitionKinds(t *testing.T) {
	p := Partition{Regions: []Region{
		{Name: "a", Kinds: []OperandKind{OperandInt, OperandLong}},
		{Name: "b", Kinds: []OperandKind{OperandLong, OperandDecimal}}, // OperandLong repeated
	}}
	got := p.Kinds()
	want := []OperandKind{OperandInt, OperandLong, OperandDecimal}
	if !slices.Equal(got, want) {
		t.Fatalf("Kinds() = %v, want %v (deduped, declaration order)", got, want)
	}
}

func TestPartitionConsistent(t *testing.T) {
	exprP := func(name string, kinds []OperandKind, cmp Compare) Region {
		return Region{Name: name, Kinds: kinds, Runner: EvidenceExprParity, Compare: cmp, Placement: PlacementEvalTime}
	}
	cases := []struct {
		name string
		p    Partition
		ok   bool
	}{
		{
			name: "disjoint kinds are trivially consistent",
			p: Partition{Regions: []Region{
				exprP("int/long/double", []OperandKind{OperandInt, OperandLong, OperandDouble}, CompareLogicalOrdered),
				exprP("decimal", []OperandKind{OperandDecimal}, CompareByteExact),
			}},
			ok: true,
		},
		{
			name: "overlapping but strength-ordered is consistent (byteExact ⊂ approx)",
			p: Partition{Regions: []Region{
				exprP("decimal byte-exact subset", []OperandKind{OperandDecimal}, CompareByteExact),
				exprP("decimal approx", []OperandKind{OperandDecimal}, CompareBoundedDoubleApprox),
			}},
			ok: true,
		},
		{
			name: "overlapping but not strength-comparable is inconsistent",
			p: Partition{Regions: []Region{
				exprP("decimal byte-exact", []OperandKind{OperandDecimal}, CompareByteExact),
				{Name: "decimal fail-loud", Kinds: []OperandKind{OperandDecimal}, Runner: EvidenceFailLoud,
					Compare: CompareOracleOKMonckoUnsupported, Placement: PlacementEvalTime},
			}},
			ok: false,
		},
		{
			name: "wildcard weakest layer with a stronger nested region is consistent",
			p: Partition{Regions: []Region{
				{Name: "all approx", Runner: EvidenceExprParity, Compare: CompareBoundedDoubleApprox, Placement: PlacementEvalTime}, // wildcard
				exprP("decimal byte-exact subset", []OperandKind{OperandDecimal}, CompareByteExact),
			}},
			ok: true,
		},
		{
			name: "wildcard overlapping a non-comparable token region is inconsistent",
			p: Partition{Regions: []Region{
				{Name: "all approx", Runner: EvidenceExprParity, Compare: CompareBoundedDoubleApprox, Placement: PlacementEvalTime}, // wildcard
				{Name: "structural fail-loud", Classifier: "someStructuralShape", Runner: EvidenceFailLoud,
					Compare: CompareOracleOKMonckoUnsupported, Placement: PlacementEvalTime},
			}},
			ok: false,
		},
		{
			name: "token regions are possibly-overlapping; same strength is consistent",
			p: Partition{Regions: []Region{
				{Name: "structural a", Classifier: "shapeA", Runner: EvidenceExprParity, Compare: CompareByteExact, Placement: PlacementEvalTime},
				{Name: "structural b", Classifier: "shapeB", Runner: EvidenceExprParity, Compare: CompareByteExact, Placement: PlacementEvalTime},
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
