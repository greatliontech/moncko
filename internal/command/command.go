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

	"github.com/greatliontech/moncko/internal/catalogue"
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

// commandSpec is one recognized command's dispatch entry: its lower-cased wire name, its handler, and
// whether it is strict (its top-level fields are validated against the spine-derived field set) or lenient
// (only generic args are validated). The accepted-field set, the unsupported-option list, and the
// guarantee rows all derive from the command spine (internal/catalogue, docs/design/surface.md §13) — they
// are no longer declared here.
type commandSpec struct {
	name    string
	handler handlerFunc
	strict  bool
}

func strictSpec(name string, h handlerFunc) commandSpec {
	return commandSpec{name: name, handler: h, strict: true}
}

func lenientSpec(name string, h handlerFunc) commandSpec {
	return commandSpec{name: name, handler: h}
}

// commandSpecs is the production command surface: each recognized command (lower-cased wire name) is
// declared here and then compiled into the dispatch map. A name absent here is not a real MongoDB command
// (CommandNotFound). Implemented handlers are in this file; the rest are in unimplemented.go and return
// CommandNotSupported until they graduate to a real implementation.
var commandSpecs = []commandSpec{
	// handshake / diagnostic — implemented
	lenientSpec("hello", (*Dispatcher).hello),    // strict:false: unknown handshake fields are tolerated
	lenientSpec("ismaster", (*Dispatcher).hello), // legacy alias of hello; strict:false
	strictSpec("ping", (*Dispatcher).ping),
	strictSpec("endsessions", (*Dispatcher).endSessions),
	lenientSpec("buildinfo", (*Dispatcher).buildInfo), // no IDL

	// reads + cursors
	strictSpec("find", (*Dispatcher).find),
	strictSpec("getmore", (*Dispatcher).getMore),
	strictSpec("killcursors", (*Dispatcher).killCursors),
	strictSpec("count", (*Dispatcher).count),
	strictSpec("distinct", (*Dispatcher).distinct),
	strictSpec("aggregate", (*Dispatcher).aggregate),
	strictSpec("listcollections", (*Dispatcher).listCollections),
	strictSpec("listindexes", (*Dispatcher).listIndexes),

	// writes
	strictSpec("insert", (*Dispatcher).insert),
	strictSpec("update", (*Dispatcher).update),
	strictSpec("delete", (*Dispatcher).delete),
	strictSpec("findandmodify", (*Dispatcher).findAndModify),
	lenientSpec("bulkwrite", (*Dispatcher).bulkWrite),

	// DDL
	strictSpec("create", (*Dispatcher).create),
	strictSpec("drop", (*Dispatcher).drop),
	strictSpec("dropdatabase", (*Dispatcher).dropDatabase),
	strictSpec("createindexes", (*Dispatcher).createIndexes),
	strictSpec("dropindexes", (*Dispatcher).dropIndexes),
	strictSpec("renamecollection", (*Dispatcher).renameCollection),
	lenientSpec("collmod", (*Dispatcher).collMod),
	lenientSpec("converttocapped", (*Dispatcher).convertToCapped),
	lenientSpec("reindex", (*Dispatcher).reIndex),
	lenientSpec("compact", (*Dispatcher).compact),

	// diagnostic / admin
	lenientSpec("serverstatus", (*Dispatcher).serverStatus),
	lenientSpec("hostinfo", (*Dispatcher).hostInfo),
	lenientSpec("connectionstatus", (*Dispatcher).connectionStatus),
	strictSpec("listdatabases", (*Dispatcher).listDatabases),
	lenientSpec("dbstats", (*Dispatcher).dbStats),
	lenientSpec("collstats", (*Dispatcher).collStats),
	lenientSpec("datasize", (*Dispatcher).dataSize),
	lenientSpec("explain", (*Dispatcher).explain),
	lenientSpec("getparameter", (*Dispatcher).getParameter),
	lenientSpec("getlog", (*Dispatcher).getLog),
	lenientSpec("whatsmyuri", (*Dispatcher).whatsMyURI),
	lenientSpec("listcommands", (*Dispatcher).listCommands),
	lenientSpec("validate", (*Dispatcher).validate),

	// sessions
	lenientSpec("killsessions", (*Dispatcher).killSessions),
	lenientSpec("killallsessions", (*Dispatcher).killAllSessions),
	lenientSpec("refreshsessions", (*Dispatcher).refreshSessions),

	// external-engine (JavaScript runtime / Atlas search). NOTE: the exact standalone behaviour of
	// the Atlas search-index commands (recognized-unsupported vs CommandNotFound on a non-Atlas
	// server) is to be confirmed against the oracle when the differential runs.
	lenientSpec("mapreduce", (*Dispatcher).mapReduce),
	lenientSpec("createsearchindexes", (*Dispatcher).createSearchIndexes),
	lenientSpec("dropsearchindex", (*Dispatcher).dropSearchIndex),
	lenientSpec("updatesearchindex", (*Dispatcher).updateSearchIndex),
	lenientSpec("listsearchindexes", (*Dispatcher).listSearchIndexes),
}

// commandMetas is the structured command-option surface, read once from the definition spine. The strict
// field set (validateFields) and the unsupported-option list (rejectUnsupportedCommandOptions) both derive
// from it (docs/design/surface.md §13); this package no longer hand-maintains a second copy.
var commandMetas = catalogue.CommandMetas()

// commandRegistry is the compiled dispatch table: the command spine (catalogue.Commands) with this
// package's typed handlers bound to it. surface.Bind enforces binding ⊆ definition — a handler naming an
// atom the spine does not declare panics at construction. Every recognized command is bound, so dispatch's
// unbound branch is forward-correct but currently unreached.
var commandRegistry = surface.Bind(catalogue.Commands(), commandHandlers())

// commandHandlers wires each commandSpec's handler under its wire name, wrapping a strict command with its
// spine-derived field validation and a lenient one with generic-arg validation.
func commandHandlers() map[string]handlerFunc {
	handlers := make(map[string]handlerFunc, len(commandSpecs))
	for _, spec := range commandSpecs {
		if spec.name != strings.ToLower(spec.name) {
			panic("command: commandSpecs name must be lowercase: " + spec.name)
		}
		if _, dup := handlers[spec.name]; dup {
			panic("command: duplicate commandSpecs name: " + spec.name)
		}
		if spec.strict {
			handlers[spec.name] = strictCommand(spec.handler, commandFieldSet(spec.name))
		} else {
			handlers[spec.name] = lenientCommand(spec.handler)
		}
	}
	return handlers
}

// commandFieldSet is a command's accepted top-level field set, derived from its spine CommandMeta
// (FieldNames excludes the shared generic args). It is the set strictCommand validates against. A strict
// command with no spine meta would otherwise get a silently-empty field set (rejecting all its valid
// fields), so a missing meta is a construction-time panic, not a silent wrong result.
func commandFieldSet(name string) fieldSet {
	meta, ok := commandMetas[name]
	if !ok {
		panic("command: strict command " + name + " has no spine CommandMeta (field set)")
	}
	return newFieldSet(meta.FieldNames()...)
}

// SurfaceGuarantees returns the command family's guarantee rows from the definition spine: the
// command-atom rows (reply parity, lenient fail-loud, and the strict "unknown top-level field" / "missing
// collection" errorCode rows) unioned with the option/nested/index rows derived from each command's
// structured CommandMeta (docs/design/surface.md §13). Evidence is attached by mongotest to these rows.
func SurfaceGuarantees() []surface.Guarantee {
	rows := catalogue.Commands().Guarantees()
	return append(rows, catalogue.CommandOptionGuarantees()...)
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

// dispatch is the three-way spine decision (docs/design/surface.md §6): a bound command runs; a
// declared-but-unbound command (recognized, not implemented) returns the loud CommandNotSupported (115);
// an undeclared name returns CommandNotFound. Both errors echo the ORIGINAL-case command name, because
// mongod echoes the case the client sent — so dispatch resolves on the lower-cased lookup key but builds
// the error from req.Command. It cannot use Registry.Dispatch, whose unknown/unimplemented funcs only see
// the lower-cased key. Routing through the Bound guard rather than Entry().Exec is load-bearing:
// Entry() returns ok=true for a declared-but-unbound atom with a nil Exec, so calling it directly would be
// a nil-handler panic instead of the loud 115 the trichotomy requires. Every command is currently bound,
// so the unbound branch is forward-correct but unreached.
func (d *Dispatcher) dispatch(req *wire.Request) (bson.D, error) {
	name := strings.ToLower(req.Command)
	entry, ok := commandRegistry.Entry(name)
	if !ok {
		return nil, mongoerr.CommandNotFound(req.Command)
	}
	if !commandRegistry.Bound(name) {
		return nil, mongoerr.CommandNotSupported(req.Command)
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
