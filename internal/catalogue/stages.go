// Package catalogue is the data-only definition spine (docs/design/surface.md): the single enumeration
// of every in-scope MongoDB 8.0.23 surface atom per family, each with its guarantee contract and
// definition-metadata. Family packages bind typed Exec against a FamilyCatalogue (surface.Bind);
// internal/mongotest attaches evidence to the same rows. This package holds no executable payload and
// has no global registration side effect — callers construct and bind explicitly.
package catalogue

import (
	"slices"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
)

// stage is the authoring shape for one pipeline-stage atom: its name, its data-only constraint
// metadata, and its guarantee rows. It derives the surface.FamilyCatalogue (atoms + guarantees, via
// Stages) and the per-stage metadata map (via StageMetas). Whether a stage is implemented is the
// pipeline package's call (which parsers it binds), not a property declared here.
type stage struct {
	name       string
	meta       surface.StageMeta
	guarantees []surface.Guarantee
}

// Stages returns the data-only stage spine: every recognized pipeline-stage atom and its guarantee
// rows, plus the unknown-name and unimplemented routing rules. internal/pipeline binds parsers to the
// implemented subset; the rest dispatch to the loud unimplemented error.
func Stages() surface.FamilyCatalogue {
	decls := make([]surface.AtomDecl, 0, len(stageDecls))
	for _, s := range stageDecls {
		extra := append(unimplementedStageGuarantees(s.name), implementedStageGuarantees(s.name)...)
		decls = append(decls, surface.AtomDecl{
			Atom:       surface.Atom{Family: surface.FamilyStage, Name: s.name},
			Guarantees: append(slices.Clone(s.guarantees), extra...),
		})
	}
	return surface.NewFamilyCatalogue(surface.FamilyStage, unknownStage, unimplementedStage, decls)
}

// failLoudStageNames are the recognized-but-unimplemented stages the standalone oracle ACCEPTS (runs) while
// moncko loud-fails 115 — the EvidenceFailLoud contract. $collStats/$indexStats are diagnostic stages;
// $listCatalog/$planCacheStats are catalog/plan diagnostics; the $_internal* ones are optimizer/passthrough
// stages mongod admits in a pipeline. (Oracle posture probed, docs/issues/catalogue-surface-totality.md.)
var failLoudStageNames = []string{
	"$collStats", "$indexStats", "$listCatalog", "$planCacheStats",
	"$_internalInhibitOptimization", "$_internalSearchIdLookup", "$_internalShredDocuments", "$_internalSplitPipeline",
}

// bothRejectStageNames are the recognized-but-unimplemented stages the standalone oracle itself REJECTS
// (Atlas-only search/vector stages → 31082; replica-set/sharding/changeStream stages; internal stages that
// reject outside their execution context) while moncko loud-fails 115 — the EvidenceBothReject contract
// (both reject; moncko's code pinned, the oracle's not matched).
var bothRejectStageNames = []string{
	"$changeStream", "$changeStreamSplitLargeEvent", "$currentOp", "$geoNear", "$indexes",
	"$listClusterCatalog", "$listLocalSessions", "$listSampledQueries", "$listSearchIndexes", "$listSessions",
	"$operationMetrics", "$querySettings", "$queryStats", "$rankFusion",
	"$search", "$searchBeta", "$searchMeta", "$shardedDataDistribution", "$vectorSearch",
	"$_internalAllCollectionStats", "$_internalApplyOplogUpdate", "$_internalBoundedSort",
	"$_internalChangeStreamAddPostImage", "$_internalChangeStreamAddPreImage", "$_internalChangeStreamCheckInvalidate",
	"$_internalChangeStreamCheckResumability", "$_internalChangeStreamCheckTopologyChange",
	"$_internalChangeStreamHandleTopologyChange", "$_internalChangeStreamOplogMatch", "$_internalChangeStreamTransform",
	"$_internalChangeStreamUnwindTransaction", "$_internalComputeGeoNearDistance", "$_internalConvertBucketIndexStats",
	"$_internalDensify", "$_internalFindAndModifyImageLookup", "$_internalListCollections", "$_internalProjection",
	"$_internalReplaceRoot", "$_internalSearchMongotRemote", "$_internalSetWindowFields", "$_internalShardServerInfo",
	"$_internalStreamingGroup", "$_internalUnpackBucket", "$_unpackBucket",
	"$queue", "$setMetadata", "$setVariableFromSubPipeline",
}

// FailLoudStageNames / BothRejectStageNames are the spine source of the unimplemented-stage split, read by
// mongotest to build the matching fixtures (the rows and the fixtures share these lists, so they cannot drift).
func FailLoudStageNames() []string   { return failLoudStageNames }
func BothRejectStageNames() []string { return bothRejectStageNames }

// unimplementedStageGuarantees returns the fail-loud / both-reject row for a recognized-but-unimplemented
// stage, by oracle posture; nil for an implemented stage (whose parse-error rows are declared inline).
func unimplementedStageGuarantees(name string) []surface.Guarantee {
	switch {
	case slices.Contains(failLoudStageNames, name):
		return []surface.Guarantee{failLoud(name, "recognized stage")}
	case slices.Contains(bothRejectStageNames, name):
		return []surface.Guarantee{bothReject(name, "unsupported stage")}
	default:
		return nil
	}
}

// The implemented stages whose output is attributed to a broad differential (EvidenceStageDifferential) —
// the stage analogue of the implemented command atoms — split by the compare their cited differential uses.
// byteExactStages flow through the aggregate-pipeline differential (TestDiffAggregateRapid via genPipeline),
// which byte-compares the output; logicalStages have a dedicated differential using the logical compare.
// $sort/$project/$out/$merge are excluded (their inline parse-error rows already make them non-bare);
// $sample is non-deterministic, declared separately.
var byteExactStages = []string{"$match", "$limit", "$skip", "$count"}
var logicalStages = []string{
	"$addFields", "$set", "$unset", "$group", "$unwind", "$replaceRoot", "$replaceWith", "$unionWith",
	"$facet", "$lookup", "$graphLookup", "$bucket", "$bucketAuto", "$sortByCount", "$redact",
	"$documents", "$setWindowFields", "$fill", "$densify",
}

// stageDifferential is an implemented stage's output-parity row (EvidenceStageDifferential), attributed to
// the broad differential that exercises it. compare matches that differential's comparison (byteExact /
// logicalOrdered / nonDeterministic).
func stageDifferential(name, region string, compare surface.Compare) surface.Guarantee {
	return surface.RowAt(surface.EvidenceStageDifferential, surface.Atom{Family: surface.FamilyStage, Name: name}, region, compare, surface.PlacementCursorReply)
}

// implementedStageGuarantees returns the differential-covered output row for an implemented bare stage; nil
// otherwise.
func implementedStageGuarantees(name string) []surface.Guarantee {
	switch {
	case name == "$sample":
		return []surface.Guarantee{stageDifferential(name, "sample cardinality", surface.CompareNonDeterministic)}
	case slices.Contains(byteExactStages, name):
		return []surface.Guarantee{stageDifferential(name, "stage output", surface.CompareByteExact)}
	case slices.Contains(logicalStages, name):
		return []surface.Guarantee{stageDifferential(name, "stage output", surface.CompareLogicalOrdered)}
	default:
		return nil
	}
}

// StageMetas returns the per-stage constraint metadata keyed by stage name. A name absent from the map
// has the zero StageMeta (all false), matching the pre-spine flag-map lookups for non-stages.
func StageMetas() map[string]surface.StageMeta {
	m := make(map[string]surface.StageMeta, len(stageDecls))
	for _, s := range stageDecls {
		m[s.name] = s.meta
	}
	return m
}

func unknownStage(name string) error {
	return mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
}

func unimplementedStage(name string) error {
	return mongoerr.Unimplemented("aggregation stage " + name)
}

var stageDecls = []stage{
	// Implemented stages (internal/pipeline binds a parser for each of these names).
	{name: "$match"},
	{name: "$sort", guarantees: []surface.Guarantee{
		stageParseError("$sort", "empty sort spec", surface.EvidenceCaseSortEmptySpec),
		stageParseError("$sort", "duplicate sort key", surface.EvidenceCaseSortDuplicateKey),
	}},
	{name: "$limit"},
	{name: "$skip"},
	{name: "$count"},
	{name: "$addFields", meta: surface.StageMeta{UpdateAllowed: true}},
	{name: "$set", meta: surface.StageMeta{UpdateAllowed: true}},
	{name: "$project", meta: surface.StageMeta{UpdateAllowed: true}, guarantees: []surface.Guarantee{
		stageParseError("$project", "expression-looking subprojection", surface.EvidenceCaseProjectExpressionLookingSubprojection),
	}},
	{name: "$unset", meta: surface.StageMeta{UpdateAllowed: true}},
	{name: "$group"},
	{name: "$unwind"},
	{name: "$replaceRoot", meta: surface.StageMeta{UpdateAllowed: true}},
	{name: "$replaceWith", meta: surface.StageMeta{UpdateAllowed: true}},
	{name: "$unionWith"},
	{name: "$facet", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$lookup"},
	{name: "$graphLookup"},
	{name: "$bucket"},
	{name: "$bucketAuto"},
	{name: "$sortByCount"},
	{name: "$sample"},
	{name: "$redact"},
	{name: "$documents", meta: surface.StageMeta{FacetDisallowed: true, CollectionlessSource: true}},
	{name: "$out", meta: surface.StageMeta{FacetDisallowed: true, WriteStage: true}, guarantees: []surface.Guarantee{
		stageParseError("$out", "non-final position", surface.EvidenceCaseOutNonFinalPosition),
		stageParseError("$out", "non-string/non-object spec", surface.EvidenceCaseOutSpecType),
		stageParseError("$out", "object spec missing db", surface.EvidenceCaseOutObjectMissingDB),
		stageParseError("$out", "object spec unknown field", surface.EvidenceCaseOutObjectUnknownField),
	}},
	{name: "$merge", meta: surface.StageMeta{FacetDisallowed: true, WriteStage: true}, guarantees: []surface.Guarantee{
		stageParseError("$merge", "non-final position", surface.EvidenceCaseMergeNonFinalPosition),
		stageParseError("$merge", "object spec unknown field", surface.EvidenceCaseMergeObjectUnknownField),
		stageParseError("$merge", "non-string/non-object spec", surface.EvidenceCaseMergeSpecType),
		stageParseError("$merge", "empty string target", surface.EvidenceCaseMergeEmptyStringTarget),
		stageParseError("$merge", "into object empty coll", surface.EvidenceCaseMergeIntoCollEmpty),
		stageParseError("$merge", "object spec missing into", surface.EvidenceCaseMergeObjectMissingInto),
		stageParseError("$merge", "on non-string/non-array", surface.EvidenceCaseMergeOnType),
		stageParseError("$merge", "on array non-string element", surface.EvidenceCaseMergeOnElementType),
		stageParseError("$merge", "on empty array", surface.EvidenceCaseMergeOnEmptyArray),
		stageParseError("$merge", "on duplicate field", surface.EvidenceCaseMergeOnDuplicateField),
		stageParseError("$merge", "on empty field path", surface.EvidenceCaseMergeOnEmptyFieldPath),
		stageParseError("$merge", "on trailing-dot field path", surface.EvidenceCaseMergeOnTrailingDotFieldPath),
		stageParseError("$merge", "whenMatched non-string/non-array", surface.EvidenceCaseMergeWhenMatchedType),
		stageParseError("$merge", "whenMatched invalid mode", surface.EvidenceCaseMergeWhenMatchedInvalidMode),
		stageParseError("$merge", "whenNotMatched invalid mode", surface.EvidenceCaseMergeWhenNotMatchedInvalidMode),
		stageParseError("$merge", "let without pipeline whenMatched", surface.EvidenceCaseMergeLetWithoutPipeline),
		stageParseError("$merge", "let reserved new variable", surface.EvidenceCaseMergeLetReservedNew),
		stageParseError("$merge", "on field path too deep", surface.EvidenceCaseMergeOnFieldPathTooDeep),
		stageParseError("$merge", "on allowed dollar missing index", surface.EvidenceCaseMergeOnAllowedDollarMissingIndex),
		stageParseError("$merge", "whenMatched pipeline non-object stage", surface.EvidenceCaseMergeWhenMatchedPipelineElementType),
		stageParseError("$merge", "whenMatched pipeline empty stage", surface.EvidenceCaseMergeWhenMatchedPipelineEmptyStage),
		stageParseError("$merge", "whenMatched pipeline multi-field stage", surface.EvidenceCaseMergeWhenMatchedPipelineMultiField),
		stageParseError("$merge", "whenMatched pipeline unknown stage", surface.EvidenceCaseMergeWhenMatchedPipelineUnknownStage),
		stageParseError("$merge", "whenMatched lookup non-object spec", surface.EvidenceCaseMergeWhenMatchedLookupSpecType),
		stageParseError("$merge", "whenMatched lookup collectionless", surface.EvidenceCaseMergeWhenMatchedLookupCollectionless),
		stageParseError("$merge", "whenMatched lookup empty from", surface.EvidenceCaseMergeWhenMatchedLookupEmptyFrom),
		stageParseError("$merge", "whenMatched lookup object from", surface.EvidenceCaseMergeWhenMatchedLookupObjectFrom),
		stageParseError("$merge", "whenMatched unionWith non-string/non-object spec", surface.EvidenceCaseMergeWhenMatchedUnionWithSpecType),
		stageParseError("$merge", "whenMatched unionWith collectionless", surface.EvidenceCaseMergeWhenMatchedUnionWithCollectionless),
		stageParseError("$merge", "whenMatched facet nested lookup non-object spec", surface.EvidenceCaseMergeWhenMatchedFacetNestedLookup),
		stageParseError("$merge", "whenMatched graphLookup from type", surface.EvidenceCaseMergeWhenMatchedGraphLookupFromType),
		stageParseError("$merge", "whenMatched graphLookup empty from", surface.EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom),
		stageParseError("$merge", "whenMatched graphLookup object from", surface.EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom),
		stageParseError("$merge", "whenMatched out empty target", surface.EvidenceCaseMergeWhenMatchedOutEmptyTarget),
		stageParseError("$merge", "whenMatched out object empty coll", surface.EvidenceCaseMergeWhenMatchedOutObjectEmptyColl),
		stageParseError("$merge", "whenMatched merge empty target", surface.EvidenceCaseMergeWhenMatchedMergeEmptyTarget),
		stageParseError("$merge", "whenMatched merge object empty target", surface.EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget),
		stageParseError("$merge", "whenMatched merge on type", surface.EvidenceCaseMergeWhenMatchedMergeOnType),
		stageParseError("$merge", "whenMatched merge let type", surface.EvidenceCaseMergeWhenMatchedMergeLetType),
		stageParseError("$merge", "whenMatched merge version empty", surface.EvidenceCaseMergeWhenMatchedMergeVersionEmpty),
		stageParseError("$merge", "whenMatched merge inner pipeline non-object stage", surface.EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement),
		stageParseError("$merge", "whenMatched pipeline before on validation", surface.EvidenceCaseMergeWhenMatchedPipelineBeforeOn),
		stageParseError("$merge", "fail discard mode combination", surface.EvidenceCaseMergeFailDiscardCombo),
	}},
	{name: "$setWindowFields"},
	{name: "$fill"},
	{name: "$densify"},

	// Recognized-but-unimplemented stages (no parser bound → loud Unimplemented on dispatch).
	{name: "$changeStream", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$changeStreamSplitLargeEvent", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$collStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$currentOp", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$geoNear", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$indexStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$indexes"},
	{name: "$listCatalog", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$listClusterCatalog"},
	{name: "$listLocalSessions", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$listSampledQueries", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$listSearchIndexes", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$listSessions", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$operationMetrics", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$planCacheStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$querySettings", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$queryStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$rankFusion"},
	{name: "$search", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$searchBeta", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$searchMeta"},
	{name: "$shardedDataDistribution"},
	{name: "$vectorSearch", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalAllCollectionStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalApplyOplogUpdate", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalBoundedSort"},
	{name: "$_internalChangeStreamAddPostImage", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamAddPreImage", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamCheckInvalidate", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamCheckResumability", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamCheckTopologyChange", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamHandleTopologyChange", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamOplogMatch", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamTransform", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalChangeStreamUnwindTransaction", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalComputeGeoNearDistance"},
	{name: "$_internalConvertBucketIndexStats", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalDensify"},
	{name: "$_internalFindAndModifyImageLookup", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalInhibitOptimization"},
	{name: "$_internalListCollections", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalProjection"},
	{name: "$_internalReplaceRoot"},
	{name: "$_internalSearchIdLookup", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalSearchMongotRemote", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalSetWindowFields"},
	{name: "$_internalShardServerInfo", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_internalShredDocuments"},
	{name: "$_internalSplitPipeline"},
	{name: "$_internalStreamingGroup"},
	{name: "$_internalUnpackBucket", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$_unpackBucket", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$queue", meta: surface.StageMeta{FacetDisallowed: true}},
	{name: "$setMetadata"},
	{name: "$setVariableFromSubPipeline", meta: surface.StageMeta{FacetDisallowed: true}},
}

func stageParseError(name, region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Row(surface.EvidenceStageParseError, surface.Atom{Family: surface.FamilyStage, Name: name}, region, evidenceCase)
}
