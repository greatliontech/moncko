package pipeline

import (
	"sync"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type stageParser func(*pipeCtx, bson.RawValue, bool) (pipelineStage, error)

type stageSpec struct {
	name                 string
	implemented          bool
	facetDisallowed      bool
	writeStage           bool
	collectionlessSource bool
	updateAllowed        bool
	guarantees           []surface.Guarantee
}

var (
	stageRegistryOnce sync.Once
	stageRegistry     surface.Registry[stageParser]
)

func stagesRegistry() surface.Registry[stageParser] {
	stageRegistryOnce.Do(func() {
		stageRegistry = surface.NewRegistry[stageParser](surface.FamilyStage, func(name string) error {
			return mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
		}, stageEntries(stageSpecs))
	})
	return stageRegistry
}

var implementedStages = stageMap(func(spec stageSpec) bool { return spec.implemented })
var knownStages = stageMap(func(spec stageSpec) bool { return !spec.implemented })
var facetDisallowed = stageMap(func(spec stageSpec) bool { return spec.facetDisallowed })
var writeStages = stageMap(func(spec stageSpec) bool { return spec.writeStage })
var collectionlessSource = stageMap(func(spec stageSpec) bool { return spec.collectionlessSource })
var allowedUpdatePipelineStages = stageMap(func(spec stageSpec) bool { return spec.updateAllowed })

var stageSpecs = []stageSpec{
	implementedStage("$match"),
	implementedStage("$sort", withGuarantees(
		stageParseError("$sort", "empty sort spec", surface.EvidenceCaseSortEmptySpec),
		stageParseError("$sort", "duplicate sort key", surface.EvidenceCaseSortDuplicateKey),
	)),
	implementedStage("$limit"),
	implementedStage("$skip"),
	implementedStage("$count"),
	implementedStage("$addFields", updateAllowedStage),
	implementedStage("$set", updateAllowedStage),
	implementedStage("$project", updateAllowedStage, withGuarantees(
		stageParseError("$project", "expression-looking subprojection", surface.EvidenceCaseProjectExpressionLookingSubprojection),
	)),
	implementedStage("$unset", updateAllowedStage),
	implementedStage("$group"),
	implementedStage("$unwind"),
	implementedStage("$replaceRoot", updateAllowedStage),
	implementedStage("$replaceWith", updateAllowedStage),
	implementedStage("$unionWith"),
	implementedStage("$facet", facetDisallowedStage),
	implementedStage("$lookup"),
	implementedStage("$graphLookup"),
	implementedStage("$bucket"),
	implementedStage("$bucketAuto"),
	implementedStage("$sortByCount"),
	implementedStage("$sample"),
	implementedStage("$redact"),
	implementedStage("$documents", facetDisallowedStage, collectionlessStage),
	implementedStage("$out", facetDisallowedStage, writeStage, withGuarantees(
		stageParseError("$out", "non-final position", surface.EvidenceCaseOutNonFinalPosition),
		stageParseError("$out", "non-string/non-object spec", surface.EvidenceCaseOutSpecType),
		stageParseError("$out", "object spec missing db", surface.EvidenceCaseOutObjectMissingDB),
		stageParseError("$out", "object spec unknown field", surface.EvidenceCaseOutObjectUnknownField),
	)),
	implementedStage("$merge", facetDisallowedStage, writeStage, withGuarantees(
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
	)),
	implementedStage("$setWindowFields"),
	implementedStage("$fill"),
	implementedStage("$densify"),

	knownStage("$changeStream", facetDisallowedStage),
	knownStage("$changeStreamSplitLargeEvent", facetDisallowedStage),
	knownStage("$collStats", facetDisallowedStage, withGuarantees(failLoud("$collStats", "recognized stage"))),
	knownStage("$currentOp", facetDisallowedStage),
	knownStage("$geoNear", facetDisallowedStage),
	knownStage("$indexStats", facetDisallowedStage, withGuarantees(failLoud("$indexStats", "recognized stage"))),
	knownStage("$indexes"),
	knownStage("$listCatalog", facetDisallowedStage),
	knownStage("$listClusterCatalog"),
	knownStage("$listLocalSessions", facetDisallowedStage),
	knownStage("$listSampledQueries", facetDisallowedStage),
	knownStage("$listSearchIndexes", facetDisallowedStage),
	knownStage("$listSessions", facetDisallowedStage),
	knownStage("$operationMetrics", facetDisallowedStage),
	knownStage("$planCacheStats", facetDisallowedStage),
	knownStage("$querySettings", facetDisallowedStage),
	knownStage("$queryStats", facetDisallowedStage),
	knownStage("$rankFusion"),
	knownStage("$search", facetDisallowedStage),
	knownStage("$searchBeta", facetDisallowedStage),
	knownStage("$searchMeta"),
	knownStage("$shardedDataDistribution"),
	knownStage("$vectorSearch", facetDisallowedStage),
	knownStage("$_internalAllCollectionStats", facetDisallowedStage),
	knownStage("$_internalApplyOplogUpdate", facetDisallowedStage),
	knownStage("$_internalBoundedSort"),
	knownStage("$_internalChangeStreamAddPostImage", facetDisallowedStage),
	knownStage("$_internalChangeStreamAddPreImage", facetDisallowedStage),
	knownStage("$_internalChangeStreamCheckInvalidate", facetDisallowedStage),
	knownStage("$_internalChangeStreamCheckResumability", facetDisallowedStage),
	knownStage("$_internalChangeStreamCheckTopologyChange", facetDisallowedStage),
	knownStage("$_internalChangeStreamHandleTopologyChange", facetDisallowedStage),
	knownStage("$_internalChangeStreamOplogMatch", facetDisallowedStage),
	knownStage("$_internalChangeStreamTransform", facetDisallowedStage),
	knownStage("$_internalChangeStreamUnwindTransaction", facetDisallowedStage),
	knownStage("$_internalComputeGeoNearDistance"),
	knownStage("$_internalConvertBucketIndexStats", facetDisallowedStage),
	knownStage("$_internalDensify"),
	knownStage("$_internalFindAndModifyImageLookup", facetDisallowedStage),
	knownStage("$_internalInhibitOptimization"),
	knownStage("$_internalListCollections", facetDisallowedStage),
	knownStage("$_internalProjection"),
	knownStage("$_internalReplaceRoot"),
	knownStage("$_internalSearchIdLookup", facetDisallowedStage),
	knownStage("$_internalSearchMongotRemote", facetDisallowedStage),
	knownStage("$_internalSetWindowFields"),
	knownStage("$_internalShardServerInfo", facetDisallowedStage),
	knownStage("$_internalShredDocuments"),
	knownStage("$_internalSplitPipeline"),
	knownStage("$_internalStreamingGroup"),
	knownStage("$_internalUnpackBucket", facetDisallowedStage),
	knownStage("$_unpackBucket", facetDisallowedStage),
	knownStage("$queue", facetDisallowedStage),
	knownStage("$setMetadata"),
	knownStage("$setVariableFromSubPipeline", facetDisallowedStage),
}

type stageOption func(*stageSpec)

func implementedStage(name string, opts ...stageOption) stageSpec {
	spec := stageSpec{name: name, implemented: true}
	for _, opt := range opts {
		opt(&spec)
	}
	return spec
}

func knownStage(name string, opts ...stageOption) stageSpec {
	spec := stageSpec{name: name}
	for _, opt := range opts {
		opt(&spec)
	}
	return spec
}

func facetDisallowedStage(spec *stageSpec) { spec.facetDisallowed = true }
func writeStage(spec *stageSpec)           { spec.writeStage = true }
func collectionlessStage(spec *stageSpec)  { spec.collectionlessSource = true }
func updateAllowedStage(spec *stageSpec)   { spec.updateAllowed = true }
func withGuarantees(rows ...surface.Guarantee) stageOption {
	return func(spec *stageSpec) { spec.guarantees = append(spec.guarantees, rows...) }
}

func stageEntries(specs []stageSpec) []surface.Entry[stageParser] {
	entries := make([]surface.Entry[stageParser], 0, len(specs))
	for _, spec := range specs {
		parse := parseKnownStage(spec.name)
		if spec.implemented {
			parse = parseImplementedStage(spec.name)
		}
		entries = append(entries, surface.Entry[stageParser]{
			Name:       spec.name,
			Atom:       surface.Atom{Family: surface.FamilyStage, Name: spec.name},
			Exec:       parse,
			Guarantees: spec.guarantees,
		})
	}
	return entries
}

func parseImplementedStage(name string) stageParser {
	return func(pc *pipeCtx, spec bson.RawValue, sbeMatch bool) (pipelineStage, error) {
		if st, ok, err := parseDocStreamStage(pc, name, spec, sbeMatch); ok || err != nil {
			return st, err
		}
		raw, err := parseRawStageByName(pc, name, spec)
		if err != nil {
			return pipelineStage{}, err
		}
		return pipelineStage{name: name, op: rawStageOp(raw), rawBoundary: true}, nil
	}
}

func parseKnownStage(name string) stageParser {
	return func(*pipeCtx, bson.RawValue, bool) (pipelineStage, error) {
		return pipelineStage{}, mongoerr.Unimplemented("aggregation stage " + name)
	}
}

func stageMap(include func(stageSpec) bool) map[string]bool {
	m := map[string]bool{}
	for _, spec := range stageSpecs {
		if include(spec) {
			m[spec.name] = true
		}
	}
	return m
}

// SurfaceGuarantees returns pipeline-stage guarantee rows declared by this package. Fixture evidence is
// attached by mongotest to these rows.
func SurfaceGuarantees() []surface.Guarantee { return stagesRegistry().Guarantees() }

func failLoud(name, region string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: surface.FamilyStage, Name: name},
		Region:      region,
		Expectation: surface.ExpectationFailLoud,
		Compare:     surface.CompareOracleOKMonckoUnsupported,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementParseTime,
		Evidence:    surface.Evidence{Runner: surface.EvidenceFailLoud},
	}
}

func stageParseError(name, region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: surface.FamilyStage, Name: name},
		Region:      region,
		Expectation: surface.ExpectationError,
		Compare:     surface.CompareErrorCode,
		Oracle:      surface.OracleStandaloneRejects,
		Placement:   surface.PlacementParseTime,
		Evidence:    surface.Evidence{Runner: surface.EvidenceStageParseError, Cases: []surface.EvidenceCase{evidenceCase}},
	}
}
