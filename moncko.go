// Package moncko is an in-process MongoDB mock you can trust: drop it in where a real mongod would
// be, and it behaves identically — or it fails loudly. It targets MongoDB 8.0 LTS and is verified by
// a differential against the real server (see docs/design/). This package is the public surface; the
// engine lives under internal/.
package moncko

import (
	"sync"
	"time"

	"github.com/greatliontech/moncko/internal/command"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Server is an in-process moncko instance. A consumer obtains a connected *mongo.Client via Client()
// (or wires the in-process Dialer into their own client options); no network port is opened.
type Server struct {
	transport *wire.Transport
	clock     func() time.Time
	newID     func() bson.ObjectID
	store     *store.Store
}

// Option configures a Server.
type Option func(*Server)

// WithClock sets the deterministic time source backing server-generated time (the handshake
// localTime today; generated dates/timestamps as those land). Defaults to time.Now.
func WithClock(clock func() time.Time) Option {
	return func(s *Server) { s.clock = clock }
}

// WithObjectIDSource sets the source of server-generated _id values for inserts that omit one (the
// deterministic ObjectID source, architecture §1). Defaults to bson.NewObjectID.
func WithObjectIDSource(newID func() bson.ObjectID) Option {
	return func(s *Server) { s.newID = newID }
}

// New constructs a Server.
func New(opts ...Option) *Server {
	s := &Server{}
	for _, o := range opts {
		o(s)
	}
	if s.newID == nil {
		s.newID = bson.NewObjectID
	}
	if s.clock == nil {
		s.clock = time.Now
	}
	s.store = store.New(s.newID, clusterTimeSource(s.clock), uuidSource())
	disp := command.New(s.clock, s.store)
	s.transport = &wire.Transport{Handle: disp.Handle}
	return s
}

// uuidSource returns a deterministic per-collection UUID source (a monotonic counter encoded as a
// 16-byte BSON UUID, subtype 4). The value is server-generated and not byte-reproducible across
// servers (like a generated _id); listCollections differentials compare collection names, not UUIDs.
func uuidSource() func() value.Binary {
	var mu sync.Mutex
	var n uint64
	return func() value.Binary {
		mu.Lock()
		n++
		v := n
		mu.Unlock()
		var b [16]byte
		for i := 15; i >= 8; i-- { // counter in the low 8 bytes, big-endian
			b[i] = byte(v)
			v >>= 8
		}
		b[6] = (b[6] & 0x0f) | 0x40 // version 4
		b[8] = (b[8] & 0x3f) | 0x80 // variant
		return value.Binary{Subtype: 4, Data: b[:]}
	}
}

// clusterTimeSource derives a monotonic server cluster timestamp from the clock: the seconds come from
// the clock, the increment disambiguates multiple ticks within one second. It backs the empty-
// timestamp replacement on insert (store), so the result is never Timestamp(0,0). Deterministic given
// a deterministic clock (WithClock), like the ObjectID source.
func clusterTimeSource(clock func() time.Time) func() value.Timestamp {
	var mu sync.Mutex
	var lastT, lastI uint32
	return func() value.Timestamp {
		mu.Lock()
		defer mu.Unlock()
		t := uint32(clock().Unix())
		if t == lastT {
			lastI++
		} else {
			lastT, lastI = t, 1
		}
		return value.Timestamp{T: lastT, I: lastI}
	}
}

// Dialer returns the in-process dialer (an options.ContextDialer): each DialContext serves one
// connection over an in-memory net.Pipe.
func (s *Server) Dialer() wire.Dialer { return s.transport.Dialer() }

// Client connects a mongo driver to this server in-process and returns it. The host is a placeholder
// the dialer ignores; directConnection keeps it a plain standalone.
func (s *Server) Client() (*mongo.Client, error) {
	opts := options.Client().
		SetHosts([]string{"127.0.0.1:27017"}).
		SetDirect(true).
		SetDialer(s.transport.Dialer()).
		SetServerSelectionTimeout(5 * time.Second)
	return mongo.Connect(opts)
}

// Close releases server resources. Per-connection serve goroutines exit on pipe EOF when their
// driver disconnects, so this is currently a no-op; it exists for forward compatibility.
func (s *Server) Close() error { return nil }
