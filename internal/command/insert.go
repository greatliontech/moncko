package command

import (
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// insert stores the command's documents and replies {n, writeErrors?, ok}. Documents arrive as the
// OP_MSG `documents` type-1 sequence (the driver's form) and/or inline in the body; both are honored.
func (d *Dispatcher) insert(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, req.Command)
	docs, err := requestDocumentList(req, "insert", "documents")
	if err != nil {
		return nil, err
	}
	n, werrs := d.store.Insert(ns, docs, boolDefault(req.Body, "ordered", true))
	return writeReply(n, storeWriteErrors(werrs)), nil
}
