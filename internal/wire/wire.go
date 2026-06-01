// Package wire implements moncko's MongoDB wire-protocol framing and the in-process transport
// (architecture §4, wire-command-store.md §3). It reads/writes length-framed messages and
// decodes OP_MSG (all post-handshake traffic) and OP_QUERY (the legacy handshake only), and builds
// OP_MSG / OP_REPLY replies. OP_QUERY/OP_REPLY are deprecated opcodes used solely for the legacy
// hello the driver sends as the first frame on every connection.
//
// Byte layout is delegated to the driver's own wiremessage codec (the faithful, shared encoder);
// this package owns the moncko-side framing decisions (which sections, which reply opcode) and the
// transport (transport.go), not the byte arithmetic.
package wire

import (
	"errors"
	"fmt"
	"io"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/wiremessage"
)

const (
	// MaxMessageSize bounds a single wire message — guards against a corrupt length header and
	// matches the maxMessageSizeBytes advertised in the handshake (wire-command-store.md §3).
	MaxMessageSize = 48 * 1000 * 1000

	// headerSize is the fixed MsgHeader size (messageLength, requestID, responseTo, opCode).
	headerSize = 16

	// MinWireVersion / MaxWireVersion bound the wire-protocol versions moncko advertises in the
	// handshake; the range must overlap the driver's supported range (wire-command-store.md §3).
	MinWireVersion = 0
	MaxWireVersion = 25
)

// Request is a decoded client message.
type Request struct {
	RequestID  int32
	OpCode     wiremessage.OpCode
	Command    string                // first key of Body — the command name
	Body       bson.Raw              // command document (OP_MSG type-0 body / OP_QUERY query)
	Sequences  map[string][]bson.Raw // OP_MSG type-1 document sequences, keyed by identifier
	MoreToCome bool                  // OP_MSG moreToCome: an unacknowledged write expecting no reply
}

// ReadMessage reads one complete length-framed wire message (header + body) from r.
func ReadMessage(r io.Reader) ([]byte, error) {
	var lenBuf [4]byte
	if _, err := io.ReadFull(r, lenBuf[:]); err != nil {
		return nil, err
	}
	length := int32(lenBuf[0]) | int32(lenBuf[1])<<8 | int32(lenBuf[2])<<16 | int32(lenBuf[3])<<24
	if length < headerSize || int64(length) > MaxMessageSize {
		return nil, fmt.Errorf("wire: invalid message length %d", length)
	}
	msg := make([]byte, length)
	copy(msg, lenBuf[:])
	if _, err := io.ReadFull(r, msg[4:]); err != nil {
		return nil, err
	}
	return msg, nil
}

// Parse decodes a framed message into a Request.
func Parse(msg []byte) (*Request, error) {
	_, reqID, _, opcode, body, ok := wiremessage.ReadHeader(msg)
	if !ok {
		return nil, errors.New("wire: short header")
	}
	switch opcode {
	case wiremessage.OpMsg:
		return parseOpMsg(reqID, body)
	case wiremessage.OpQuery:
		return parseOpQuery(reqID, body)
	default:
		return nil, fmt.Errorf("wire: unsupported opcode %s", opcode)
	}
}

func parseOpMsg(reqID int32, body []byte) (*Request, error) {
	flags, rem, ok := wiremessage.ReadMsgFlags(body)
	if !ok {
		return nil, errors.New("wire: OP_MSG flags")
	}
	// A checksum, when present, is the trailing 4 bytes after all sections. moncko advertises no
	// checksum support, but tolerates and ignores one if sent (wire-command-store.md §3).
	if flags&wiremessage.ChecksumPresent != 0 {
		if len(rem) < 4 {
			return nil, errors.New("wire: OP_MSG checksum")
		}
		rem = rem[:len(rem)-4]
	}

	req := &Request{
		RequestID:  reqID,
		OpCode:     wiremessage.OpMsg,
		MoreToCome: flags&wiremessage.MoreToCome != 0,
	}
	for len(rem) > 0 {
		var st wiremessage.SectionType
		st, rem, ok = wiremessage.ReadMsgSectionType(rem)
		if !ok {
			return nil, errors.New("wire: OP_MSG section type")
		}
		switch st {
		case wiremessage.SingleDocument:
			var doc bsoncore.Document
			doc, rem, ok = wiremessage.ReadMsgSectionSingleDocument(rem)
			if !ok {
				return nil, errors.New("wire: OP_MSG body section")
			}
			if req.Body != nil {
				return nil, errors.New("wire: OP_MSG has multiple body sections")
			}
			req.Body = bson.Raw(doc)
		case wiremessage.DocumentSequence:
			var id string
			var docs []bsoncore.Document
			id, docs, rem, ok = wiremessage.ReadMsgSectionDocumentSequence(rem)
			if !ok {
				return nil, errors.New("wire: OP_MSG document sequence")
			}
			if req.Sequences == nil {
				req.Sequences = make(map[string][]bson.Raw)
			}
			for _, d := range docs {
				req.Sequences[id] = append(req.Sequences[id], bson.Raw(d))
			}
		default:
			return nil, fmt.Errorf("wire: OP_MSG unknown section type %d", st)
		}
	}
	if req.Body == nil {
		return nil, errors.New("wire: OP_MSG missing body section")
	}
	req.Command = firstKey(req.Body)
	return req, nil
}

func parseOpQuery(reqID int32, body []byte) (*Request, error) {
	_, rem, ok := wiremessage.ReadQueryFlags(body)
	if !ok {
		return nil, errors.New("wire: OP_QUERY flags")
	}
	_, rem, ok = wiremessage.ReadQueryFullCollectionName(rem)
	if !ok {
		return nil, errors.New("wire: OP_QUERY fullCollectionName")
	}
	_, rem, ok = wiremessage.ReadQueryNumberToSkip(rem)
	if !ok {
		return nil, errors.New("wire: OP_QUERY numberToSkip")
	}
	_, rem, ok = wiremessage.ReadQueryNumberToReturn(rem)
	if !ok {
		return nil, errors.New("wire: OP_QUERY numberToReturn")
	}
	qdoc, _, ok := wiremessage.ReadQueryQuery(rem)
	if !ok {
		return nil, errors.New("wire: OP_QUERY query")
	}
	return &Request{
		RequestID: reqID,
		OpCode:    wiremessage.OpQuery,
		Body:      bson.Raw(qdoc),
		Command:   firstKey(bson.Raw(qdoc)),
	}, nil
}

// BuildOpMsg builds a single-document OP_MSG reply (flags 0) to respTo — all post-handshake replies.
func BuildOpMsg(respTo int32, doc []byte) []byte {
	idx, dst := wiremessage.AppendHeaderStart(nil, wiremessage.NextRequestID(), respTo, wiremessage.OpMsg)
	dst = wiremessage.AppendMsgFlags(dst, 0)
	dst = wiremessage.AppendMsgSectionType(dst, wiremessage.SingleDocument)
	dst = append(dst, doc...)
	return bsoncore.UpdateLength(dst, idx, int32(len(dst))-idx)
}

// BuildOpReply builds an OP_REPLY carrying one document — used only for the legacy handshake reply.
func BuildOpReply(respTo int32, doc []byte) []byte {
	idx, dst := wiremessage.AppendHeaderStart(nil, wiremessage.NextRequestID(), respTo, wiremessage.OpReply)
	dst = wiremessage.AppendReplyFlags(dst, 0)
	dst = wiremessage.AppendReplyCursorID(dst, 0)
	dst = wiremessage.AppendReplyStartingFrom(dst, 0)
	dst = wiremessage.AppendReplyNumberReturned(dst, 1)
	dst = append(dst, doc...)
	return bsoncore.UpdateLength(dst, idx, int32(len(dst))-idx)
}

func firstKey(doc bson.Raw) string {
	e, err := doc.IndexErr(0)
	if err != nil {
		return ""
	}
	return e.Key()
}
