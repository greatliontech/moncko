// Package command is moncko's command layer (architecture §4, wire-command-store.md §3): the single
// dispatch chokepoint that translates a decoded wire request into a reply document. It owns
// command-level shape and codes; the engine below stays pure value/Document.
//
// Every recognized command is a method on *Dispatcher with the handlerFunc signature, wired into the
// `commands` dispatch table. An implemented command runs; an unimplemented one's method returns the
// loud CommandNotSupported (it is fully defined, just not yet implemented — implementing it means
// filling in its method body). A name absent from the table is not a real MongoDB command →
// CommandNotFound. Never a silent {ok:1}. Per-command argument validation is intrinsic to each
// command parsing its own arguments (architecture §3), not a separate up-front pass.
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

// commands is the dispatch table: each recognized command (lower-cased wire name) → its handler
// method. A name absent here is not a real MongoDB command (CommandNotFound). Implemented handlers
// are in this file; the rest are in unimplemented.go and return CommandNotSupported until they
// graduate to a real implementation. This table is also the eventual scope-ledger source.
var commands = map[string]handlerFunc{
	// handshake / diagnostic — implemented
	"hello":       (*Dispatcher).hello,
	"ismaster":    (*Dispatcher).hello, // legacy alias of hello
	"ping":        (*Dispatcher).ping,
	"endsessions": (*Dispatcher).endSessions,
	"buildinfo":   (*Dispatcher).buildInfo,

	// reads + cursors
	"find":            (*Dispatcher).find,
	"getmore":         (*Dispatcher).getMore,
	"killcursors":     (*Dispatcher).killCursors,
	"count":           (*Dispatcher).count,
	"distinct":        (*Dispatcher).distinct,
	"aggregate":       (*Dispatcher).aggregate,
	"listcollections": (*Dispatcher).listCollections,
	"listindexes":     (*Dispatcher).listIndexes,

	// writes
	"insert":        (*Dispatcher).insert,
	"update":        (*Dispatcher).update,
	"delete":        (*Dispatcher).delete,
	"findandmodify": (*Dispatcher).findAndModify,
	"bulkwrite":     (*Dispatcher).bulkWrite,

	// DDL
	"create":           (*Dispatcher).create,
	"drop":             (*Dispatcher).drop,
	"dropdatabase":     (*Dispatcher).dropDatabase,
	"createindexes":    (*Dispatcher).createIndexes,
	"dropindexes":      (*Dispatcher).dropIndexes,
	"renamecollection": (*Dispatcher).renameCollection,
	"collmod":          (*Dispatcher).collMod,
	"converttocapped":  (*Dispatcher).convertToCapped,
	"reindex":          (*Dispatcher).reIndex,
	"compact":          (*Dispatcher).compact,

	// diagnostic / admin
	"serverstatus":     (*Dispatcher).serverStatus,
	"hostinfo":         (*Dispatcher).hostInfo,
	"connectionstatus": (*Dispatcher).connectionStatus,
	"listdatabases":    (*Dispatcher).listDatabases,
	"dbstats":          (*Dispatcher).dbStats,
	"collstats":        (*Dispatcher).collStats,
	"datasize":         (*Dispatcher).dataSize,
	"explain":          (*Dispatcher).explain,
	"getparameter":     (*Dispatcher).getParameter,
	"getlog":           (*Dispatcher).getLog,
	"whatsmyuri":       (*Dispatcher).whatsMyURI,
	"listcommands":     (*Dispatcher).listCommands,
	"validate":         (*Dispatcher).validate,

	// sessions
	"killsessions":    (*Dispatcher).killSessions,
	"killallsessions": (*Dispatcher).killAllSessions,
	"refreshsessions": (*Dispatcher).refreshSessions,

	// external-engine (JavaScript runtime / Atlas search). NOTE: the exact standalone behaviour of
	// the Atlas search-index commands (recognized-unsupported vs CommandNotFound on a non-Atlas
	// server) is to be confirmed against the oracle when the differential runs.
	"mapreduce":           (*Dispatcher).mapReduce,
	"createsearchindexes": (*Dispatcher).createSearchIndexes,
	"dropsearchindex":     (*Dispatcher).dropSearchIndex,
	"updatesearchindex":   (*Dispatcher).updateSearchIndex,
	"listsearchindexes":   (*Dispatcher).listSearchIndexes,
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
	h, ok := commands[strings.ToLower(req.Command)]
	if !ok {
		return nil, mongoerr.CommandNotFound(req.Command)
	}
	if err := validateFields(req); err != nil {
		return nil, err
	}
	return h(d, req)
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
