package surface

import "testing"

func TestRegistryDispatchAndMetadata(t *testing.T) {
	reg := NewRegistry(FamilyExpr, func(name string) error { return errString(name) }, []Entry[string]{
		{Name: "$b", Exec: "bee"},
		{Name: "$a", Exec: "aye", Guarantees: []Guarantee{{Region: "all", Expectation: ExpectationParity, Compare: CompareByteExact, Oracle: OracleStandaloneOK, Placement: PlacementEvalTime, Evidence: Evidence{Runner: EvidenceExprParity}}}},
	})
	if got := reg.Names(); len(got) != 2 || got[0] != "$a" || got[1] != "$b" {
		t.Fatalf("Names() = %v", got)
	}
	if exec, err := reg.Dispatch("$a"); err != nil || exec != "aye" {
		t.Fatalf("Dispatch($a) = %q, %v", exec, err)
	}
	if _, err := reg.Dispatch("$missing"); err == nil {
		t.Fatal("Dispatch($missing) succeeded")
	}
	rows := reg.Guarantees()
	if len(rows) != 1 {
		t.Fatalf("Guarantees len = %d", len(rows))
	}
	if rows[0].Atom.Family != FamilyExpr || rows[0].Atom.Name != "$a" || rows[0].Region != "all" {
		t.Fatalf("Guarantees()[0] = %#v", rows[0])
	}
}

func TestRegistryRejectsDuplicateNames(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewRegistry accepted duplicate names")
		}
	}()
	_ = NewRegistry(FamilyCommand, func(name string) error { return errString(name) }, []Entry[int]{
		{Name: "x", Exec: 1},
		{Name: "x", Exec: 2},
	})
}

func TestEnumValidity(t *testing.T) {
	for _, v := range []Expectation{ExpectationParity, ExpectationFailLoud, ExpectationError} {
		if !v.Valid() {
			t.Fatalf("Expectation(%q).Valid() = false", v)
		}
	}
	if Expectation("bogus").Valid() {
		t.Fatal("bogus expectation reported valid")
	}

	for _, v := range []Compare{CompareByteExact, CompareLogicalOrdered, CompareLogicalSet, CompareBoundedDoubleApprox, CompareCommandOutcome, CompareErrorCode, CompareOracleOKMonckoUnsupported} {
		if !v.Valid() {
			t.Fatalf("Compare(%q).Valid() = false", v)
		}
	}
	if Compare("bogus").Valid() {
		t.Fatal("bogus compare reported valid")
	}

	for _, v := range []Oracle{OracleStandaloneOK, OracleStandaloneRejects} {
		if !v.Valid() {
			t.Fatalf("Oracle(%q).Valid() = false", v)
		}
	}
	if Oracle("bogus").Valid() {
		t.Fatal("bogus oracle reported valid")
	}

	for _, v := range []Placement{PlacementCursorReply, PlacementCommandReply, PlacementCommandError, PlacementWriteError, PlacementParseTime, PlacementEvalTime, PlacementLiteParse, PlacementContainerRestriction} {
		if !v.Valid() {
			t.Fatalf("Placement(%q).Valid() = false", v)
		}
	}
	if Placement("bogus").Valid() {
		t.Fatal("bogus placement reported valid")
	}

	// The runner set is owned by Runners; each declared token must have a contract, and a bogus token none.
	for _, v := range []EvidenceRunner{EvidenceFailLoud, EvidenceCommandError, EvidenceStageParseError, EvidenceCursorBatch, EvidenceCreateCommandReply, EvidenceDropCommandReply, EvidenceDropDatabaseOutcome, EvidenceLenientCommandOutcome, EvidenceListDatabasesOutcome, EvidenceListCollectionsReply, EvidenceMetaParseError, EvidenceRenameCommandReply, EvidenceExprParity} {
		if _, ok := Runners[v]; !ok {
			t.Fatalf("EvidenceRunner(%q) missing from Runners", v)
		}
	}
	if _, ok := Runners[EvidenceRunner("bogus")]; ok {
		t.Fatal("bogus evidence runner present in Runners")
	}

	for _, v := range []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs, EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections, EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop, EvidenceCaseSortEmptySpec, EvidenceCaseSortDuplicateKey, EvidenceCaseProjectExpressionLookingSubprojection, EvidenceCaseOutNonFinalPosition, EvidenceCaseOutSpecType, EvidenceCaseOutObjectMissingDB, EvidenceCaseOutObjectUnknownField, EvidenceCaseMergeNonFinalPosition, EvidenceCaseMergeObjectUnknownField, EvidenceCaseMergeSpecType, EvidenceCaseMergeEmptyStringTarget, EvidenceCaseMergeIntoCollEmpty, EvidenceCaseMergeObjectMissingInto, EvidenceCaseMergeOnType, EvidenceCaseMergeOnElementType, EvidenceCaseMergeOnEmptyArray, EvidenceCaseMergeOnDuplicateField, EvidenceCaseMergeOnEmptyFieldPath, EvidenceCaseMergeOnTrailingDotFieldPath, EvidenceCaseMergeWhenMatchedType, EvidenceCaseMergeWhenMatchedInvalidMode, EvidenceCaseMergeWhenNotMatchedInvalidMode, EvidenceCaseMergeLetWithoutPipeline, EvidenceCaseMergeLetReservedNew, EvidenceCaseMergeOnFieldPathTooDeep, EvidenceCaseMergeOnAllowedDollarMissingIndex, EvidenceCaseMergeWhenMatchedPipelineElementType, EvidenceCaseMergeWhenMatchedPipelineEmptyStage, EvidenceCaseMergeWhenMatchedPipelineMultiField, EvidenceCaseMergeWhenMatchedPipelineUnknownStage, EvidenceCaseMergeWhenMatchedLookupSpecType, EvidenceCaseMergeWhenMatchedLookupCollectionless, EvidenceCaseMergeWhenMatchedLookupEmptyFrom, EvidenceCaseMergeWhenMatchedLookupObjectFrom, EvidenceCaseMergeWhenMatchedUnionWithSpecType, EvidenceCaseMergeWhenMatchedUnionWithCollectionless, EvidenceCaseMergeWhenMatchedFacetNestedLookup, EvidenceCaseMergeWhenMatchedGraphLookupFromType, EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom, EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom, EvidenceCaseMergeWhenMatchedOutEmptyTarget, EvidenceCaseMergeWhenMatchedOutObjectEmptyColl, EvidenceCaseMergeWhenMatchedMergeEmptyTarget, EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget, EvidenceCaseMergeWhenMatchedMergeOnType, EvidenceCaseMergeWhenMatchedMergeLetType, EvidenceCaseMergeWhenMatchedMergeVersionEmpty, EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement, EvidenceCaseMergeWhenMatchedPipelineBeforeOn, EvidenceCaseMergeFailDiscardCombo, EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly, EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch, EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull, EvidenceCaseMetaNonString, EvidenceCaseMetaUnknownName, EvidenceCaseMetaScoreFeatureFlag, EvidenceCaseMetaScoreDetailsFeatureFlag, EvidenceCaseRenameStateMatrix} {
		if !v.Valid() {
			t.Fatalf("EvidenceCase(%q).Valid() = false", v)
		}
	}
	if EvidenceCase("bogus").Valid() {
		t.Fatal("bogus evidence case reported valid")
	}

	// A fixed-set runner requires its full RequiredCases set; a complete set is valid, an incomplete one is not.
	if !(Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs}}).Valid() {
		t.Fatal("valid evidence reported invalid")
	}
	if (Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{EvidenceCaseAbsent}}).Valid() {
		t.Fatal("required-case runner accepted an incomplete case set")
	}
	if (Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{"bogus"}}).Valid() {
		t.Fatal("invalid evidence case reported valid")
	}
	// A per-row case runner (no RequiredCases) accepts any non-empty subset of its allowed cases.
	if !(Evidence{Runner: EvidenceStageParseError, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("per-row case runner rejected a single allowed case")
	}
	if (Evidence{Runner: EvidenceStageParseError}).Valid() {
		t.Fatal("case-aware runner accepted empty evidence cases")
	}
	if (Evidence{Runner: EvidenceRunner("bogus")}).Valid() {
		t.Fatal("unknown runner reported valid")
	}
	if (Evidence{Runner: EvidenceFailLoud, Cases: []EvidenceCase{EvidenceCaseAbsent}}).Valid() {
		t.Fatal("case-insensitive runner accepted evidence case")
	}
	if !(Evidence{Runner: EvidenceLenientCommandOutcome}).Valid() {
		t.Fatal("lenient command outcome rejected empty evidence cases")
	}
	if (Evidence{Runner: EvidenceLenientCommandOutcome, Cases: []EvidenceCase{EvidenceCaseAbsent}}).Valid() {
		t.Fatal("lenient command outcome accepted evidence case")
	}
	if (Evidence{Runner: EvidenceDropCommandReply}).Valid() {
		t.Fatal("case-required runner accepted empty evidence cases")
	}
	if !(Evidence{Runner: EvidenceCreateCommandReply, Cases: []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs}}).Valid() {
		t.Fatal("create command reply rejected its target-state evidence cases")
	}
	if (Evidence{Runner: EvidenceCreateCommandReply, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("create command reply accepted stage parse evidence case")
	}
	if (Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("drop command reply accepted stage parse evidence case")
	}
	if !(Evidence{Runner: EvidenceDropDatabaseOutcome, Cases: []EvidenceCase{EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections, EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop}}).Valid() {
		t.Fatal("dropDatabase outcome rejected its dropDatabase evidence cases")
	}
	if (Evidence{Runner: EvidenceDropDatabaseOutcome, Cases: []EvidenceCase{EvidenceCaseWithDocs}}).Valid() {
		t.Fatal("dropDatabase outcome accepted collection target-state evidence case")
	}
	if !(Evidence{Runner: EvidenceListDatabasesOutcome, Cases: []EvidenceCase{EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull}}).Valid() {
		t.Fatal("listDatabases outcome rejected its listDatabases evidence cases")
	}
	if (Evidence{Runner: EvidenceListDatabasesOutcome, Cases: []EvidenceCase{EvidenceCaseDropDatabaseAbsent}}).Valid() {
		t.Fatal("listDatabases outcome accepted dropDatabase evidence case")
	}
	if !(Evidence{Runner: EvidenceListCollectionsReply, Cases: []EvidenceCase{EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly, EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch}}).Valid() {
		t.Fatal("listCollections reply rejected its listCollections evidence cases")
	}
	if (Evidence{Runner: EvidenceListCollectionsReply, Cases: []EvidenceCase{EvidenceCaseAbsent}}).Valid() {
		t.Fatal("listCollections reply accepted target-state evidence case")
	}
	if !(Evidence{Runner: EvidenceMetaParseError, Cases: []EvidenceCase{EvidenceCaseMetaUnknownName}}).Valid() {
		t.Fatal("meta parse error rejected meta evidence case")
	}
	if (Evidence{Runner: EvidenceMetaParseError, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("meta parse error accepted stage parse evidence case")
	}
	if !(Evidence{Runner: EvidenceRenameCommandReply, Cases: []EvidenceCase{EvidenceCaseRenameStateMatrix}}).Valid() {
		t.Fatal("rename command reply rejected state-matrix evidence case")
	}
	if (Evidence{Runner: EvidenceRenameCommandReply, Cases: []EvidenceCase{EvidenceCaseListCollectionsFull}}).Valid() {
		t.Fatal("rename command reply accepted listCollections evidence case")
	}
	if (Evidence{Runner: EvidenceStageParseError, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec, EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("duplicate evidence case reported valid")
	}
}

func TestGuaranteeEqual(t *testing.T) {
	base := Guarantee{
		Atom:        Atom{Family: FamilyOption, Name: "find.batchSize"},
		Region:      "negative",
		Expectation: ExpectationError,
		Compare:     CompareErrorCode,
		Oracle:      OracleStandaloneRejects,
		Placement:   PlacementCommandError,
		Evidence:    Evidence{Runner: EvidenceCommandError},
	}
	withCases := func(g Guarantee, cs ...EvidenceCase) Guarantee {
		g.Evidence.Cases = cs
		return g
	}

	if !base.Equal(base) {
		t.Fatal("a row is not equal to itself")
	}
	// nil vs empty case list compare equal.
	if !withCases(base).Equal(withCases(base, []EvidenceCase{}...)) {
		t.Fatal("nil and empty case lists should compare equal")
	}
	// Same cases in the same order compare equal.
	a := withCases(base, EvidenceCaseAbsent, EvidenceCaseEmpty)
	if !a.Equal(withCases(base, EvidenceCaseAbsent, EvidenceCaseEmpty)) {
		t.Fatal("identical case lists should compare equal")
	}

	// Each field difference is detected.
	for name, mutate := range map[string]func(Guarantee) Guarantee{
		"atom name":   func(g Guarantee) Guarantee { g.Atom.Name = "find.skip"; return g },
		"atom family": func(g Guarantee) Guarantee { g.Atom.Family = FamilyCommand; return g },
		"region":      func(g Guarantee) Guarantee { g.Region = "non-numeric"; return g },
		"expectation": func(g Guarantee) Guarantee { g.Expectation = ExpectationParity; return g },
		"compare":     func(g Guarantee) Guarantee { g.Compare = CompareByteExact; return g },
		"oracle":      func(g Guarantee) Guarantee { g.Oracle = OracleStandaloneOK; return g },
		"placement":   func(g Guarantee) Guarantee { g.Placement = PlacementCursorReply; return g },
		"issue":       func(g Guarantee) Guarantee { g.Issue = "docs/issues/x.md"; return g },
		"runner":      func(g Guarantee) Guarantee { g.Evidence.Runner = EvidenceFailLoud; return g },
		"cases":       func(g Guarantee) Guarantee { g.Evidence.Cases = []EvidenceCase{EvidenceCaseAbsent}; return g },
	} {
		if base.Equal(mutate(base)) {
			t.Errorf("%s difference not detected by Equal", name)
		}
	}
}

func TestRunnersWellFormed(t *testing.T) {
	for token, def := range Runners {
		if def.Name != token {
			t.Errorf("runner %q: Name=%q does not match its key", token, def.Name)
		}
		if !def.Expectation.Valid() {
			t.Errorf("runner %q: invalid expectation %q", token, def.Expectation)
		}
		if !def.Oracle.Valid() {
			t.Errorf("runner %q: invalid oracle %q", token, def.Oracle)
		}
		if len(def.Compare) == 0 {
			t.Errorf("runner %q: no permitted compare modes", token)
		}
		for _, c := range def.Compare {
			if !c.Valid() {
				t.Errorf("runner %q: invalid compare %q", token, c)
			}
		}
		if len(def.Placement) == 0 {
			t.Errorf("runner %q: no permitted placements", token)
		}
		for _, p := range def.Placement {
			if !p.Valid() {
				t.Errorf("runner %q: invalid placement %q", token, p)
			}
		}
		allowed := map[EvidenceCase]bool{}
		for _, c := range def.AllowedCases {
			if !c.Valid() {
				t.Errorf("runner %q: invalid allowed case %q", token, c)
			}
			if allowed[c] {
				t.Errorf("runner %q: duplicate allowed case %q", token, c)
			}
			allowed[c] = true
		}
		for _, c := range def.RequiredCases {
			if !allowed[c] {
				t.Errorf("runner %q: required case %q is not in AllowedCases", token, c)
			}
		}
	}
}

func TestRowConstructors(t *testing.T) {
	// Row derives all four shape fields from a single-shape runner's contract.
	g := Row(EvidenceCommandError, Atom{Family: FamilyOption, Name: "x.y"}, "negative")
	if g.Expectation != ExpectationError || g.Compare != CompareErrorCode || g.Oracle != OracleStandaloneRejects || g.Placement != PlacementCommandError {
		t.Fatalf("Row shape = %+v", g)
	}
	if !g.RunnerConsistent() {
		t.Fatal("Row produced a non-RunnerConsistent row")
	}
	// RowAt picks a permitted compare/placement; expectation/oracle still come from the contract.
	g = RowAt(EvidenceFailLoud, Atom{Name: "$x"}, "decimal", CompareOracleOKMonckoUnsupported, PlacementEvalTime)
	if g.Expectation != ExpectationFailLoud || g.Oracle != OracleStandaloneOK || g.Placement != PlacementEvalTime {
		t.Fatalf("RowAt shape = %+v", g)
	}
	if !g.RunnerConsistent() {
		t.Fatal("RowAt produced a non-RunnerConsistent row")
	}

	for name, fn := range map[string]func(){
		"Row on multi-shape runner":  func() { Row(EvidenceFailLoud, Atom{Name: "$x"}, "r") },
		"RowAt unknown runner":       func() { RowAt(EvidenceRunner("bogus"), Atom{Name: "x"}, "r", CompareByteExact, PlacementCommandReply) },
		"RowAt out-of-set compare":   func() { RowAt(EvidenceCommandError, Atom{Name: "x"}, "r", CompareByteExact, PlacementCommandError) },
		"RowAt out-of-set placement": func() { RowAt(EvidenceCommandError, Atom{Name: "x"}, "r", CompareErrorCode, PlacementCursorReply) },
		"RowAt cases on a caseless runner": func() {
			RowAt(EvidenceCommandError, Atom{Name: "x"}, "r", CompareErrorCode, PlacementCommandError, EvidenceCaseAbsent)
		},
		"RowAt incomplete required case set": func() {
			RowAt(EvidenceCreateCommandReply, Atom{}, "r", CompareByteExact, PlacementCommandReply, EvidenceCaseAbsent)
		},
	} {
		assertRowPanic(t, name, fn)
	}
}

func assertRowPanic(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: expected panic, got none", name)
		}
	}()
	fn()
}

type errString string

func (e errString) Error() string { return string(e) }
