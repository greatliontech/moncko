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

// commands is the dispatch table: each recognized command (lower-cased wire name) → its handler method
// with the relevant validation envelope. A name absent here is not a real MongoDB command (CommandNotFound).
// Implemented handlers are in this file; the rest are in unimplemented.go and return
// CommandNotSupported until they graduate to a real implementation. This table is also the eventual
// scope-ledger source.
var commands = map[string]handlerFunc{
	// handshake / diagnostic — implemented
	"hello":       lenientCommand((*Dispatcher).hello), // strict:false: unknown handshake fields are tolerated
	"ismaster":    lenientCommand((*Dispatcher).hello), // legacy alias of hello; strict:false
	"ping":        strictCommand((*Dispatcher).ping, newFieldSet()),
	"endsessions": strictCommand((*Dispatcher).endSessions, newFieldSet("endSessions")),
	"buildinfo":   lenientCommand((*Dispatcher).buildInfo), // no IDL

	// reads + cursors
	"find":            strictCommand((*Dispatcher).find, findFields),
	"getmore":         strictCommand((*Dispatcher).getMore, getMoreFields),
	"killcursors":     strictCommand((*Dispatcher).killCursors, newFieldSet("cursors")),
	"count":           strictCommand((*Dispatcher).count, countFields),
	"distinct":        strictCommand((*Dispatcher).distinct, newFieldSet("key", "query", "collation", "hint", "querySettings", "mirrored", "sampleId", "includeQueryStatsMetrics")),
	"aggregate":       strictCommand((*Dispatcher).aggregate, aggregateFields),
	"listcollections": strictCommand((*Dispatcher).listCollections, newFieldSet("cursor", "filter", "nameOnly", "authorizedCollections", "includePendingDrops")),
	"listindexes":     strictCommand((*Dispatcher).listIndexes, newFieldSet("cursor", "includeBuildUUIDs")),

	// writes
	"insert":        strictCommand((*Dispatcher).insert, insertFields),
	"update":        strictCommand((*Dispatcher).update, updateFields),
	"delete":        strictCommand((*Dispatcher).delete, deleteFields),
	"findandmodify": strictCommand((*Dispatcher).findAndModify, findAndModifyFields),
	"bulkwrite":     lenientCommand((*Dispatcher).bulkWrite),

	// DDL
	"create": strictCommand((*Dispatcher).create, newFieldSet("note", "capped", "autoIndexId", "idIndex", "size", "max", "storageEngine",
		"validator", "validationLevel", "validationAction", "indexOptionDefaults", "viewOn", "pipeline",
		"collation", "changeStreamPreAndPostImages", "timeseries", "clusteredIndex", "recordIdsReplicated",
		"expireAfterSeconds", "encryptedFields", "temp", "flags")),
	"drop":             strictCommand((*Dispatcher).drop, newFieldSet("collectionUUID")),
	"dropdatabase":     strictCommand((*Dispatcher).dropDatabase, newFieldSet()),
	"createindexes":    strictCommand((*Dispatcher).createIndexes, newFieldSet("indexes", "commitQuorum", "ignoreUnknownIndexOptions")),
	"dropindexes":      strictCommand((*Dispatcher).dropIndexes, newFieldSet("index", "collectionUUID")),
	"renamecollection": strictCommand((*Dispatcher).renameCollection, newFieldSet("to", "dropTarget", "stayTemp", "collectionUUID")),
	"collmod":          lenientCommand((*Dispatcher).collMod),
	"converttocapped":  lenientCommand((*Dispatcher).convertToCapped),
	"reindex":          lenientCommand((*Dispatcher).reIndex),
	"compact":          lenientCommand((*Dispatcher).compact),

	// diagnostic / admin
	"serverstatus":     lenientCommand((*Dispatcher).serverStatus),
	"hostinfo":         lenientCommand((*Dispatcher).hostInfo),
	"connectionstatus": lenientCommand((*Dispatcher).connectionStatus),
	"listdatabases":    strictCommand((*Dispatcher).listDatabases, newFieldSet("nameOnly", "authorizedDatabases", "filter")),
	"dbstats":          lenientCommand((*Dispatcher).dbStats),
	"collstats":        lenientCommand((*Dispatcher).collStats),
	"datasize":         lenientCommand((*Dispatcher).dataSize),
	"explain":          lenientCommand((*Dispatcher).explain),
	"getparameter":     lenientCommand((*Dispatcher).getParameter),
	"getlog":           lenientCommand((*Dispatcher).getLog),
	"whatsmyuri":       lenientCommand((*Dispatcher).whatsMyURI),
	"listcommands":     lenientCommand((*Dispatcher).listCommands),
	"validate":         lenientCommand((*Dispatcher).validate),

	// sessions
	"killsessions":    lenientCommand((*Dispatcher).killSessions),
	"killallsessions": lenientCommand((*Dispatcher).killAllSessions),
	"refreshsessions": lenientCommand((*Dispatcher).refreshSessions),

	// external-engine (JavaScript runtime / Atlas search). NOTE: the exact standalone behaviour of
	// the Atlas search-index commands (recognized-unsupported vs CommandNotFound on a non-Atlas
	// server) is to be confirmed against the oracle when the differential runs.
	"mapreduce":           lenientCommand((*Dispatcher).mapReduce),
	"createsearchindexes": lenientCommand((*Dispatcher).createSearchIndexes),
	"dropsearchindex":     lenientCommand((*Dispatcher).dropSearchIndex),
	"updatesearchindex":   lenientCommand((*Dispatcher).updateSearchIndex),
	"listsearchindexes":   lenientCommand((*Dispatcher).listSearchIndexes),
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
	handler, ok := commands[strings.ToLower(req.Command)]
	if !ok {
		return nil, mongoerr.CommandNotFound(req.Command)
	}
	return handler(d, req)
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
