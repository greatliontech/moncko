package surface

import "testing"

func TestRegistryDispatchAndMetadata(t *testing.T) {
	reg := NewRegistry[string](FamilyExpr, func(name string) error { return errString(name) }, []Entry[string]{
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
	_ = NewRegistry[int](FamilyCommand, func(name string) error { return errString(name) }, []Entry[int]{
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

	for _, v := range []EvidenceRunner{EvidenceFailLoud, EvidenceCommandError, EvidenceStageParseError, EvidenceCursorBatch, EvidenceCreateCommandReply, EvidenceDropCommandReply, EvidenceDropDatabaseOutcome, EvidenceLenientCommandOutcome, EvidenceListDatabasesOutcome, EvidenceListCollectionsReply, EvidenceMetaParseError, EvidenceRenameCommandReply, EvidenceExprParity} {
		if !v.Valid() {
			t.Fatalf("EvidenceRunner(%q).Valid() = false", v)
		}
	}
	if EvidenceRunner("bogus").Valid() {
		t.Fatal("bogus evidence runner reported valid")
	}

	for _, v := range []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs, EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections, EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop, EvidenceCaseSortEmptySpec, EvidenceCaseSortDuplicateKey, EvidenceCaseProjectExpressionLookingSubprojection, EvidenceCaseOutNonFinalPosition, EvidenceCaseOutSpecType, EvidenceCaseOutObjectMissingDB, EvidenceCaseOutObjectUnknownField, EvidenceCaseMergeNonFinalPosition, EvidenceCaseMergeObjectUnknownField, EvidenceCaseMergeSpecType, EvidenceCaseMergeEmptyStringTarget, EvidenceCaseMergeIntoCollEmpty, EvidenceCaseMergeObjectMissingInto, EvidenceCaseMergeOnType, EvidenceCaseMergeOnElementType, EvidenceCaseMergeOnEmptyArray, EvidenceCaseMergeOnDuplicateField, EvidenceCaseMergeOnEmptyFieldPath, EvidenceCaseMergeOnTrailingDotFieldPath, EvidenceCaseMergeWhenMatchedType, EvidenceCaseMergeWhenMatchedInvalidMode, EvidenceCaseMergeWhenNotMatchedInvalidMode, EvidenceCaseMergeLetWithoutPipeline, EvidenceCaseMergeLetReservedNew, EvidenceCaseMergeOnFieldPathTooDeep, EvidenceCaseMergeOnAllowedDollarMissingIndex, EvidenceCaseMergeWhenMatchedPipelineElementType, EvidenceCaseMergeWhenMatchedPipelineEmptyStage, EvidenceCaseMergeWhenMatchedPipelineMultiField, EvidenceCaseMergeWhenMatchedPipelineUnknownStage, EvidenceCaseMergeWhenMatchedLookupSpecType, EvidenceCaseMergeWhenMatchedLookupCollectionless, EvidenceCaseMergeWhenMatchedLookupEmptyFrom, EvidenceCaseMergeWhenMatchedLookupObjectFrom, EvidenceCaseMergeWhenMatchedUnionWithSpecType, EvidenceCaseMergeWhenMatchedUnionWithCollectionless, EvidenceCaseMergeWhenMatchedFacetNestedLookup, EvidenceCaseMergeWhenMatchedGraphLookupFromType, EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom, EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom, EvidenceCaseMergeWhenMatchedOutEmptyTarget, EvidenceCaseMergeWhenMatchedOutObjectEmptyColl, EvidenceCaseMergeWhenMatchedMergeEmptyTarget, EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget, EvidenceCaseMergeWhenMatchedMergeOnType, EvidenceCaseMergeWhenMatchedMergeLetType, EvidenceCaseMergeWhenMatchedMergeVersionEmpty, EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement, EvidenceCaseMergeWhenMatchedPipelineBeforeOn, EvidenceCaseMergeFailDiscardCombo, EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly, EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch, EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull, EvidenceCaseMetaNonString, EvidenceCaseMetaUnknownName, EvidenceCaseMetaScoreFeatureFlag, EvidenceCaseMetaScoreDetailsFeatureFlag, EvidenceCaseRenameStateMatrix} {
		if !v.Valid() {
			t.Fatalf("EvidenceCase(%q).Valid() = false", v)
		}
	}
	if EvidenceCase("bogus").Valid() {
		t.Fatal("bogus evidence case reported valid")
	}

	if !(Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{EvidenceCaseAbsent}}).Valid() {
		t.Fatal("valid evidence reported invalid")
	}
	if (Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{"bogus"}}).Valid() {
		t.Fatal("invalid evidence case reported valid")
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
	if !(Evidence{Runner: EvidenceCreateCommandReply, Cases: []EvidenceCase{EvidenceCaseWithDocs}}).Valid() {
		t.Fatal("create command reply rejected target-state evidence case")
	}
	if (Evidence{Runner: EvidenceCreateCommandReply, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("create command reply accepted stage parse evidence case")
	}
	if (Evidence{Runner: EvidenceDropCommandReply, Cases: []EvidenceCase{EvidenceCaseSortEmptySpec}}).Valid() {
		t.Fatal("drop command reply accepted stage parse evidence case")
	}
	if !(Evidence{Runner: EvidenceDropDatabaseOutcome, Cases: []EvidenceCase{EvidenceCaseDropDatabaseRedrop}}).Valid() {
		t.Fatal("dropDatabase outcome rejected dropDatabase evidence case")
	}
	if (Evidence{Runner: EvidenceDropDatabaseOutcome, Cases: []EvidenceCase{EvidenceCaseWithDocs}}).Valid() {
		t.Fatal("dropDatabase outcome accepted collection target-state evidence case")
	}
	if !(Evidence{Runner: EvidenceListDatabasesOutcome, Cases: []EvidenceCase{EvidenceCaseListDatabasesNameOnly}}).Valid() {
		t.Fatal("listDatabases outcome rejected listDatabases evidence case")
	}
	if (Evidence{Runner: EvidenceListDatabasesOutcome, Cases: []EvidenceCase{EvidenceCaseDropDatabaseAbsent}}).Valid() {
		t.Fatal("listDatabases outcome accepted dropDatabase evidence case")
	}
	if !(Evidence{Runner: EvidenceListCollectionsReply, Cases: []EvidenceCase{EvidenceCaseListCollectionsNameFilter}}).Valid() {
		t.Fatal("listCollections reply rejected listCollections evidence case")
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

type errString string

func (e errString) Error() string { return string(e) }
