// Package command is moncko's command layer (architecture §4, wire-command-store.md §3): the single
// dispatch chokepoint that translates a decoded wire request into a reply document. It owns
// command-level shape and codes; the engine below stays pure value/Document.
//
// Every recognized command is a method on *Dispatcher with the handlerFunc signature, wired into the
// `commands` table through a strict or lenient command wrapper. An implemented command runs; an
// unimplemented one's method returns the loud CommandNotSupported (it is fully defined, just not yet
// implemented — implementing it means filling in its method body and, if strict, its field set). A name
// absent from the table is not a real MongoDB command → CommandNotFound. Never a silent {ok:1}.
// Strict wrappers make the top-level IDL envelope the first step of the command handler; detailed
// argument semantics remain owned by the command parser.
package command

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	maxBSONObjectSize            = 16 * 1024 * 1024
	maxWriteBatchSize            = 100000
	logicalSessionTimeoutMinutes = 30

	// The MongoDB version moncko reports (buildInfo). The modifier slot is 0 for a release.
	versionMajor    = 8
	versionMinor    = 0
	versionPatch    = 0
	versionModifier = 0
)

// Dispatcher serves commands. It holds the store, the open-cursor registry, and the deterministic
// clock backing the handshake localTime.
type Dispatcher struct {
	clock   func() time.Time
	store   *store.Store
	cursors *cursorRegistry
}

// New returns a Dispatcher over st, using clock for the handshake localTime (the deterministic time
// source, architecture §1). If clock is nil, time.Now is used.
func New(clock func() time.Time, st *store.Store) *Dispatcher {
	if clock == nil {
		clock = time.Now
	}
	return &Dispatcher{clock: clock, store: st, cursors: newCursorRegistry()}
}

// handlerFunc runs one command: request → reply document. Every command is a method on *Dispatcher
// with this signature.
type handlerFunc func(*Dispatcher, *wire.Request) (bson.D, error)

func strictCommand(h handlerFunc, fields fieldSet) handlerFunc {
	return func(d *Dispatcher, req *wire.Request) (bson.D, error) {
		if err := validateFields(req, fields); err != nil {
			return nil, err
		}
		return h(d, req)
	}
}

func lenientCommand(h handlerFunc) handlerFunc {
	return func(d *Dispatcher, req *wire.Request) (bson.D, error) {
		if err := validateLenientGenericArgs(req.Body); err != nil {
			return nil, err
		}
		return h(d, req)
	}
}

var findFields = newFieldSet("filter", "projection", "sort", "hint", "querySettings", "collation", "skip",
	"limit", "batchSize", "singleBatch", "allowDiskUse", "min", "max", "returnKey", "showRecordId",
	"$queryOptions", "tailable", "oplogReplay", "noCursorTimeout", "awaitData", "allowPartialResults",
	"let", "term", "readOnce", "allowSpeculativeMajorityRead", "$_requestResumeToken", "$_resumeAfter",
	"readConcern", "$_startAt", "runtimeConstants", "collectionUUID", "encryptionInformation",
	"mirrored", "sampleId", "includeQueryStatsMetrics")

var getMoreFields = newFieldSet("collection", "batchSize", "maxTimeMS", "term", "lastKnownCommittedOpTime", "includeQueryStatsMetrics")

var countFields = newFieldSet("query", "limit", "skip", "hint", "collation", "fields", "encryptionInformation", "mirrored", "sampleId")

var aggregateFields = newFieldSet("pipeline", "cursor", "explain", "allowDiskUse", "bypassDocumentValidation", "readConcern", "collation", "hint", "let", "needsMerge", "fromMongos", "fromRouter", "$queryOptions", "collectionUUID", "encryptionInformation", "isMapReduceCommand", "requestResumeToken", "useNewUpsert", "includeQueryStatsMetrics")

var insertFields = newFieldSet("documents", "bypassDocumentValidation", "ordered", "stmtIds",
	"isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement")

var updateFields = newFieldSet("updates", "let", "runtimeConstants", "bypassDocumentValidation", "ordered",
	"stmtIds", "isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement")

var deleteFields = newFieldSet("deletes", "let", "runtimeConstants", "bypassDocumentValidation", "ordered", "stmtIds",
	"isTimeseriesNamespace", "collectionUUID", "encryptionInformation", "bypassEmptyTsReplacement")

var findAndModifyFields = newFieldSet("query", "sort", "remove", "update", "new", "upsert", "fields", "arrayFilters",
	"bypassDocumentValidation", "collation", "hint", "let", "runtimeConstants", "encryptionInformation",
	"sampleId", "bypassEmptyTsReplacement", "stmtId", "collectionUUID")

type commandSpec struct {
	name       string
	handler    handlerFunc
	fields     fieldSet
	strict     bool
	guarantees []surface.Guarantee
}

func strictSpec(name string, h handlerFunc, fields fieldSet, guarantees ...surface.Guarantee) commandSpec {
	return commandSpec{name: name, handler: h, fields: fields, strict: true, guarantees: guarantees}
}

func lenientSpec(name string, h handlerFunc, guarantees ...surface.Guarantee) commandSpec {
	return commandSpec{name: name, handler: h, guarantees: guarantees}
}

// commandSpecs is the production command surface: each recognized command (lower-cased wire name) is
// declared here and then compiled into the dispatch map. A name absent here is not a real MongoDB command
// (CommandNotFound). Implemented handlers are in this file; the rest are in unimplemented.go and return
// CommandNotSupported until they graduate to a real implementation.
var commandSpecs = []commandSpec{
	// handshake / diagnostic — implemented
	lenientSpec("hello", (*Dispatcher).hello, lenientCommandOutcomeParity()),    // strict:false: unknown handshake fields are tolerated
	lenientSpec("ismaster", (*Dispatcher).hello, lenientCommandOutcomeParity()), // legacy alias of hello; strict:false
	strictSpec("ping", (*Dispatcher).ping, newFieldSet()),
	strictSpec("endsessions", (*Dispatcher).endSessions, newFieldSet("endSessions")),
	lenientSpec("buildinfo", (*Dispatcher).buildInfo), // no IDL

	// reads + cursors
	strictSpec("find", (*Dispatcher).find, findFields),
	strictSpec("getmore", (*Dispatcher).getMore, getMoreFields),
	strictSpec("killcursors", (*Dispatcher).killCursors, newFieldSet("cursors")),
	strictSpec("count", (*Dispatcher).count, countFields),
	strictSpec("distinct", (*Dispatcher).distinct, newFieldSet("key", "query", "collation", "hint", "querySettings", "mirrored", "sampleId", "includeQueryStatsMetrics")),
	strictSpec("aggregate", (*Dispatcher).aggregate, aggregateFields),
	strictSpec("listcollections", (*Dispatcher).listCollections, newFieldSet("cursor", "filter", "nameOnly", "authorizedCollections", "includePendingDrops"), listCollectionsReplyParity()),
	strictSpec("listindexes", (*Dispatcher).listIndexes, newFieldSet("cursor", "includeBuildUUIDs")),

	// writes
	strictSpec("insert", (*Dispatcher).insert, insertFields),
	strictSpec("update", (*Dispatcher).update, updateFields),
	strictSpec("delete", (*Dispatcher).delete, deleteFields),
	strictSpec("findandmodify", (*Dispatcher).findAndModify, findAndModifyFields),
	lenientSpec("bulkwrite", (*Dispatcher).bulkWrite),

	// DDL
	strictSpec("create", (*Dispatcher).create, newFieldSet("note", "capped", "autoIndexId", "idIndex", "size", "max", "storageEngine",
		"validator", "validationLevel", "validationAction", "indexOptionDefaults", "viewOn", "pipeline",
		"collation", "changeStreamPreAndPostImages", "timeseries", "clusteredIndex", "recordIdsReplicated",
		"expireAfterSeconds", "encryptedFields", "temp", "flags"), createCommandReplyParity()),
	strictSpec("drop", (*Dispatcher).drop, newFieldSet("collectionUUID"), dropCommandReplyParity()),
	strictSpec("dropdatabase", (*Dispatcher).dropDatabase, newFieldSet(), dropDatabaseOutcomeParity()),
	strictSpec("createindexes", (*Dispatcher).createIndexes, newFieldSet("indexes", "commitQuorum", "ignoreUnknownIndexOptions")),
	strictSpec("dropindexes", (*Dispatcher).dropIndexes, newFieldSet("index", "collectionUUID")),
	strictSpec("renamecollection", (*Dispatcher).renameCollection, newFieldSet("to", "dropTarget", "stayTemp", "collectionUUID"), renameCommandReplyParity()),
	lenientSpec("collmod", (*Dispatcher).collMod, failLoud(surface.FamilyCommand, "collMod", "recognized collection command")),
	lenientSpec("converttocapped", (*Dispatcher).convertToCapped, failLoud(surface.FamilyCommand, "convertToCapped", "recognized collection command")),
	lenientSpec("reindex", (*Dispatcher).reIndex),
	lenientSpec("compact", (*Dispatcher).compact),

	// diagnostic / admin
	lenientSpec("serverstatus", (*Dispatcher).serverStatus, failLoud(surface.FamilyCommand, "serverStatus", "recognized command")),
	lenientSpec("hostinfo", (*Dispatcher).hostInfo, failLoud(surface.FamilyCommand, "hostInfo", "recognized admin command")),
	lenientSpec("connectionstatus", (*Dispatcher).connectionStatus, failLoud(surface.FamilyCommand, "connectionStatus", "recognized command")),
	strictSpec("listdatabases", (*Dispatcher).listDatabases, newFieldSet("nameOnly", "authorizedDatabases", "filter"), listDatabasesOutcomeParity()),
	lenientSpec("dbstats", (*Dispatcher).dbStats, failLoud(surface.FamilyCommand, "dbStats", "recognized command")),
	lenientSpec("collstats", (*Dispatcher).collStats, failLoud(surface.FamilyCommand, "collStats", "recognized command")),
	lenientSpec("datasize", (*Dispatcher).dataSize),
	lenientSpec("explain", (*Dispatcher).explain, failLoud(surface.FamilyCommand, "explain", "find command")),
	lenientSpec("getparameter", (*Dispatcher).getParameter, failLoud(surface.FamilyCommand, "getParameter", "recognized admin command")),
	lenientSpec("getlog", (*Dispatcher).getLog, failLoud(surface.FamilyCommand, "getLog", "recognized admin command")),
	lenientSpec("whatsmyuri", (*Dispatcher).whatsMyURI, failLoud(surface.FamilyCommand, "whatsmyuri", "recognized admin command")),
	lenientSpec("listcommands", (*Dispatcher).listCommands, failLoud(surface.FamilyCommand, "listCommands", "recognized command")),
	lenientSpec("validate", (*Dispatcher).validate, failLoud(surface.FamilyCommand, "validate", "recognized command")),

	// sessions
	lenientSpec("killsessions", (*Dispatcher).killSessions),
	lenientSpec("killallsessions", (*Dispatcher).killAllSessions),
	lenientSpec("refreshsessions", (*Dispatcher).refreshSessions),

	// external-engine (JavaScript runtime / Atlas search). NOTE: the exact standalone behaviour of
	// the Atlas search-index commands (recognized-unsupported vs CommandNotFound on a non-Atlas
	// server) is to be confirmed against the oracle when the differential runs.
	lenientSpec("mapreduce", (*Dispatcher).mapReduce, failLoud(surface.FamilyCommand, "mapReduce", "javascript runtime")),
	lenientSpec("createsearchindexes", (*Dispatcher).createSearchIndexes),
	lenientSpec("dropsearchindex", (*Dispatcher).dropSearchIndex),
	lenientSpec("updatesearchindex", (*Dispatcher).updateSearchIndex),
	lenientSpec("listsearchindexes", (*Dispatcher).listSearchIndexes),
}

// commandRegistry is the compiled dispatch table. It is derived from commandSpecs so dispatch and
// surface declarations cannot list different recognized command names.
var commandRegistry = surface.NewRegistry[handlerFunc](surface.FamilyCommand, func(name string) error {
	return mongoerr.CommandNotFound(name)
}, commandEntries(commandSpecs))

func commandEntries(specs []commandSpec) []surface.Entry[handlerFunc] {
	entries := make([]surface.Entry[handlerFunc], 0, len(specs))
	seen := map[string]bool{}
	for _, spec := range specs {
		if spec.name != strings.ToLower(spec.name) {
			panic("command: commandSpecs name must be lowercase: " + spec.name)
		}
		if seen[spec.name] {
			panic("command: duplicate commandSpecs name: " + spec.name)
		}
		seen[spec.name] = true
		h := spec.handler
		if spec.strict {
			h = strictCommand(spec.handler, spec.fields)
		} else {
			h = lenientCommand(spec.handler)
		}
		entries = append(entries, surface.Entry[handlerFunc]{
			Name:       spec.name,
			Atom:       surface.Atom{Family: surface.FamilyCommand, Name: spec.name},
			Exec:       h,
			Guarantees: spec.guarantees,
		})
	}
	return entries
}

// SurfaceGuarantees returns command-family guarantee rows declared by this package. Fixture evidence is
// attached by mongotest to these rows.
func SurfaceGuarantees() []surface.Guarantee {
	rows := commandRegistry.Guarantees()
	rows = append(rows,
		cursorReplyParity(surface.FamilyOption, "aggregate.cursor.batchSize", "one-doc firstBatch leaves cursor open"),
		cursorReplyParity(surface.FamilyOption, "find.batchSize", "zero opens empty firstBatch"),
		cursorReplyParity(surface.FamilyOption, "find.singleBatch", "batchSize 1 closes firstBatch"),
		cursorReplyParity(surface.FamilyOption, "getMore.batchSize", "zero drains cursor"),
		cursorReplyParity(surface.FamilyOption, "getMore.batchSize", "positive leaves cursor open"),
		errorCode(surface.FamilyCommand, "find", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "count", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "distinct", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "insert", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "delete", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "create", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "drop", "unknown top-level field"),
		errorCode(surface.FamilyCommand, "listindexes", "missing collection"),
		errorCode(surface.FamilyCommand, "dropindexes", "missing collection"),
		errorCode(surface.FamilyCommand, "ping", "unknown top-level field"),

		errorCode(surface.FamilyOption, "find.maxTimeMS", "negative"),
		errorCode(surface.FamilyOption, "find.maxTimeMS", "non-numeric"),
		errorCode(surface.FamilyOption, "ping.maxTimeMS", "non-numeric"),
		errorCode(surface.FamilyOption, "ping.maxTimeMS", "fractional"),
		errorCode(surface.FamilyOption, "ping.maxTimeMS", "int32 overflow"),
		errorCode(surface.FamilyOption, "hello.maxTimeMS", "negative"),
		errorCode(surface.FamilyOption, "buildInfo.maxTimeMS", "non-numeric"),
		errorCode(surface.FamilyOption, "buildInfo.maxTimeMS", "fractional"),
		errorCode(surface.FamilyOption, "buildInfo.maxTimeMS", "int32 overflow"),
		errorCode(surface.FamilyOption, "find.skip", "negative"),
		errorCode(surface.FamilyOption, "find.limit", "negative"),
		errorCode(surface.FamilyOption, "find.batchSize", "negative"),
		errorCode(surface.FamilyOption, "find.singleBatch", "non-bool"),
		errorCode(surface.FamilyOption, "aggregate.cursor", "non-document"),
		errorCode(surface.FamilyOption, "aggregate.cursor.notAField", "unknown field"),
		errorCode(surface.FamilyOption, "aggregate.cursor.batchSize", "negative"),
		errorCode(surface.FamilyOption, "aggregate.hint", "unknown index"),
		errorCode(surface.FamilyOption, "count.skip", "negative"),
		errorCode(surface.FamilyOption, "count.hint", "unknown index"),
		errorCode(surface.FamilyOption, "findAndModify.hint", "unknown index"),
		errorCode(surface.FamilyOption, "getMore.batchSize", "negative"),
		errorCode(surface.FamilyOption, "getMore.maxTimeMS", "non-awaitData cursor"),
		errorCode(surface.FamilyNestedOption, "update.updates[].notAField", "unknown field"),
		errorCode(surface.FamilyNestedOption, "delete.deletes[].notAField", "unknown field"),

		failLoud(surface.FamilyOption, "find.collation", "simple collation"),
		failLoud(surface.FamilyOption, "find.let", "command variables"),
		failLoud(surface.FamilyOption, "find.returnKey", "metadata projection"),
		failLoud(surface.FamilyOption, "find.showRecordId", "record id metadata"),
		failLoud(surface.FamilyOption, "find.min", "indexed bounds"),
		failLoud(surface.FamilyOption, "find.max", "indexed bounds"),
		failLoud(surface.FamilyOption, "find.min+max", "indexed bounds"),
		failLoud(surface.FamilyOption, "count.collation", "simple collation"),
		failLoud(surface.FamilyOption, "distinct.collation", "simple collation"),
		failLoud(surface.FamilyOption, "aggregate.collation", "simple collation"),
		failLoud(surface.FamilyOption, "aggregate.explain", "explain plan"),
		failLoud(surface.FamilyOption, "aggregate.let", "command variables"),
		failLoud(surface.FamilyOption, "update.let", "command variables"),
		failLoud(surface.FamilyOption, "delete.let", "command variables"),
		failLoud(surface.FamilyOption, "findAndModify.fields", "projection"),
		failLoud(surface.FamilyOption, "findAndModify.arrayFilters", "array filters"),
		failLoud(surface.FamilyOption, "findAndModify.collation", "simple collation"),
		failLoud(surface.FamilyOption, "findAndModify.let", "command variables"),
		failLoud(surface.FamilyOption, "create.capped", "collection option"),
		failLoud(surface.FamilyOption, "create.validator", "collection option"),
		failLoud(surface.FamilyOption, "create.collation", "collection option"),

		failLoud(surface.FamilyNestedOption, "update.updates[].collation", "statement collation"),
		failLoud(surface.FamilyNestedOption, "update.updates[].sort", "single-update sort"),
		failLoud(surface.FamilyNestedOption, "delete.deletes[].collation", "statement collation"),

		errorCode(surface.FamilyIndexOption, "createIndexes.indexes[].key", "missing"),
		errorCode(surface.FamilyIndexOption, "createIndexes.indexes[].name", "missing"),
		errorCode(surface.FamilyIndexKey, "createIndexes.indexes[].key", "empty key pattern"),
		failLoud(surface.FamilyIndexOption, "createIndexes.indexes[].sparse", "index option"),
		failLoud(surface.FamilyIndexOption, "createIndexes.indexes[].partialFilterExpression", "index option"),
		failLoud(surface.FamilyIndexOption, "createIndexes.indexes[].collation", "index option"),
		failLoud(surface.FamilyIndexOption, "createIndexes.indexes[].expireAfterSeconds", "index option"),
		failLoud(surface.FamilyIndexKey, "text", "external text engine"),
	)
	return append([]surface.Guarantee(nil), rows...)
}

func cursorReplyParity(family surface.Family, name, region string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: family, Name: name},
		Region:      region,
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareByteExact,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCursorReply,
		Evidence:    surface.Evidence{Runner: surface.EvidenceCursorBatch},
	}
}

func createCommandReplyParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "target states byte-exact ok reply",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareByteExact,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceCreateCommandReply,
			Cases:  []surface.EvidenceCase{surface.EvidenceCaseAbsent, surface.EvidenceCaseEmpty, surface.EvidenceCaseWithDocs},
		},
	}
}

func dropCommandReplyParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "target states ns/nIndexesWas reply and empty post-state",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareByteExact,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceDropCommandReply,
			Cases:  []surface.EvidenceCase{surface.EvidenceCaseAbsent, surface.EvidenceCaseEmpty, surface.EvidenceCaseWithDocs},
		},
	}
}

func dropDatabaseOutcomeParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "database states command outcome and empty seeded collections",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareCommandOutcome,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceDropDatabaseOutcome,
			Cases: []surface.EvidenceCase{
				surface.EvidenceCaseDropDatabaseSingleCollection,
				surface.EvidenceCaseDropDatabaseMultipleCollections,
				surface.EvidenceCaseDropDatabaseAbsent,
				surface.EvidenceCaseDropDatabaseRedrop,
			},
		},
	}
}

func lenientCommandOutcomeParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "unknown top-level field tolerated",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareCommandOutcome,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence:    surface.Evidence{Runner: surface.EvidenceLenientCommandOutcome},
	}
}

func listCollectionsReplyParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "full/nameOnly/filter collection name set",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareLogicalSet,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCursorReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceListCollectionsReply,
			Cases: []surface.EvidenceCase{
				surface.EvidenceCaseListCollectionsFull,
				surface.EvidenceCaseListCollectionsNameOnly,
				surface.EvidenceCaseListCollectionsNameFilter,
				surface.EvidenceCaseListCollectionsNameFilterNoMatch,
			},
		},
	}
}

func listDatabasesOutcomeParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "nameOnly/full command outcome and required/absent name membership",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareCommandOutcome,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceListDatabasesOutcome,
			Cases: []surface.EvidenceCase{
				surface.EvidenceCaseListDatabasesNameOnly,
				surface.EvidenceCaseListDatabasesFull,
			},
		},
	}
}

func renameCommandReplyParity() surface.Guarantee {
	return surface.Guarantee{
		Region:      "state matrix ok/code reply and byte-exact post-state",
		Expectation: surface.ExpectationParity,
		Compare:     surface.CompareByteExact,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandReply,
		Evidence: surface.Evidence{
			Runner: surface.EvidenceRenameCommandReply,
			Cases:  []surface.EvidenceCase{surface.EvidenceCaseRenameStateMatrix},
		},
	}
}

func errorCode(family surface.Family, name, region string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: family, Name: name},
		Region:      region,
		Expectation: surface.ExpectationError,
		Compare:     surface.CompareErrorCode,
		Oracle:      surface.OracleStandaloneRejects,
		Placement:   surface.PlacementCommandError,
		Evidence:    surface.Evidence{Runner: surface.EvidenceCommandError},
	}
}

func failLoud(family surface.Family, name, region string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: family, Name: name},
		Region:      region,
		Expectation: surface.ExpectationFailLoud,
		Compare:     surface.CompareOracleOKMonckoUnsupported,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementCommandError,
		Evidence:    surface.Evidence{Runner: surface.EvidenceFailLoud},
	}
}

// Handle is the wire.HandlerFunc: it renders one request to a reply document. Command failures are
// coded {ok:0,...} reply documents; a Go error is returned only when even rendering a reply fails
// (connection-fatal).
func (d *Dispatcher) Handle(req *wire.Request) (bson.Raw, error) {
	reply, cmdErr := d.dispatch(req)
	if cmdErr != nil {
		var ce *mongoerr.CommandError
		if !errors.As(cmdErr, &ce) {
			ce = mongoerr.Internal(cmdErr.Error())
		}
		reply = ce.Reply()
	}
	raw, err := bson.Marshal(reply)
	if err != nil {
		if raw, err = bson.Marshal(mongoerr.Internal("reply marshal failed").Reply()); err != nil {
			return nil, err // truly fatal
		}
	}
	return raw, nil
}

func (d *Dispatcher) dispatch(req *wire.Request) (bson.D, error) {
	entry, ok := commandRegistry.Entry(strings.ToLower(req.Command))
	if !ok {
		return nil, mongoerr.CommandNotFound(req.Command)
	}
	return entry.Exec(d, req)
}

// --- implemented handlers ---

func (d *Dispatcher) ping(*wire.Request) (bson.D, error) {
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

// endSessions is a no-op acknowledgement on a standalone (no session state affects results).
func (d *Dispatcher) endSessions(*wire.Request) (bson.D, error) {
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

func (d *Dispatcher) buildInfo(*wire.Request) (bson.D, error) {
	return bson.D{
		{Key: "version", Value: fmt.Sprintf("%d.%d.%d", versionMajor, versionMinor, versionPatch)},
		{Key: "versionArray", Value: bson.A{int32(versionMajor), int32(versionMinor), int32(versionPatch), int32(versionModifier)}},
		{Key: "gitVersion", Value: ""},
		{Key: "ok", Value: float64(1)},
	}, nil
}

// hello is the handshake reply. The field set is what the driver's NewServerDescription requires to
// accept moncko as a usable standalone (wire-command-store.md §3). Omitting setName/hosts/msg ⇒
// Standalone; omitting topologyVersion ⇒ polling monitor; advertising no compression ⇒ no
// OP_COMPRESSED.
func (d *Dispatcher) hello(*wire.Request) (bson.D, error) {
	return bson.D{
		{Key: "helloOk", Value: true},
		{Key: "isWritablePrimary", Value: true},
		{Key: "maxBsonObjectSize", Value: int32(maxBSONObjectSize)},
		{Key: "maxMessageSizeBytes", Value: int32(wire.MaxMessageSize)},
		{Key: "maxWriteBatchSize", Value: int32(maxWriteBatchSize)},
		{Key: "localTime", Value: d.clock()},
		{Key: "logicalSessionTimeoutMinutes", Value: int32(logicalSessionTimeoutMinutes)},
		{Key: "minWireVersion", Value: int32(wire.MinWireVersion)},
		{Key: "maxWireVersion", Value: int32(wire.MaxWireVersion)},
		{Key: "ok", Value: float64(1)},
	}, nil
}
