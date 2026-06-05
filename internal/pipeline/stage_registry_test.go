package pipeline

import (
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestSourceDerivedStageRegistryCatalogue(t *testing.T) {
	var missing []string
	for _, name := range sourceStageNames {
		if !implementedStages[name] && !knownStages[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	if len(missing) > 0 {
		t.Fatalf("source-registered stages missing from parser registry: %v", missing)
	}
}

func TestRecognizedUnimplementedStagesAreLoud(t *testing.T) {
	for _, name := range []string{
		"$searchBeta",
		"$rankFusion",
		"$operationMetrics",
		"$querySettings",
		"$listSampledQueries",
		"$listClusterCatalog",
		"$shardedDataDistribution",
		"$changeStreamSplitLargeEvent",
		"$_internalAllCollectionStats",
		"$_internalApplyOplogUpdate",
		"$_internalBoundedSort",
		"$_internalChangeStreamAddPostImage",
		"$_internalChangeStreamAddPreImage",
		"$_internalChangeStreamCheckInvalidate",
		"$_internalChangeStreamCheckResumability",
		"$_internalChangeStreamCheckTopologyChange",
		"$_internalChangeStreamHandleTopologyChange",
		"$_internalChangeStreamOplogMatch",
		"$_internalChangeStreamTransform",
		"$_internalChangeStreamUnwindTransaction",
		"$_internalComputeGeoNearDistance",
		"$_internalConvertBucketIndexStats",
		"$_internalDensify",
		"$_internalFindAndModifyImageLookup",
		"$_internalInhibitOptimization",
		"$_internalListCollections",
		"$_internalProjection",
		"$_internalReplaceRoot",
		"$_internalSearchIdLookup",
		"$_internalSearchMongotRemote",
		"$_internalSetWindowFields",
		"$_internalShardServerInfo",
		"$_internalShredDocuments",
		"$_internalSplitPipeline",
		"$_internalStreamingGroup",
		"$_internalUnpackBucket",
		"$_unpackBucket",
		"$queue",
		"$setMetadata",
		"$setVariableFromSubPipeline",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(Context{}, rawPipeline(t, name))
			assertPipelineCode(t, err, mongoerr.CodeCommandNotSupported)
		})
	}
}

func TestUnknownStageRemainsUnknownStage(t *testing.T) {
	_, err := Parse(Context{}, rawPipeline(t, "$nosuchStage"))
	assertPipelineCode(t, err, mongoerr.CodeUnknownStage)
}

func TestFacetDisallowedKnownStagesPreservePlacementError(t *testing.T) {
	for _, name := range []string{
		"$operationMetrics",
		"$querySettings",
		"$changeStreamSplitLargeEvent",
		"$search",
		"$searchBeta",
		"$_internalSearchMongotRemote",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(Context{}, rawFacetPipeline(t, name))
			assertPipelineCode(t, err, mongoerr.CodeFacetStageNotAllowed)
		})
	}
}

func rawPipeline(t *testing.T, stageName string) bson.RawValue {
	t.Helper()
	raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: stageName, Value: bson.D{}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw).Lookup("pipeline")
}

func rawFacetPipeline(t *testing.T, stageName string) bson.RawValue {
	t.Helper()
	raw, err := bson.Marshal(bson.D{{Key: "pipeline", Value: bson.A{bson.D{{Key: "$facet", Value: bson.D{
		{Key: "x", Value: bson.A{bson.D{{Key: stageName, Value: bson.D{}}}}},
	}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw).Lookup("pipeline")
}

var sourceStageNames = []string{
	// Source-derived from MongoDB 8.0.23 src/mongo/db/pipeline REGISTER_*DOCUMENT_SOURCE macros.
	"$addFields",
	"$bucket",
	"$bucketAuto",
	"$changeStream",
	"$changeStreamSplitLargeEvent",
	"$collStats",
	"$count",
	"$currentOp",
	"$densify",
	"$documents",
	"$facet",
	"$fill",
	"$geoNear",
	"$graphLookup",
	"$group",
	"$indexStats",
	"$limit",
	"$listCatalog",
	"$listClusterCatalog",
	"$listLocalSessions",
	"$listSampledQueries",
	"$listSearchIndexes",
	"$listSessions",
	"$lookup",
	"$match",
	"$merge",
	"$operationMetrics",
	"$out",
	"$planCacheStats",
	"$project",
	"$querySettings",
	"$queryStats",
	"$rankFusion",
	"$redact",
	"$replaceRoot",
	"$replaceWith",
	"$sample",
	"$search",
	"$searchBeta",
	"$searchMeta",
	"$set",
	"$setWindowFields",
	"$shardedDataDistribution",
	"$skip",
	"$sort",
	"$sortByCount",
	"$unionWith",
	"$unset",
	"$unwind",
	"$vectorSearch",
	"$_internalAllCollectionStats",
	"$_internalApplyOplogUpdate",
	"$_internalBoundedSort",
	"$_internalChangeStreamAddPostImage",
	"$_internalChangeStreamAddPreImage",
	"$_internalChangeStreamCheckInvalidate",
	"$_internalChangeStreamCheckResumability",
	"$_internalChangeStreamCheckTopologyChange",
	"$_internalChangeStreamHandleTopologyChange",
	"$_internalChangeStreamOplogMatch",
	"$_internalChangeStreamTransform",
	"$_internalChangeStreamUnwindTransaction",
	"$_internalComputeGeoNearDistance",
	"$_internalConvertBucketIndexStats",
	"$_internalDensify",
	"$_internalFindAndModifyImageLookup",
	"$_internalInhibitOptimization",
	"$_internalListCollections",
	"$_internalProjection",
	"$_internalReplaceRoot",
	"$_internalSearchIdLookup",
	"$_internalSearchMongotRemote",
	"$_internalSetWindowFields",
	"$_internalShardServerInfo",
	"$_internalShredDocuments",
	"$_internalSplitPipeline",
	"$_internalStreamingGroup",
	"$_internalUnpackBucket",
	"$_unpackBucket",
	"$queue",
	"$setMetadata",
	"$setVariableFromSubPipeline",
}
