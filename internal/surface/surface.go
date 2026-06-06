// Package surface defines data-only declarations for MongoDB surface atoms and the executable
// guarantees moncko claims for named input regions. Owning implementation packages declare these rows;
// tests attach evidence to the same rows.
package surface

import "sort"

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

// Registry is a static, typed dispatch table for one family-owned production surface. It intentionally
// has no global registration side effect; callers aggregate registries explicitly.
type Registry[T any] struct {
	family  Family
	unknown func(string) error
	entries map[string]Entry[T]
}

// NewRegistry builds a typed registry. It panics on malformed entries because registries are package-level
// production declarations and duplicate names would make dispatch ambiguous.
func NewRegistry[T any](family Family, unknown func(string) error, entries []Entry[T]) Registry[T] {
	if family == "" {
		panic("surface: empty registry family")
	}
	if unknown == nil {
		panic("surface: nil registry unknown function")
	}
	m := make(map[string]Entry[T], len(entries))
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
		if _, ok := m[entry.Name]; ok {
			panic("surface: duplicate entry name " + entry.Name)
		}
		m[entry.Name] = entry
	}
	return Registry[T]{family: family, unknown: unknown, entries: m}
}

// Dispatch returns the typed executable payload for name, or the registry's family-specific unknown error.
func (r Registry[T]) Dispatch(name string) (T, error) {
	if entry, ok := r.entries[name]; ok {
		return entry.Exec, nil
	}
	var zero T
	return zero, r.unknown(name)
}

// Entry returns the full entry for name.
func (r Registry[T]) Entry(name string) (Entry[T], bool) {
	entry, ok := r.entries[name]
	return entry, ok
}

// Has reports whether name belongs to this surface.
func (r Registry[T]) Has(name string) bool {
	_, ok := r.entries[name]
	return ok
}

// Family returns the registry family.
func (r Registry[T]) Family() Family { return r.family }

// Names returns the registered names in deterministic order.
func (r Registry[T]) Names() []string {
	out := make([]string, 0, len(r.entries))
	for name := range r.entries {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Guarantees returns all guarantee rows declared on the registry entries.
func (r Registry[T]) Guarantees() []Guarantee {
	var rows []Guarantee
	for _, name := range r.Names() {
		entry := r.entries[name]
		for _, row := range entry.Guarantees {
			if row.Atom.Family == "" {
				row.Atom.Family = entry.Atom.Family
			}
			if row.Atom.Name == "" {
				row.Atom.Name = entry.Atom.Name
			}
			if row.Atom.Owner == "" {
				row.Atom.Owner = entry.Atom.Owner
			}
			rows = append(rows, row)
		}
	}
	return rows
}
