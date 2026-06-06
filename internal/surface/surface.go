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
)

// Valid reports whether c is one of the declared compare enum values.
func (c Compare) Valid() bool {
	switch c {
	case CompareByteExact, CompareLogicalOrdered, CompareLogicalSet, CompareBoundedDoubleApprox,
		CompareCommandOutcome, CompareErrorCode, CompareOracleOKMonckoUnsupported:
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
)

// Valid reports whether r is one of the declared evidence runner enum values.
func (r EvidenceRunner) Valid() bool {
	switch r {
	case EvidenceFailLoud, EvidenceCommandError, EvidenceStageParseError, EvidenceCursorBatch,
		EvidenceCreateCommandReply, EvidenceDropCommandReply, EvidenceDropDatabaseOutcome,
		EvidenceLenientCommandOutcome, EvidenceListDatabasesOutcome, EvidenceListCollectionsReply,
		EvidenceMetaParseError, EvidenceRenameCommandReply, EvidenceExprParity:
		return true
	default:
		return false
	}
}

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
		EvidenceCaseRenameStateMatrix:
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

// Valid reports whether e names a declared runner and runner-compatible cases.
func (e Evidence) Valid() bool {
	if !e.Runner.Valid() {
		return false
	}
	seen := map[EvidenceCase]bool{}
	for _, c := range e.Cases {
		if !c.Valid() || seen[c] || !e.Runner.allowsCase(c) {
			return false
		}
		seen[c] = true
	}
	switch e.Runner {
	case EvidenceStageParseError, EvidenceCreateCommandReply, EvidenceDropCommandReply, EvidenceDropDatabaseOutcome, EvidenceListDatabasesOutcome, EvidenceListCollectionsReply, EvidenceMetaParseError, EvidenceRenameCommandReply:
		return len(e.Cases) > 0
	default:
		return len(e.Cases) == 0
	}
}

func (r EvidenceRunner) allowsCase(c EvidenceCase) bool {
	switch r {
	case EvidenceStageParseError:
		switch c {
		case EvidenceCaseSortEmptySpec, EvidenceCaseSortDuplicateKey, EvidenceCaseProjectExpressionLookingSubprojection,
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
			EvidenceCaseMergeWhenMatchedPipelineBeforeOn, EvidenceCaseMergeFailDiscardCombo:
			return true
		default:
			return false
		}
	case EvidenceCreateCommandReply, EvidenceDropCommandReply:
		switch c {
		case EvidenceCaseAbsent, EvidenceCaseEmpty, EvidenceCaseWithDocs:
			return true
		default:
			return false
		}
	case EvidenceDropDatabaseOutcome:
		switch c {
		case EvidenceCaseDropDatabaseSingleCollection, EvidenceCaseDropDatabaseMultipleCollections,
			EvidenceCaseDropDatabaseAbsent, EvidenceCaseDropDatabaseRedrop:
			return true
		default:
			return false
		}
	case EvidenceListDatabasesOutcome:
		switch c {
		case EvidenceCaseListDatabasesNameOnly, EvidenceCaseListDatabasesFull:
			return true
		default:
			return false
		}
	case EvidenceListCollectionsReply:
		switch c {
		case EvidenceCaseListCollectionsFull, EvidenceCaseListCollectionsNameOnly,
			EvidenceCaseListCollectionsNameFilter, EvidenceCaseListCollectionsNameFilterNoMatch:
			return true
		default:
			return false
		}
	case EvidenceMetaParseError:
		switch c {
		case EvidenceCaseMetaNonString, EvidenceCaseMetaUnknownName,
			EvidenceCaseMetaScoreFeatureFlag, EvidenceCaseMetaScoreDetailsFeatureFlag:
			return true
		default:
			return false
		}
	case EvidenceRenameCommandReply:
		return c == EvidenceCaseRenameStateMatrix
	default:
		return false
	}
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
