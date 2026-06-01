package wire

import (
	"context"
	"net"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/wiremessage"
)

// HandlerFunc produces a command's reply document for a decoded request. It returns the reply doc
// (success or an {ok:0,...} error doc — command-level errors are replies, not Go errors) and a Go
// error only for an unrecoverable, connection-fatal failure (which closes the connection).
type HandlerFunc func(*Request) (bson.Raw, error)

// Transport is the in-process serve side: it owns the per-connection serve loop (the single
// transport chokepoint, wire-command-store.md §3) and dispatches each request through Handle.
type Transport struct {
	Handle HandlerFunc
}

// Dialer is an options.ContextDialer-compatible in-process dialer. Each DialContext models one TCP
// connection — the driver's pool and monitor each obtain their own — over an in-memory net.Pipe;
// no real socket is opened.
type Dialer struct{ t *Transport }

// Dialer returns the in-process dialer for this transport.
func (t *Transport) Dialer() Dialer { return Dialer{t} }

// DialContext hands the driver one end of a net.Pipe and serves the other in a goroutine. The
// network/address are ignored — the driver only ever reaches moncko, never a real host.
func (d Dialer) DialContext(_ context.Context, _, _ string) (net.Conn, error) {
	client, srv := net.Pipe()
	go d.t.serve(srv)
	return client, nil
}

// serve is the single transport chokepoint: read a framed message, decode it, dispatch it, and
// write the framed reply — until the peer closes (pipe EOF).
func (t *Transport) serve(conn net.Conn) {
	defer conn.Close()
	for {
		msg, err := ReadMessage(conn)
		if err != nil {
			return // EOF or framing error: the connection is done
		}
		req, err := Parse(msg)
		if err != nil {
			return
		}
		reply, err := t.Handle(req)
		if err != nil {
			return // connection-fatal
		}
		// An unacknowledged write (moreToCome) was processed, but the client expects no reply and
		// will not read one — writing would block forever on the synchronous pipe.
		if req.MoreToCome {
			continue
		}
		var out []byte
		if req.OpCode == wiremessage.OpQuery {
			out = BuildOpReply(req.RequestID, reply) // legacy handshake reply
		} else {
			out = BuildOpMsg(req.RequestID, reply)
		}
		if _, err := conn.Write(out); err != nil {
			return
		}
	}
}
