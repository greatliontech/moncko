package command

import (
	"slices"
	"testing"
)

func TestSourceDerivedCommandFieldSets(t *testing.T) {
	// The want lists are source-derived from MongoDB 8.0.23 IDL: generic_argument.idl, find_command.idl,
	// aggregate_command.idl, count_command.idl, getmore_command.idl, and write_ops.idl. The per-command
	// field sets are derived from the command spine (catalogue.CommandMeta.FieldNames, via commandMetas);
	// this test pins that single source to the authoritative IDL. genericArgs and the nested statement
	// field sets stay command-local value-validation (docs/design/surface.md §13.4), so they are checked
	// against their own vars.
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
		{"find", commandFieldSet("find"), []string{
			"filter", "projection", "sort", "hint", "querySettings", "collation", "skip", "limit",
			"batchSize", "singleBatch", "allowDiskUse", "min", "max", "returnKey", "showRecordId",
			"$queryOptions", "tailable", "oplogReplay", "noCursorTimeout", "awaitData", "allowPartialResults",
			"let", "term", "readOnce", "allowSpeculativeMajorityRead", "$_requestResumeToken", "$_resumeAfter",
			"readConcern", "$_startAt", "runtimeConstants", "collectionUUID", "encryptionInformation",
			"mirrored", "sampleId", "includeQueryStatsMetrics",
		}},
		{"getMore", commandFieldSet("getmore"), []string{"collection", "batchSize", "maxTimeMS", "term", "lastKnownCommittedOpTime", "includeQueryStatsMetrics"}},
		{"count", commandFieldSet("count"), []string{"query", "limit", "skip", "hint", "collation", "fields", "encryptionInformation", "mirrored", "sampleId"}},
		{"aggregate", commandFieldSet("aggregate"), []string{
			"pipeline", "cursor", "explain", "allowDiskUse", "bypassDocumentValidation", "readConcern",
			"collation", "hint", "let", "needsMerge", "fromMongos", "fromRouter", "$queryOptions",
			"collectionUUID", "encryptionInformation", "isMapReduceCommand", "requestResumeToken",
			"useNewUpsert", "includeQueryStatsMetrics",
		}},
		{"insert", commandFieldSet("insert"), []string{"documents", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"update", commandFieldSet("update"), []string{"updates", "let", "runtimeConstants", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"delete", commandFieldSet("delete"), []string{"deletes", "let", "runtimeConstants", "bypassDocumentValidation", "ordered", "stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"}},
		{"findAndModify", commandFieldSet("findandmodify"), []string{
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

// TestCommandsFullyBound is the migration invariant that every command declared on the spine has a bound
// handler — a recognized command never silently degrades to the unimplemented (loud 115) branch
// (docs/design/surface.md §3; the "all commands stay bound" rule). The reverse direction (a handler naming
// an atom the spine does not declare) is enforced by surface.Bind, which panics at commandRegistry
// construction (package init), so the package would fail to load rather than reach this test.
func TestCommandsFullyBound(t *testing.T) {
	if unbound := commandRegistry.Unbound(); len(unbound) > 0 {
		t.Fatalf("commands declared on the spine but not bound to a handler: %v", unbound)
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
