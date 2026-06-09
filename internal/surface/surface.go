// Package surface defines data-only declarations for MongoDB surface atoms and the executable
// guarantees moncko claims for named input regions. Owning implementation packages declare these rows;
// tests attach evidence to the same rows.
package surface

import (
	"slices"
	"sort"
)

// Family identifies the production surface family an atom belongs to. The same spelling can have
// different semantics in different families, such as expr:$sum vs a group accumulator $sum.
type Family string

const (
	FamilyCommand       Family = "command"
	FamilyOption        Family = "option"
	FamilyNestedOption  Family = "nested-option"
	FamilyIndexOption   Family = "index-option"
	FamilyIndexKey      Family = "index-key"
	FamilyQueryPath     Family = "query-path"
	FamilyQueryPathless Family = "query-pathless"
	FamilyExpr          Family = "expr"
	FamilyStage         Family = "stage"
)

// Atom is a production-recognized surface element. Owner is optional context for atoms whose name is
// not globally descriptive on its own.
type Atom struct {
	Family Family
	Name   string
	Owner  string
}

// Key returns the stable atom key used by meta-tests and evidence maps.
func (a Atom) Key() string { return string(a.Family) + "\x00" + a.Owner + "\x00" + a.Name }

// Expectation is the executable outcome class for one atom+region row.
type Expectation string

const (
	ExpectationParity   Expectation = "parity"
	ExpectationFailLoud Expectation = "fail-loud"
	ExpectationError    Expectation = "error-code"
)

// Valid reports whether e is one of the declared expectation enum values.
func (e Expectation) Valid() bool {
	switch e {
	case ExpectationParity, ExpectationFailLoud, ExpectationError:
		return true
	default:
		return false
	}
}

// Compare is the comparison mode under which a guarantee row is asserted.
type Compare string

const (
	CompareByteExact                 Compare = "byteExact"
	CompareLogicalOrdered            Compare = "logicalOrdered"
	CompareLogicalSet                Compare = "logicalSet"
	CompareBoundedDoubleApprox       Compare = "boundedDoubleApprox"
	CompareCommandOutcome            Compare = "commandOutcome"
	CompareErrorCode                 Compare = "errorCode"
	CompareOracleOKMonckoUnsupported Compare = "oracleOKMonckoUnsupported"
	// CompareNonDeterministic marks a row whose result value is non-deterministic and so is NOT compared
	// value-for-value; the runner's evidence verifies the operator's observable contract instead (parse
	// parity + a value invariant, e.g. $rand → both backends return a double in [0,1)). Used by EvidenceExprRand.
	CompareNonDeterministic Compare = "nonDeterministic"
	// CompareBothReject marks a row where BOTH backends reject the input: moncko loud (recognized-but-
	// unimplemented → Unimplemented), the oracle with its own code. The guarantee is "neither silently
	// succeeds" — moncko's loud code is pinned, the oracle's is intentionally not matched (used for
	// internal-only operators a client cannot meaningfully invoke). Used by EvidenceBothReject.
	CompareBothReject Compare = "bothReject"
)

// Valid reports whether c is one of the declared compare enum values.
func (c Compare) Valid() bool {
	switch c {
	case CompareByteExact, CompareLogicalOrdered, CompareLogicalSet, CompareBoundedDoubleApprox,
		CompareCommandOutcome, CompareErrorCode, CompareOracleOKMonckoUnsupported, CompareNonDeterministic,
		CompareBothReject:
		return true
	default:
		return false
	}
}

// Oracle records the oracle posture for the executable row. This package currently models the
// standalone mongo:8.0.23 oracle used by conformance.
type Oracle string

const (
	OracleStandaloneOK      Oracle = "standaloneOK"
	OracleStandaloneRejects Oracle = "standaloneRejects"
)

// Valid reports whether o is one of the declared oracle posture enum values.
func (o Oracle) Valid() bool {
	switch o {
	case OracleStandaloneOK, OracleStandaloneRejects:
		return true
	default:
		return false
	}
}

// Placement records where a guarantee is observed.
type Placement string

const (
	PlacementCursorReply          Placement = "cursorReply"
	PlacementCommandReply         Placement = "commandReply"
	PlacementCommandError         Placement = "commandError"
	PlacementWriteError           Placement = "writeError"
	PlacementParseTime            Placement = "parseTime"
	PlacementEvalTime             Placement = "evalTime"
	PlacementLiteParse            Placement = "liteParse"
	PlacementContainerRestriction Placement = "containerRestriction"
)

// Valid reports whether p is one of the declared placement enum values.
func (p Placement) Valid() bool {
	switch p {
	case PlacementCursorReply, PlacementCommandReply, PlacementCommandError, PlacementWriteError, PlacementParseTime,
		PlacementEvalTime, PlacementLiteParse, PlacementContainerRestriction:
		return true
	default:
		return false
	}
}

// EvidenceRunner names the test-owned runner family that must provide executable evidence for a row.
// Runner names are data-only selectors; executable mechanics stay in internal/mongotest.
type EvidenceRunner string

const (
	EvidenceFailLoud              EvidenceRunner = "failLoud"
	EvidenceCommandError          EvidenceRunner = "commandError"
	EvidenceStageParseError       EvidenceRunner = "stageParseError"
	EvidenceCursorBatch           EvidenceRunner = "cursorBatch"
	EvidenceCreateCommandReply    EvidenceRunner = "createCommandReply"
	EvidenceDropCommandReply      EvidenceRunner = "dropCommandReply"
	EvidenceDropDatabaseOutcome   EvidenceRunner = "dropDatabaseOutcome"
	EvidenceLenientCommandOutcome EvidenceRunner = "lenientCommandOutcome"
	EvidenceListDatabasesOutcome  EvidenceRunner = "listDatabasesOutcome"
	EvidenceListCollectionsReply  EvidenceRunner = "listCollectionsReply"
	EvidenceMetaParseError        EvidenceRunner = "metaParseError"
	EvidenceRenameCommandReply    EvidenceRunner = "renameCommandReply"
	EvidenceExprParity            EvidenceRunner = "exprParity"
	EvidenceExprEvalError         EvidenceRunner = "exprEvalError"
	EvidenceExprParseError        EvidenceRunner = "exprParseError"
	EvidenceExprTree              EvidenceRunner = "exprTree"
	EvidenceExprRand              EvidenceRunner = "exprRand"
	EvidenceQueryTree             EvidenceRunner = "queryTree"
	EvidenceCommandDifferential   EvidenceRunner = "commandDifferential"
	EvidenceStageDifferential     EvidenceRunner = "stageDifferential"
	EvidenceBothReject            EvidenceRunner = "bothReject"
)

// The set of valid evidence-runner tokens is the key set of Runners (below); a runner's validity is its
// membership there, checked via Evidence.Valid. There is deliberately no separate EvidenceRunner.Valid
// switch — that would be a second copy of the runner set.

// EvidenceCase names a semantic case a runner must cover for a row. Cases are intentionally data-only;
// mongotest owns the concrete setup that realizes them.
type EvidenceCase string

const (
	EvidenceCaseAbsent                                    EvidenceCase = "absent"
	EvidenceCaseEmpty                                     EvidenceCase = "empty"
	EvidenceCaseWithDocs                                  EvidenceCase = "withDocs"
	EvidenceCaseDropDatabaseSingleCollection              EvidenceCase = "dropDatabaseSingleCollection"
	EvidenceCaseDropDatabaseMultipleCollections           EvidenceCase = "dropDatabaseMultipleCollections"
	EvidenceCaseDropDatabaseAbsent                        EvidenceCase = "dropDatabaseAbsent"
	EvidenceCaseDropDatabaseRedrop                        EvidenceCase = "dropDatabaseRedrop"
	EvidenceCaseSortEmptySpec                             EvidenceCase = "sortEmptySpec"
	EvidenceCaseSortDuplicateKey                          EvidenceCase = "sortDuplicateKey"
	EvidenceCaseProjectExpressionLookingSubprojection     EvidenceCase = "projectExpressionLookingSubprojection"
	EvidenceCaseOutNonFinalPosition                       EvidenceCase = "outNonFinalPosition"
	EvidenceCaseOutSpecType                               EvidenceCase = "outSpecType"
	EvidenceCaseOutObjectMissingDB                        EvidenceCase = "outObjectMissingDB"
	EvidenceCaseOutObjectUnknownField                     EvidenceCase = "outObjectUnknownField"
	EvidenceCaseMergeNonFinalPosition                     EvidenceCase = "mergeNonFinalPosition"
	EvidenceCaseMergeObjectUnknownField                   EvidenceCase = "mergeObjectUnknownField"
	EvidenceCaseMergeSpecType                             EvidenceCase = "mergeSpecType"
	EvidenceCaseMergeEmptyStringTarget                    EvidenceCase = "mergeEmptyStringTarget"
	EvidenceCaseMergeIntoCollEmpty                        EvidenceCase = "mergeIntoCollEmpty"
	EvidenceCaseMergeObjectMissingInto                    EvidenceCase = "mergeObjectMissingInto"
	EvidenceCaseMergeOnType                               EvidenceCase = "mergeOnType"
	EvidenceCaseMergeOnElementType                        EvidenceCase = "mergeOnElementType"
	EvidenceCaseMergeOnEmptyArray                         EvidenceCase = "mergeOnEmptyArray"
	EvidenceCaseMergeOnDuplicateField                     EvidenceCase = "mergeOnDuplicateField"
	EvidenceCaseMergeOnEmptyFieldPath                     EvidenceCase = "mergeOnEmptyFieldPath"
	EvidenceCaseMergeOnTrailingDotFieldPath               EvidenceCase = "mergeOnTrailingDotFieldPath"
	EvidenceCaseMergeWhenMatchedType                      EvidenceCase = "mergeWhenMatchedType"
	EvidenceCaseMergeWhenMatchedInvalidMode               EvidenceCase = "mergeWhenMatchedInvalidMode"
	EvidenceCaseMergeWhenNotMatchedInvalidMode            EvidenceCase = "mergeWhenNotMatchedInvalidMode"
	EvidenceCaseMergeLetWithoutPipeline                   EvidenceCase = "mergeLetWithoutPipeline"
	EvidenceCaseMergeLetReservedNew                       EvidenceCase = "mergeLetReservedNew"
	EvidenceCaseMergeOnFieldPathTooDeep                   EvidenceCase = "mergeOnFieldPathTooDeep"
	EvidenceCaseMergeOnAllowedDollarMissingIndex          EvidenceCase = "mergeOnAllowedDollarMissingIndex"
	EvidenceCaseMergeWhenMatchedPipelineElementType       EvidenceCase = "mergeWhenMatchedPipelineElementType"
	EvidenceCaseMergeWhenMatchedPipelineEmptyStage        EvidenceCase = "mergeWhenMatchedPipelineEmptyStage"
	EvidenceCaseMergeWhenMatchedPipelineMultiField        EvidenceCase = "mergeWhenMatchedPipelineMultiField"
	EvidenceCaseMergeWhenMatchedPipelineUnknownStage      EvidenceCase = "mergeWhenMatchedPipelineUnknownStage"
	EvidenceCaseMergeWhenMatchedLookupSpecType            EvidenceCase = "mergeWhenMatchedLookupSpecType"
	EvidenceCaseMergeWhenMatchedLookupCollectionless      EvidenceCase = "mergeWhenMatchedLookupCollectionless"
	EvidenceCaseMergeWhenMatchedLookupEmptyFrom           EvidenceCase = "mergeWhenMatchedLookupEmptyFrom"
	EvidenceCaseMergeWhenMatchedLookupObjectFrom          EvidenceCase = "mergeWhenMatchedLookupObjectFrom"
	EvidenceCaseMergeWhenMatchedUnionWithSpecType         EvidenceCase = "mergeWhenMatchedUnionWithSpecType"
	EvidenceCaseMergeWhenMatchedUnionWithCollectionless   EvidenceCase = "mergeWhenMatchedUnionWithCollectionless"
	EvidenceCaseMergeWhenMatchedFacetNestedLookup         EvidenceCase = "mergeWhenMatchedFacetNestedLookup"
	EvidenceCaseMergeWhenMatchedGraphLookupFromType       EvidenceCase = "mergeWhenMatchedGraphLookupFromType"
	EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom      EvidenceCase = "mergeWhenMatchedGraphLookupEmptyFrom"
	EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom     EvidenceCase = "mergeWhenMatchedGraphLookupObjectFrom"
	EvidenceCaseMergeWhenMatchedOutEmptyTarget            EvidenceCase = "mergeWhenMatchedOutEmptyTarget"
	EvidenceCaseMergeWhenMatchedOutObjectEmptyColl        EvidenceCase = "mergeWhenMatchedOutObjectEmptyColl"
	EvidenceCaseMergeWhenMatchedMergeEmptyTarget          EvidenceCase = "mergeWhenMatchedMergeEmptyTarget"
	EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget    EvidenceCase = "mergeWhenMatchedMergeObjectEmptyTarget"
	EvidenceCaseMergeWhenMatchedMergeOnType               EvidenceCase = "mergeWhenMatchedMergeOnType"
	EvidenceCaseMergeWhenMatchedMergeLetType              EvidenceCase = "mergeWhenMatchedMergeLetType"
	EvidenceCaseMergeWhenMatchedMergeVersionEmpty         EvidenceCase = "mergeWhenMatchedMergeVersionEmpty"
	EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement EvidenceCase = "mergeWhenMatchedMergeInnerPipelineElement"
	EvidenceCaseMergeWhenMatchedPipelineBeforeOn          EvidenceCase = "mergeWhenMatchedPipelineBeforeOn"
	EvidenceCaseMergeFailDiscardCombo                     EvidenceCase = "mergeFailDiscardCombo"
	EvidenceCaseListCollectionsFull                       EvidenceCase = "listCollectionsFull"
	EvidenceCaseListCollectionsNameOnly                   EvidenceCase = "listCollectionsNameOnly"
	EvidenceCaseListCollectionsNameFilter                 EvidenceCase = "listCollectionsNameFilter"
	EvidenceCaseListCollectionsNameFilterNoMatch          EvidenceCase = "listCollectionsNameFilterNoMatch"
	EvidenceCaseListDatabasesNameOnly                     EvidenceCase = "listDatabasesNameOnly"
	EvidenceCaseListDatabasesFull                         EvidenceCase = "listDatabasesFull"
	EvidenceCaseMetaNonString                             EvidenceCase = "metaNonString"
	EvidenceCaseMetaUnknownName                           EvidenceCase = "metaUnknownName"
	EvidenceCaseMetaScoreFeatureFlag                      EvidenceCase = "metaScoreFeatureFlag"
	EvidenceCaseMetaScoreDetailsFeatureFlag               EvidenceCase = "metaScoreDetailsFeatureFlag"
	EvidenceCaseRenameStateMatrix                         EvidenceCase = "renameStateMatrix"
	// EvidenceCaseExprRangedArity / EvidenceCaseExprFixedArity are the expr structural-parse-error cases
	// (docs/design/surface.md §3.2): an expression operator invoked with the wrong argument COUNT, rejected at
	// parse time. mongod splits the code by arity SHAPE — a RANGED operator (a declared [min,max], e.g.
	// $round/$trunc/$range) raises CodeRangedArity (28667, ExpressionRangedArity); a FIXED operator (exactly N
	// args, e.g. $bitNot/$pow/$log/$atan2) raises CodeExprArity (16020, ExpressionFixedArity). Each case maps 1:1
	// to its code (exprParseErrorExpectedCode), so they are distinct cases, not one. The structural axis is
	// orthogonal to a region's operand-kind axis (region-outcome-split): arity characterizes the EXPRESSION
	// shape, not the operand.
	EvidenceCaseExprRangedArity EvidenceCase = "exprRangedArity"
	EvidenceCaseExprFixedArity  EvidenceCase = "exprFixedArity"
)

// Valid reports whether c is one of the declared evidence case enum values.
func (c EvidenceCase) Valid() bool {
	switch c {
	case EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs,
		EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections,
		EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop,
		EvidenceCaseSortEmptySpec, EvidenceCaseSortDuplicateKey, EvidenceCaseProjectExpressionLookingSubprojection,
		EvidenceCaseOutNonFinalPosition, EvidenceCaseOutSpecType, EvidenceCaseOutObjectMissingDB,
		EvidenceCaseOutObjectUnknownField, EvidenceCaseMergeNonFinalPosition, EvidenceCaseMergeObjectUnknownField,
		EvidenceCaseMergeSpecType, EvidenceCaseMergeEmptyStringTarget, EvidenceCaseMergeIntoCollEmpty,
		EvidenceCaseMergeObjectMissingInto, EvidenceCaseMergeOnType, EvidenceCaseMergeOnElementType,
		EvidenceCaseMergeOnEmptyArray, EvidenceCaseMergeOnDuplicateField, EvidenceCaseMergeOnEmptyFieldPath,
		EvidenceCaseMergeOnTrailingDotFieldPath, EvidenceCaseMergeWhenMatchedType,
		EvidenceCaseMergeWhenMatchedInvalidMode, EvidenceCaseMergeWhenNotMatchedInvalidMode,
		EvidenceCaseMergeLetWithoutPipeline, EvidenceCaseMergeLetReservedNew,
		EvidenceCaseMergeOnFieldPathTooDeep, EvidenceCaseMergeOnAllowedDollarMissingIndex,
		EvidenceCaseMergeWhenMatchedPipelineElementType, EvidenceCaseMergeWhenMatchedPipelineEmptyStage,
		EvidenceCaseMergeWhenMatchedPipelineMultiField, EvidenceCaseMergeWhenMatchedPipelineUnknownStage,
		EvidenceCaseMergeWhenMatchedLookupSpecType, EvidenceCaseMergeWhenMatchedLookupCollectionless,
		EvidenceCaseMergeWhenMatchedLookupEmptyFrom, EvidenceCaseMergeWhenMatchedLookupObjectFrom,
		EvidenceCaseMergeWhenMatchedUnionWithSpecType, EvidenceCaseMergeWhenMatchedUnionWithCollectionless,
		EvidenceCaseMergeWhenMatchedFacetNestedLookup, EvidenceCaseMergeWhenMatchedGraphLookupFromType,
		EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom, EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom,
		EvidenceCaseMergeWhenMatchedOutEmptyTarget, EvidenceCaseMergeWhenMatchedOutObjectEmptyColl,
		EvidenceCaseMergeWhenMatchedMergeEmptyTarget, EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget,
		EvidenceCaseMergeWhenMatchedMergeOnType, EvidenceCaseMergeWhenMatchedMergeLetType,
		EvidenceCaseMergeWhenMatchedMergeVersionEmpty, EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement,
		EvidenceCaseMergeWhenMatchedPipelineBeforeOn, EvidenceCaseMergeFailDiscardCombo,
		EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly,
		EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch,
		EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull,
		EvidenceCaseMetaNonString, EvidenceCaseMetaUnknownName,
		EvidenceCaseMetaScoreFeatureFlag, EvidenceCaseMetaScoreDetailsFeatureFlag,
		EvidenceCaseRenameStateMatrix, EvidenceCaseExprRangedArity, EvidenceCaseExprFixedArity:
		return true
	default:
		return false
	}
}

// Evidence binds a guarantee row to the test-owned runner that must prove it and to any semantic cases
// that runner must cover.
type Evidence struct {
	Runner EvidenceRunner
	Cases  []EvidenceCase
}

// RunnerDef is the data-only contract for one evidence-runner token (docs/design/surface.md §8.1): the
// row-shape every guarantee using that runner must have, plus its case domain. It is the single source the
// production row helpers build from and the meta-tests validate against — collapsing the triplication where
// production set the shape, a mongotest predicate re-checked it, and allowsCase owned the case half.
//
// Expectation and Oracle are scalar. Compare and Placement are PERMITTED SETS (one element for most
// runners): exprParity varies Compare by region (byteExact/logicalOrdered/boundedDoubleApprox); failLoud
// varies Placement by where the loud-fail surfaces (parseTime / evalTime / commandError). A runner is
// caseless iff AllowedCases is empty; a case-aware runner's row carries a non-empty subset of AllowedCases
// that includes every RequiredCase.
type RunnerDef struct {
	Name          EvidenceRunner
	Expectation   Expectation
	Oracle        Oracle
	Compare       []Compare
	Placement     []Placement
	AllowedCases  []EvidenceCase
	RequiredCases []EvidenceCase
}

// Runners is the registry of runner contracts, one record per EvidenceRunner token. Treat it as
// read-only; TestRunnersWellFormed guards its in-tree shape.
var Runners = map[EvidenceRunner]RunnerDef{
	EvidenceFailLoud: {
		Name:        EvidenceFailLoud,
		Expectation: ExpectationFailLoud,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareOracleOKMonckoUnsupported},
		Placement:   []Placement{PlacementParseTime, PlacementEvalTime, PlacementCommandError},
	},
	EvidenceCommandError: {
		Name:        EvidenceCommandError,
		Expectation: ExpectationError,
		Oracle:      OracleStandaloneRejects,
		Compare:     []Compare{CompareErrorCode},
		Placement:   []Placement{PlacementCommandError},
	},
	EvidenceStageParseError: {
		Name:        EvidenceStageParseError,
		Expectation: ExpectationError,
		Oracle:      OracleStandaloneRejects,
		Compare:     []Compare{CompareErrorCode},
		Placement:   []Placement{PlacementParseTime},
		AllowedCases: []EvidenceCase{
			EvidenceCaseSortEmptySpec, EvidenceCaseSortDuplicateKey, EvidenceCaseProjectExpressionLookingSubprojection,
			EvidenceCaseOutNonFinalPosition, EvidenceCaseOutSpecType, EvidenceCaseOutObjectMissingDB,
			EvidenceCaseOutObjectUnknownField, EvidenceCaseMergeNonFinalPosition, EvidenceCaseMergeObjectUnknownField,
			EvidenceCaseMergeSpecType, EvidenceCaseMergeEmptyStringTarget, EvidenceCaseMergeIntoCollEmpty,
			EvidenceCaseMergeObjectMissingInto, EvidenceCaseMergeOnType, EvidenceCaseMergeOnElementType,
			EvidenceCaseMergeOnEmptyArray, EvidenceCaseMergeOnDuplicateField, EvidenceCaseMergeOnEmptyFieldPath,
			EvidenceCaseMergeOnTrailingDotFieldPath, EvidenceCaseMergeWhenMatchedType,
			EvidenceCaseMergeWhenMatchedInvalidMode, EvidenceCaseMergeWhenNotMatchedInvalidMode,
			EvidenceCaseMergeLetWithoutPipeline, EvidenceCaseMergeLetReservedNew,
			EvidenceCaseMergeOnFieldPathTooDeep, EvidenceCaseMergeOnAllowedDollarMissingIndex,
			EvidenceCaseMergeWhenMatchedPipelineElementType, EvidenceCaseMergeWhenMatchedPipelineEmptyStage,
			EvidenceCaseMergeWhenMatchedPipelineMultiField, EvidenceCaseMergeWhenMatchedPipelineUnknownStage,
			EvidenceCaseMergeWhenMatchedLookupSpecType, EvidenceCaseMergeWhenMatchedLookupCollectionless,
			EvidenceCaseMergeWhenMatchedLookupEmptyFrom, EvidenceCaseMergeWhenMatchedLookupObjectFrom,
			EvidenceCaseMergeWhenMatchedUnionWithSpecType, EvidenceCaseMergeWhenMatchedUnionWithCollectionless,
			EvidenceCaseMergeWhenMatchedFacetNestedLookup, EvidenceCaseMergeWhenMatchedGraphLookupFromType,
			EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom, EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom,
			EvidenceCaseMergeWhenMatchedOutEmptyTarget, EvidenceCaseMergeWhenMatchedOutObjectEmptyColl,
			EvidenceCaseMergeWhenMatchedMergeEmptyTarget, EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget,
			EvidenceCaseMergeWhenMatchedMergeOnType, EvidenceCaseMergeWhenMatchedMergeLetType,
			EvidenceCaseMergeWhenMatchedMergeVersionEmpty, EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement,
			EvidenceCaseMergeWhenMatchedPipelineBeforeOn, EvidenceCaseMergeFailDiscardCombo,
		},
	},
	EvidenceCursorBatch: {
		Name:        EvidenceCursorBatch,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact},
		Placement:   []Placement{PlacementCursorReply},
	},
	EvidenceCreateCommandReply: {
		Name:          EvidenceCreateCommandReply,
		Expectation:   ExpectationParity,
		Oracle:        OracleStandaloneOK,
		Compare:       []Compare{CompareByteExact},
		Placement:     []Placement{PlacementCommandReply},
		AllowedCases:  []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs},
		RequiredCases: []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs},
	},
	EvidenceDropCommandReply: {
		Name:          EvidenceDropCommandReply,
		Expectation:   ExpectationParity,
		Oracle:        OracleStandaloneOK,
		Compare:       []Compare{CompareByteExact},
		Placement:     []Placement{PlacementCommandReply},
		AllowedCases:  []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs},
		RequiredCases: []EvidenceCase{EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs},
	},
	EvidenceDropDatabaseOutcome: {
		Name:        EvidenceDropDatabaseOutcome,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareCommandOutcome},
		Placement:   []Placement{PlacementCommandReply},
		AllowedCases: []EvidenceCase{
			EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections,
			EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop,
		},
		RequiredCases: []EvidenceCase{
			EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections,
			EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop,
		},
	},
	EvidenceLenientCommandOutcome: {
		Name:        EvidenceLenientCommandOutcome,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareCommandOutcome},
		Placement:   []Placement{PlacementCommandReply},
	},
	EvidenceListDatabasesOutcome: {
		Name:          EvidenceListDatabasesOutcome,
		Expectation:   ExpectationParity,
		Oracle:        OracleStandaloneOK,
		Compare:       []Compare{CompareCommandOutcome},
		Placement:     []Placement{PlacementCommandReply},
		AllowedCases:  []EvidenceCase{EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull},
		RequiredCases: []EvidenceCase{EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull},
	},
	EvidenceListCollectionsReply: {
		Name:        EvidenceListCollectionsReply,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareLogicalSet},
		Placement:   []Placement{PlacementCursorReply},
		AllowedCases: []EvidenceCase{
			EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly,
			EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch,
		},
		RequiredCases: []EvidenceCase{
			EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly,
			EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch,
		},
	},
	EvidenceMetaParseError: {
		Name:        EvidenceMetaParseError,
		Expectation: ExpectationError,
		Oracle:      OracleStandaloneRejects,
		Compare:     []Compare{CompareErrorCode},
		Placement:   []Placement{PlacementParseTime},
		AllowedCases: []EvidenceCase{
			EvidenceCaseMetaNonString, EvidenceCaseMetaUnknownName,
			EvidenceCaseMetaScoreFeatureFlag, EvidenceCaseMetaScoreDetailsFeatureFlag,
		},
	},
	EvidenceRenameCommandReply: {
		Name:          EvidenceRenameCommandReply,
		Expectation:   ExpectationParity,
		Oracle:        OracleStandaloneOK,
		Compare:       []Compare{CompareByteExact},
		Placement:     []Placement{PlacementCommandReply},
		AllowedCases:  []EvidenceCase{EvidenceCaseRenameStateMatrix},
		RequiredCases: []EvidenceCase{EvidenceCaseRenameStateMatrix},
	},
	EvidenceExprParity: {
		Name:        EvidenceExprParity,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact, CompareLogicalOrdered, CompareBoundedDoubleApprox},
		Placement:   []Placement{PlacementEvalTime},
	},
	// EvidenceExprEvalError is the per-outcome ERROR region's runner (docs/design/surface.md §3.1): on the
	// kinds an expr atom rejects (a non-numeric operand to a math op), both backends raise an eval-time error
	// and the differential compares the MongoDB error code. It is the error twin of EvidenceExprParity, used
	// by the error region a §3.1-honest partition splits off its success region (region-outcome-split).
	EvidenceExprEvalError: {
		Name:        EvidenceExprEvalError,
		Expectation: ExpectationError,
		Oracle:      OracleStandaloneRejects,
		Compare:     []Compare{CompareErrorCode},
		Placement:   []Placement{PlacementEvalTime},
	},
	// EvidenceExprParseError is the expr STRUCTURAL-parse-error runner (docs/design/surface.md §3.2): an
	// expression atom's input-validation surface where the malformation is the EXPRESSION SHAPE (an argument
	// count outside [min,max]) rather than an operand kind — rejected at PARSE time, before any document flows.
	// It is the expr twin of EvidenceStageParseError/MetaParseError (same error/standaloneRejects/errorCode/
	// parseTime shape, scoped to FamilyExpr), and the structural-axis analog of EvidenceExprEvalError: the two
	// error axes are modeled separately (region-outcome-split) — operand kind → regions, structure → these
	// rows. Case-aware; the case maps 1:1 to the probed code (exprParseErrorExpectedCode), the single source.
	EvidenceExprParseError: {
		Name:         EvidenceExprParseError,
		Expectation:  ExpectationError,
		Oracle:       OracleStandaloneRejects,
		Compare:      []Compare{CompareErrorCode},
		Placement:    []Placement{PlacementParseTime},
		AllowedCases: []EvidenceCase{EvidenceCaseExprRangedArity, EvidenceCaseExprFixedArity},
	},
	// EvidenceExprTree attributes the combinator/control operators ($cond/$ifNull/$switch/$let/$literal/
	// $const/$expr) — which have no operand-kind partition (the result kind is a sub-expression's, §3.1) —
	// to the compositional expression-tree differential (genExpr in mongotest), which exercises each as a
	// tree node inside an $expr filter and byte-exactly compares the selected documents (ordered by _id):
	// the docs echo verbatim through the filter, so byteExact is the precise guarantee its evidence proves
	// (the same comparator EvidenceQueryTree declares for the matcher; TestDiffExprRapid → findProbe →
	// bsoncompare.ByteExact()).
	EvidenceExprTree: {
		Name:        EvidenceExprTree,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact},
		Placement:   []Placement{PlacementEvalTime},
	},
	// EvidenceExprRand attributes $rand, whose result is non-deterministic: the differential verifies the
	// observable contract (parse-outcome parity + every produced value is a double in [0,1)) rather than a
	// value comparison — hence CompareNonDeterministic.
	EvidenceExprRand: {
		Name:        EvidenceExprRand,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareNonDeterministic},
		Placement:   []Placement{PlacementEvalTime},
	},
	// EvidenceCommandDifferential attributes an implemented COMMAND atom (aggregate/update/findAndModify/
	// getMore/killCursors/createIndexes/endSessions/buildInfo) to the broad differential that already
	// exercises its reply — there is no single inspectable generator for commands (unlike genExpr/genFilter),
	// so the evidence is a hand-mapped command→test(s) list rather than a genXOps membership mirror; it is
	// non-vacuous because a named command differential cannot stop issuing its command. Evidence-mapped (no
	// payload twin). Compare is a permitted SET (the §8.1 set-valued wrinkle): byteExact where the reply
	// documents echo verbatim (aggregate results, getMore batch), logicalOrdered where the differential
	// compares projected outcome fields / shape / a value subset (write results, killCursors counts,
	// buildInfo version) — each row declares the compare its evidence actually proves. Placement spans
	// commandReply and cursorReply (aggregate/getMore).
	EvidenceCommandDifferential: {
		Name:        EvidenceCommandDifferential,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact, CompareLogicalOrdered},
		Placement:   []Placement{PlacementCommandReply, PlacementCursorReply},
	},
	// EvidenceStageDifferential attributes an implemented pipeline STAGE atom to the broad differential that
	// already exercises its output — the stage analogue of EvidenceCommandDifferential (a hand-mapped
	// stage→test(s) cite list, no generator mirror; non-vacuous because the cited differential emits the
	// stage's spelling). Evidence-mapped (no payload twin). Compare is a permitted set matching each cited
	// differential's comparison: byteExact where it byte-compares the output (the aggregate-pipeline
	// passthrough stages, whose differential uses byteExactSpec), logicalOrdered for the stages whose
	// differential uses the logical compare (server-constructed output order), and nonDeterministic for
	// $sample (random docs — the differential checks sample cardinality, not document identity). Placement
	// cursorReply.
	EvidenceStageDifferential: {
		Name:        EvidenceStageDifferential,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact, CompareLogicalOrdered, CompareNonDeterministic},
		Placement:   []Placement{PlacementCursorReply},
	},
	// EvidenceQueryTree attributes the implemented query operators (path: $eq/$gt/…/$bits*/$regex; pathless:
	// $and/$or/$nor/$comment/$expr) — matcher nodes whose guarantee is that moncko selects the same
	// documents as the oracle, with no operand-kind partition (the matcher analogue of EvidenceExprTree). It
	// is evidenced by the compositional matcher-tree differential (genFilter in mongotest, run by
	// TestDiffFindRapid), which exercises each as a filter node and byte-exactly compares the selected
	// documents (ordered by _id) in the find cursor reply.
	EvidenceQueryTree: {
		Name:        EvidenceQueryTree,
		Expectation: ExpectationParity,
		Oracle:      OracleStandaloneOK,
		Compare:     []Compare{CompareByteExact},
		Placement:   []Placement{PlacementCursorReply},
	},
	// EvidenceBothReject attributes recognized-but-unimplemented atoms the oracle ALSO rejects (with its own
	// code) while moncko loud-fails (Unimplemented): the differential verifies BOTH reject (neither silently
	// succeeds), pinning moncko's loud code; the oracle's code is intentionally not matched (CompareBothReject).
	// Placement spans parseTime (internal expr/query operators rejected during parsing, e.g. $_internalSortKey)
	// and commandError (recognized commands the oracle rejects, e.g. the Atlas-only search-index commands) —
	// the test treats them identically (both reject), so it is one runner permitting a placement set.
	EvidenceBothReject: {
		Name:        EvidenceBothReject,
		Expectation: ExpectationFailLoud,
		Oracle:      OracleStandaloneRejects,
		Compare:     []Compare{CompareBothReject},
		Placement:   []Placement{PlacementParseTime, PlacementCommandError},
	},
}

// Valid reports whether e names a declared runner and carries a runner-compatible case set: every case is
// in the runner's AllowedCases, the case set is non-empty iff the runner is case-aware (AllowedCases
// non-empty), and every RequiredCase is present.
func (e Evidence) Valid() bool {
	def, ok := Runners[e.Runner]
	if !ok {
		return false
	}
	allowed := make(map[EvidenceCase]bool, len(def.AllowedCases))
	for _, c := range def.AllowedCases {
		allowed[c] = true
	}
	seen := map[EvidenceCase]bool{}
	for _, c := range e.Cases {
		if !c.Valid() || seen[c] || !allowed[c] {
			return false
		}
		seen[c] = true
	}
	// Caseless ⟺ no allowed cases; a case-aware runner requires at least one case.
	if (len(def.AllowedCases) == 0) != (len(e.Cases) == 0) {
		return false
	}
	for _, c := range def.RequiredCases {
		if !seen[c] {
			return false
		}
	}
	return true
}

// Guarantee is one executable guarantee for a named input/context region of a surface atom. Issue is an
// optional implementation note explaining why the current executable guarantee is weaker than byte-exact
// parity or remains fail-loud; it is not test evidence.
type Guarantee struct {
	Atom        Atom
	Region      string
	Expectation Expectation
	Compare     Compare
	Oracle      Oracle
	Placement   Placement
	Evidence    Evidence
	Issue       string
}

// Key returns the stable row key. Rows are unique by atom+region.
func (g Guarantee) Key() string { return g.Atom.Key() + "\x00" + g.Region }

// Equal reports whether two guarantee rows are identical in every field. Guarantee is not comparable with
// == because Evidence.Cases is a slice; the comparable fields use == and the case list uses slices.Equal
// (which, unlike a deep compare, treats a nil and an empty case list as equal).
func (g Guarantee) Equal(o Guarantee) bool {
	return g.Atom == o.Atom &&
		g.Region == o.Region &&
		g.Expectation == o.Expectation &&
		g.Compare == o.Compare &&
		g.Oracle == o.Oracle &&
		g.Placement == o.Placement &&
		g.Issue == o.Issue &&
		g.Evidence.Runner == o.Evidence.Runner &&
		slices.Equal(g.Evidence.Cases, o.Evidence.Cases)
}

// RunnerConsistent reports whether the row's shape matches its evidence runner's contract (RunnerDef):
// expectation and oracle equal, compare and placement within the runner's permitted sets, and the
// evidence (runner + cases) valid. It is the single row-shape check the meta-tests use, replacing the
// per-runner isXSurface predicates (docs/design/surface.md §8.1).
func (g Guarantee) RunnerConsistent() bool {
	def, ok := Runners[g.Evidence.Runner]
	if !ok {
		return false
	}
	return g.Expectation == def.Expectation &&
		g.Oracle == def.Oracle &&
		slices.Contains(def.Compare, g.Compare) &&
		slices.Contains(def.Placement, g.Placement) &&
		g.Evidence.Valid()
}

func mustRunner(runner EvidenceRunner) RunnerDef {
	def, ok := Runners[runner]
	if !ok {
		panic("surface: unknown evidence runner " + string(runner))
	}
	return def
}

// Row builds a guarantee row for a single-shape runner from its contract (docs/design/surface.md §8.1):
// expectation, oracle, compare, and placement all come from Runners[runner], which must declare exactly
// one compare and one placement. cases are the row's evidence cases. Production builds rows through Row /
// RowAt so a row cannot drift from its runner contract; a malformed declaration panics at construction (a
// static-declaration programmer error), and the resulting Guarantee is RunnerConsistent by construction.
func Row(runner EvidenceRunner, atom Atom, region string, cases ...EvidenceCase) Guarantee {
	def := mustRunner(runner)
	if len(def.Compare) != 1 || len(def.Placement) != 1 {
		panic("surface: Row requires a single-shape runner; use RowAt for " + string(runner))
	}
	return RowAt(runner, atom, region, def.Compare[0], def.Placement[0], cases...)
}

// RowAt builds a guarantee row for a runner whose compare or placement is one of several permitted values
// (exprParity spans compares by region; failLoud spans placements by where the loud-fail surfaces).
// compare and placement must be within the runner's permitted sets; expectation and oracle come from the
// contract. It panics on an unknown runner, an out-of-set compare/placement, or invalid evidence.
func RowAt(runner EvidenceRunner, atom Atom, region string, compare Compare, placement Placement, cases ...EvidenceCase) Guarantee {
	def := mustRunner(runner)
	if !slices.Contains(def.Compare, compare) {
		panic("surface: compare " + string(compare) + " not permitted for runner " + string(runner))
	}
	if !slices.Contains(def.Placement, placement) {
		panic("surface: placement " + string(placement) + " not permitted for runner " + string(runner))
	}
	g := Guarantee{
		Atom:        atom,
		Region:      region,
		Expectation: def.Expectation,
		Compare:     compare,
		Oracle:      def.Oracle,
		Placement:   placement,
		Evidence:    Evidence{Runner: runner, Cases: cases},
	}
	if !g.Evidence.Valid() {
		panic("surface: invalid evidence for runner " + string(runner) + " region " + region)
	}
	return g
}

// Entry is one named production surface entry with its family-typed executable payload. Exec is opaque to
// this package; owning family packages dispatch and call it with their own concrete type.
type Entry[T any] struct {
	Name       string
	Atom       Atom
	Exec       T
	Guarantees []Guarantee
}

// Catalogue is the non-generic metadata view used by tests and docs tooling. Execution remains typed via
// Registry[T].
type Catalogue interface {
	Family() Family
	Names() []string
	Guarantees() []Guarantee
}

// StageMeta is the data-only constraint metadata for a pipeline-stage atom, as MongoDB defines it: the
// properties a parser and the rapid generators need that are not the parser itself. It is read by
// internal/pipeline for placement/validation and (later) by internal/mongotest generators
// (docs/design/surface.md §4, §12.1). The type is spine vocabulary; instances live in internal/catalogue.
type StageMeta struct {
	FacetDisallowed      bool // rejected inside $facet (CodeFacetStageNotAllowed)
	WriteStage           bool // $out/$merge — final position only, never in a sub-pipeline
	CollectionlessSource bool // a collectionless source stage (e.g. $documents)
	UpdateAllowed        bool // permitted as an update-pipeline stage
}

// AtomDecl is one atom's data-only declaration on the spine: its identity and its guarantee rows. It
// carries no executable payload — Exec attaches in the owning family package (Bind) and evidence
// attaches in internal/mongotest. Definition-metadata fields grow per family as the catalogue
// migration proceeds (docs/design/surface.md §12.1).
type AtomDecl struct {
	Atom       Atom
	Guarantees []Guarantee
}

// FamilyCatalogue is the data-only spine for one family: every in-scope atom plus the family's
// unknown-name and unimplemented routing rules. It owns "what exists" and "what is promised"; a family
// package binds typed Exec against it with Bind (docs/design/surface.md §4–§6). It holds no executable
// payload and has no global registration side effect — callers construct and bind it explicitly.
type FamilyCatalogue struct {
	family        Family
	unknown       func(string) error
	unimplemented func(string) error
	decls         map[string]AtomDecl
}

// NewFamilyCatalogue builds a family catalogue. It panics on malformed declarations because the
// catalogue is a package-level production declaration and a duplicate atom name would make the surface
// ambiguous. unknown routes a name absent from the spine; unimplemented routes a declared atom with no
// bound Exec (docs/design/surface.md §6).
func NewFamilyCatalogue(family Family, unknown, unimplemented func(string) error, decls []AtomDecl) FamilyCatalogue {
	if family == "" {
		panic("surface: empty catalogue family")
	}
	if unknown == nil {
		panic("surface: nil catalogue unknown function")
	}
	if unimplemented == nil {
		panic("surface: nil catalogue unimplemented function")
	}
	m := make(map[string]AtomDecl, len(decls))
	for _, decl := range decls {
		if decl.Atom.Name == "" {
			panic("surface: empty atom name in catalogue " + string(family))
		}
		if decl.Atom.Family == "" {
			decl.Atom.Family = family
		}
		if decl.Atom.Family != family {
			panic("surface: atom family mismatch for " + decl.Atom.Name)
		}
		if _, ok := m[decl.Atom.Name]; ok {
			panic("surface: duplicate atom name " + decl.Atom.Name)
		}
		m[decl.Atom.Name] = decl
	}
	return FamilyCatalogue{family: family, unknown: unknown, unimplemented: unimplemented, decls: m}
}

// Family returns the catalogue family.
func (c FamilyCatalogue) Family() Family { return c.family }

// Names returns the declared atom names in deterministic order.
func (c FamilyCatalogue) Names() []string { return sortedAtomNames(c.decls) }

// Guarantees returns all guarantee rows declared across the catalogue's atoms.
func (c FamilyCatalogue) Guarantees() []Guarantee { return declGuarantees(c.decls, c.Names()) }

// Registry is a static, typed dispatch table for one family-owned production surface. It is produced
// either by NewRegistry (legacy: every declared atom is bound) or by Bind against a FamilyCatalogue
// (the spine model: a declared atom may be unbound, dispatching to the family's loud unimplemented
// error). It has no global registration side effect; callers aggregate registries explicitly.
type Registry[T any] struct {
	family        Family
	unknown       func(string) error
	unimplemented func(string) error // nil for NewRegistry, where every declared atom is bound
	decls         map[string]AtomDecl
	execs         map[string]T
}

// NewRegistry builds a typed registry in which every declared atom is bound. It panics on malformed
// entries because registries are package-level production declarations and duplicate names would make
// dispatch ambiguous.
func NewRegistry[T any](family Family, unknown func(string) error, entries []Entry[T]) Registry[T] {
	if family == "" {
		panic("surface: empty registry family")
	}
	if unknown == nil {
		panic("surface: nil registry unknown function")
	}
	decls := make(map[string]AtomDecl, len(entries))
	execs := make(map[string]T, len(entries))
	for _, entry := range entries {
		if entry.Name == "" {
			panic("surface: empty entry name")
		}
		if entry.Atom.Family == "" {
			entry.Atom.Family = family
		}
		if entry.Atom.Family != family {
			panic("surface: entry family mismatch for " + entry.Name)
		}
		if entry.Atom.Name == "" {
			entry.Atom.Name = entry.Name
		}
		if _, ok := decls[entry.Name]; ok {
			panic("surface: duplicate entry name " + entry.Name)
		}
		decls[entry.Name] = AtomDecl{Atom: entry.Atom, Guarantees: entry.Guarantees}
		execs[entry.Name] = entry.Exec
	}
	return Registry[T]{family: family, unknown: unknown, decls: decls, execs: execs}
}

// Bind attaches typed Exec to the atoms a FamilyCatalogue declares, producing a dispatch Registry. It
// panics if execs name an atom the catalogue does not declare — binding ⊆ definition
// (docs/design/surface.md §5): a family cannot invent an atom outside the spine. A declared atom with
// no Exec dispatches to the catalogue's loud unimplemented error (§6).
func Bind[T any](c FamilyCatalogue, execs map[string]T) Registry[T] {
	bound := make(map[string]T, len(execs))
	for name, exec := range execs {
		if _, ok := c.decls[name]; !ok {
			panic("surface: bound exec for undeclared atom " + name + " in family " + string(c.family))
		}
		bound[name] = exec
	}
	return Registry[T]{
		family:        c.family,
		unknown:       c.unknown,
		unimplemented: c.unimplemented,
		decls:         c.decls,
		execs:         bound,
	}
}

// Dispatch resolves name three ways (docs/design/surface.md §6): a bound Exec is returned; a declared
// atom with no bound Exec returns the family's loud unimplemented error; a name absent from the spine
// returns the family's unknown-name error. For a NewRegistry every declared atom is bound, so the
// middle branch is never reached.
func (r Registry[T]) Dispatch(name string) (T, error) {
	if exec, ok := r.execs[name]; ok {
		return exec, nil
	}
	var zero T
	if _, declared := r.decls[name]; declared && r.unimplemented != nil {
		return zero, r.unimplemented(name)
	}
	return zero, r.unknown(name)
}

// Entry returns the full entry for a declared name. Exec is the zero value when the atom is declared but
// unbound; use Bound or Dispatch to distinguish.
func (r Registry[T]) Entry(name string) (Entry[T], bool) {
	decl, ok := r.decls[name]
	if !ok {
		return Entry[T]{}, false
	}
	return Entry[T]{Name: name, Atom: decl.Atom, Exec: r.execs[name], Guarantees: decl.Guarantees}, true
}

// Has reports whether name is a declared atom of this surface (bound or not).
func (r Registry[T]) Has(name string) bool {
	_, ok := r.decls[name]
	return ok
}

// Bound reports whether name has a bound Exec — an implemented atom (docs/design/surface.md §3).
func (r Registry[T]) Bound(name string) bool {
	_, ok := r.execs[name]
	return ok
}

// Unbound returns the declared atoms with no bound Exec, in deterministic order — the live, countable
// "unimplemented" backlog (docs/design/surface.md §3, §8). It is always empty for a NewRegistry.
func (r Registry[T]) Unbound() []string {
	var out []string
	for name := range r.decls {
		if _, ok := r.execs[name]; !ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Family returns the registry family.
func (r Registry[T]) Family() Family { return r.family }

// Names returns the declared atom names in deterministic order.
func (r Registry[T]) Names() []string { return sortedAtomNames(r.decls) }

// Guarantees returns all guarantee rows declared on the registry's atoms.
func (r Registry[T]) Guarantees() []Guarantee { return declGuarantees(r.decls, r.Names()) }

// sortedAtomNames returns the keys of an atom-keyed map in deterministic order.
func sortedAtomNames[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for name := range m {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// declGuarantees collects the guarantee rows of the named declarations, defaulting each row's atom
// identity from its owning declaration.
func declGuarantees(decls map[string]AtomDecl, names []string) []Guarantee {
	var rows []Guarantee
	for _, name := range names {
		decl := decls[name]
		for _, row := range decl.Guarantees {
			if row.Atom.Family == "" {
				row.Atom.Family = decl.Atom.Family
			}
			if row.Atom.Name == "" {
				row.Atom.Name = decl.Atom.Name
			}
			if row.Atom.Owner == "" {
				row.Atom.Owner = decl.Atom.Owner
			}
			rows = append(rows, row)
		}
	}
	return rows
}
