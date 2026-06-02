package command

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
)

// fieldSet is a set of accepted field names.
type fieldSet map[string]bool

func newFieldSet(names ...string) fieldSet {
	s := make(fieldSet, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

// genericArgs are the command arguments every command tolerates (mongo idl/generic_argument.idl,
// strict:false): never an unknown-field error on any command.
var genericArgs = newFieldSet(
	"apiVersion", "apiStrict", "apiDeprecationErrors", "$db", "maxTimeMS", "readConcern",
	"writeConcern", "lsid", "clientOperationKey", "txnNumber", "autocommit", "startTransaction",
	"stmtId", "comment", "$readPreference", "$clusterTime", "$audit", "$client", "$configServerState",
	"allowImplicitCollectionCreation", "$oplogQueryData", "$queryOptions", "$replData",
	"databaseVersion", "help", "shardVersion", "tracking_info", "coordinator", "maxTimeMSOpOnly",
	"usesDefaultMaxTimeMS", "$configTime", "$topologyTime", "txnRetryCounter", "mayBypassWriteBlocking",
	"expectPrefix", "requestGossipRoutingCache", "startOrContinueTransaction",
)

// commandFields maps each STRICT command moncko implements (lower-cased dispatch key) to its own
// fields, from the pinned v8.0 command IDLs. A field that is not the command-name field, a generic
// argument, or one of these is an unknown field. Commands absent here are not strictly validated:
// unimplemented commands loud-fail (CommandNotSupported) first, and the IDL-declared strict:false
// commands — hello/isMaster (deliberately lenient so unknown handshake fields are tolerated) and
// buildInfo (no IDL) — must NOT be validated. Re-verified when the oracle digest bumps.
var commandFields = map[string]fieldSet{
	"find": newFieldSet("filter", "projection", "sort", "hint", "querySettings", "collation", "skip",
		"limit", "batchSize", "singleBatch", "allowDiskUse", "min", "max", "returnKey", "showRecordId",
		"$queryOptions", "tailable", "oplogReplay", "noCursorTimeout", "awaitData", "allowPartialResults",
		"let", "term", "readOnce", "allowSpeculativeMajorityRead", "$_requestResumeToken", "$_resumeAfter",
		"readConcern", "$_startAt", "runtimeConstants", "collectionUUID", "encryptionInformation",
		"mirrored", "sampleId", "includeQueryStatsMetrics"),
	"getmore":     newFieldSet("collection", "batchSize", "term", "lastKnownCommittedOpTime", "includeQueryStatsMetrics"),
	"killcursors": newFieldSet("cursors"),
	"insert": newFieldSet("documents", "bypassDocumentValidation", "ordered", "stmtIds",
		"isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"),
	"delete": newFieldSet("deletes", "bypassDocumentValidation", "ordered", "stmtIds",
		"isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"),
	"update": newFieldSet("updates", "let", "runtimeConstants", "bypassDocumentValidation", "ordered",
		"stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement"),
	"create": newFieldSet("note", "capped", "autoIndexId", "idIndex", "size", "max", "storageEngine",
		"validator", "validationLevel", "validationAction", "indexOptionDefaults", "viewOn", "pipeline",
		"collation", "changeStreamPreAndPostImages", "timeseries", "clusteredIndex", "recordIdsReplicated",
		"expireAfterSeconds", "encryptedFields", "temp", "flags"),
	"drop":             newFieldSet("collectionUUID"),
	"dropdatabase":     newFieldSet(),
	"renamecollection": newFieldSet("to", "dropTarget", "stayTemp", "collectionUUID"),
	"listcollections":  newFieldSet("cursor", "filter", "nameOnly", "authorizedCollections", "includePendingDrops"),
	"listdatabases":    newFieldSet("nameOnly", "authorizedDatabases", "filter"),
	"count":            newFieldSet("query", "limit", "skip", "hint", "collation", "fields", "encryptionInformation", "mirrored", "sampleId"),
	"distinct":         newFieldSet("key", "query", "collation", "hint", "querySettings", "mirrored", "sampleId", "includeQueryStatsMetrics"),
	"findandmodify": newFieldSet("query", "sort", "remove", "update", "new", "upsert", "fields", "arrayFilters",
		"bypassDocumentValidation", "collation", "hint", "let", "runtimeConstants", "encryptionInformation",
		"sampleId", "bypassEmptyTsReplacement", "stmtId", "collectionUUID"),
	"aggregate": newFieldSet("pipeline", "cursor", "explain", "allowDiskUse", "bypassDocumentValidation",
		"readConcern", "collation", "hint", "let", "needsMerge", "fromMongos", "fromRouter", "$queryOptions",
		"collectionUUID", "encryptionInformation", "isMapReduceCommand", "requestResumeToken", "useNewUpsert",
		"includeQueryStatsMetrics"),
	"ping":        newFieldSet(),
	"endsessions": newFieldSet("endSessions"),
}

// validateFields enforces mongod's strict per-command field parsing: a top-level field that is not the
// command-name field, a generic command argument, or one of the command's own fields is rejected as
// an unknown field (IDLUnknownField, 40415). Only registered (implemented) commands are checked.
func validateFields(req *wire.Request) error {
	fields, ok := commandFields[strings.ToLower(req.Command)]
	if !ok {
		return nil
	}
	elems, err := req.Body.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed command document")
	}
	for _, e := range elems {
		key := e.Key()
		if key == req.Command || genericArgs[key] || fields[key] {
			continue
		}
		return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", req.Command, key)
	}
	return nil
}
