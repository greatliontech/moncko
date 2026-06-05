package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// requestDocumentList gathers a write command's OP_MSG document sequence plus any inline body array,
// preserving the sequence-first order the handlers used before statement parsing.
func requestDocumentList(req *wire.Request, commandField, arrayField string) ([]bson.Raw, error) {
	docs := append([]bson.Raw(nil), req.Sequences[arrayField]...)
	rv, err := req.Body.LookupErr(arrayField)
	if err != nil {
		return docs, nil
	}
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field '"+commandField+"."+arrayField+"' is the wrong type, expected array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.Internal("malformed " + arrayField + " array")
	}
	for _, e := range elems {
		doc, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "each element of '"+arrayField+"' must be an object")
		}
		docs = append(docs, bson.Raw(doc))
	}
	return docs, nil
}
