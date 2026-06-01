package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// insert stores the command's documents and replies {n, writeErrors?, ok}. Documents arrive as the
// OP_MSG `documents` type-1 sequence (the driver's form) and/or inline in the body; both are honored.
func (d *Dispatcher) insert(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, req.Command)
	docs, err := insertDocuments(req)
	if err != nil {
		return nil, err
	}
	n, werrs := d.store.Insert(ns, docs, boolDefault(req.Body, "ordered", true))

	reply := bson.D{{Key: "n", Value: int32(n)}}
	if len(werrs) > 0 {
		arr := bson.A{}
		for _, w := range werrs {
			arr = append(arr, bson.D{
				{Key: "index", Value: int32(w.Index)},
				{Key: "code", Value: int32(w.Err.Code)},
				{Key: "errmsg", Value: w.Err.Message},
			})
		}
		reply = append(reply, bson.E{Key: "writeErrors", Value: arr})
	}
	return append(reply, bson.E{Key: "ok", Value: float64(1)}), nil
}

// insertDocuments gathers the documents to insert: the OP_MSG `documents` document-sequence plus any
// inline `documents` array in the body.
func insertDocuments(req *wire.Request) ([]bson.Raw, error) {
	docs := append([]bson.Raw(nil), req.Sequences["documents"]...)
	rv, err := req.Body.LookupErr("documents")
	if err != nil {
		return docs, nil // none inline; the sequence (if any) is it
	}
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'insert.documents' is the wrong type, expected array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.Internal("malformed documents array")
	}
	for _, e := range elems {
		doc, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "each element of 'documents' must be an object")
		}
		docs = append(docs, bson.Raw(doc))
	}
	return docs, nil
}
