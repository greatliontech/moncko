// Package command is moncko's command layer (architecture §4, wire-command-store.md §3): the single
// dispatch chokepoint that translates a decoded wire request into a reply document. It owns
// command-level shape and codes; the engine below stays pure value/Document.
//
// Dispatch is by the first key of the command document (the command name). A command absent from the
// dispatch is the loud CommandNotFound — never a silent {ok:1}. Per-command argument validation is
// intrinsic to each command parsing its own arguments (architecture §3: parsing is validation), not
// a separate up-front pass; it arrives with the commands that have arguments.
package command

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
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

// Dispatcher serves commands. It holds moncko-specific sources (the deterministic clock backing the
// handshake localTime); the store and other engine layers attach here as they land.
type Dispatcher struct {
	clock func() time.Time
}

// New returns a Dispatcher using clock for the handshake localTime (the deterministic time source,
// architecture §1). If clock is nil, time.Now is used.
func New(clock func() time.Time) *Dispatcher {
	if clock == nil {
		clock = time.Now
	}
	return &Dispatcher{clock: clock}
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

// dispatch routes a command by name. A switch is the whole dispatch table while the set is this
// small; it grows into a richer structure — and the scope-ledger binding — when the command set
// earns it.
func (d *Dispatcher) dispatch(req *wire.Request) (bson.D, error) {
	switch strings.ToLower(req.Command) {
	case "hello", "ismaster":
		return d.hello(), nil
	case "ping", "endsessions":
		return bson.D{{Key: "ok", Value: float64(1)}}, nil
	case "buildinfo":
		return d.buildInfo(), nil
	default:
		return nil, mongoerr.CommandNotFound(req.Command)
	}
}

func (d *Dispatcher) buildInfo() bson.D {
	return bson.D{
		{Key: "version", Value: fmt.Sprintf("%d.%d.%d", versionMajor, versionMinor, versionPatch)},
		{Key: "versionArray", Value: bson.A{int32(versionMajor), int32(versionMinor), int32(versionPatch), int32(versionModifier)}},
		{Key: "gitVersion", Value: ""},
		{Key: "ok", Value: float64(1)},
	}
}

// hello is the handshake reply. The field set is what the driver's NewServerDescription requires to
// accept moncko as a usable standalone (wire-command-store.md §3). Omitting setName/hosts/msg ⇒
// Standalone; omitting topologyVersion ⇒ polling monitor; advertising no compression ⇒ no
// OP_COMPRESSED.
func (d *Dispatcher) hello() bson.D {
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
	}
}
