package command

import (
	"slices"
	"testing"
)

func TestSourceDerivedCommandFieldSets(t *testing.T) {
	// Source-derived from MongoDB 8.0.23 IDL: generic_argument.idl, find_command.idl,
	// aggregate_command.idl, count_command.idl, getmore_command.idl, and write_ops.idl.
	for _, tc := range []struct {
		name string
		got  fieldSet
		want []string
	}{
		{"generic arguments", genericArgs, []string{
			"apiVersion", "apiStrict", "apiDeprecationErrors", "$db", "maxTimeMS", "readConcern",
			"writeConcern", "lsid", "clientOperationKey", "txnNumber", "autocommit", "startTransaction",
			"stmtId", "comment", "$readPreference", "$clusterTime", "$audit", "$client", "$configServerState",
			"allowImplicitCollectionCreation", "$oplogQueryData", "$queryOptions", "$replData",
			"databaseVersion", "help", "shardVersion", "tracking_info", "coordinator", "maxTimeMSOpOnly",
			"usesDefaultMaxTimeMS", "$configTime", "$topologyTime", "txnRetryCounter", "mayBypassWriteBlocking",
			"expectPrefix", "requestGossipRoutingCache", "startOrContinueTransaction",
		}},
		{"find", findFields, []string{
			"filter", "projection", "sort", "hint", "querySettings", "collation", "skip", "limit",
			"batchSize", "singleBatch", "allowDiskUse", "min", "max", "returnKey", "showRecordId",
			"$queryOptions", "tailable", "oplogReplay", "noCursorTimeout", "awaitData", "allowPartialResults",
			"let", "term", "readOnce", "allowSpeculativeMajorityRead", "$_requestResumeToken", "$_resumeAfter",
			"readConcern", "$_startAt", "runtimeConstants", "collectionUUID", "encryptionInformation",
			"mirrored", "sampleId", "includeQueryStatsMetrics",
		}},
		{"getMore", getMoreFields, []string{"collection", "batchSize", "maxTimeMS", "term", "lastKnownCommittedOpTime", "includeQueryStatsMetrics"}},
		{"count", countFields, []string{"query", "limit", "skip", "hint", "collation", "fields", "encryptionInformation", "mirrored", "sampleId"}},
		{"aggregate", aggregateFields, []string{
			"pipeline", "cursor", "explain", "allowDiskUse", "bypassDocumentValidation", "readConcern",
			"collation", "hint", "let", "needsMerge", "fromMongos", "fromRouter", "$queryOptions",
			"collectionUUID", "encryptionInformation", "isMapReduceCommand", "requestResumeToken",
			"useNewUpsert", "includeQueryStatsMetrics",
		}},
		{"insert", insertFields, []string{"documents", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"update", updateFields, []string{"updates", "let", "runtimeConstants", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"delete", deleteFields, []string{"deletes", "let", "runtimeConstants", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"findAndModify", findAndModifyFields, []string{
			"query", "sort", "remove", "update", "new", "upsert", "fields", "arrayFilters",
			"bypassDocumentValidation", "collation", "hint", "let", "runtimeConstants", "encryptionInformation",
			"sampleId", "bypassEmptyTsReplacement", "stmtId", "collectionUUID",
		}},
		{"updates[]", updateStatementFields, []string{"q", "u", "c", "sort", "arrayFilters", "hint", "multi", "upsert", "upsertSupplied", "collation", "sampleId", "$_allowShardKeyUpdatesWithoutFullShardKeyInQuery"}},
		{"deletes[]", deleteStatementFields, []string{"q", "limit", "hint", "collation", "sampleId"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertSourceFieldSet(t, tc.got, tc.want)
		})
	}
}

func assertSourceFieldSet(t *testing.T, got fieldSet, want []string) {
	t.Helper()
	wantSet := newFieldSet(want...)
	var missing, extra []string
	for name := range wantSet {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	for name := range got {
		if !wantSet[name] {
			extra = append(extra, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("field set drift: missing=%v extra=%v", missing, extra)
	}
}
