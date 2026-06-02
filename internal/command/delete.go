package command

import (
	"errors"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// delete removes the documents matched by each statement in the command's `deletes` array and replies
// {n, writeErrors?, ok}; n is the total removed. Each statement is {q: <filter>, limit: 0|1}, where
// limit 0 deletes every match and 1 deletes the first in natural order (mongod's delete command).
// Statements arrive as the OP_MSG `deletes` document sequence and/or inline in the body.
func (d *Dispatcher) delete(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "delete")
	stmts, err := deleteStatements(req)
	if err != nil {
		return nil, err
	}
	ordered := boolDefault(req.Body, "ordered", true)
	n := 0
	var werrs bson.A
	for i, stmt := range stmts {
		removed, werr := d.applyDelete(ns, stmt)
		n += removed
		if werr != nil {
			werrs = append(werrs, bson.D{
				{Key: "index", Value: int32(i)},
				{Key: "code", Value: int32(werr.Code)},
				{Key: "errmsg", Value: werr.Message},
			})
			if ordered {
				break
			}
		}
	}
	reply := bson.D{{Key: "n", Value: int32(n)}}
	if len(werrs) > 0 {
		reply = append(reply, bson.E{Key: "writeErrors", Value: werrs})
	}
	return append(reply, bson.E{Key: "ok", Value: float64(1)}), nil
}

// deleteStmt is one parsed delete: its filter and whether to delete every match (limit 0) or just the
// first (limit 1).
type deleteStmt struct {
	q         bson.Raw
	deleteAll bool
	hint      bson.RawValue // per-statement index hint; validated then ignored (a zero value = absent)
}

// deleteStatements gathers and validates the `deletes` statements (document sequence + inline array).
// The limit field is validated here — a command-level FailedToParse, as mongod's IDL parse does;
// filter compilation is deferred to execution, so a malformed filter is a per-statement write error.
func deleteStatements(req *wire.Request) ([]deleteStmt, error) {
	raws := append([]bson.Raw(nil), req.Sequences["deletes"]...)
	if rv, err := req.Body.LookupErr("deletes"); err == nil {
		arr, ok := rv.ArrayOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'delete.deletes' is the wrong type, expected array")
		}
		elems, err := bson.Raw(arr).Elements()
		if err != nil {
			return nil, mongoerr.Internal("malformed deletes array")
		}
		for _, e := range elems {
			doc, ok := e.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "each element of 'deletes' must be an object")
			}
			raws = append(raws, bson.Raw(doc))
		}
	}
	stmts := make([]deleteStmt, 0, len(raws))
	for _, raw := range raws {
		if !present(raw, "q") {
			return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'delete.deletes.q' is missing but a required field")
		}
		qDoc, ok := raw.Lookup("q").DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'delete.deletes.q' is the wrong type, expected object")
		}
		deleteAll, err := deleteLimit(raw.Lookup("limit"))
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, deleteStmt{q: bson.Raw(qDoc), deleteAll: deleteAll, hint: raw.Lookup("hint")})
	}
	return stmts, nil
}

// deleteLimit reads a delete statement's limit, which mongod requires to be exactly 0 or 1
// (write_ops.cpp readMultiDeleteProperty): 0 → delete all (returns true), 1 → delete one. Anything
// else is FailedToParse; a missing/non-numeric limit is the IDL missing-required-field error.
func deleteLimit(rv bson.RawValue) (bool, error) {
	var n float64
	switch rv.Type {
	case bson.TypeInt32:
		n = float64(rv.Int32())
	case bson.TypeInt64:
		n = float64(rv.Int64())
	case bson.TypeDouble:
		n = rv.Double()
	default:
		return false, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'delete.deletes.limit' is missing but a required field")
	}
	if n != 0 && n != 1 {
		return false, mongoerr.Newf(mongoerr.CodeFailedToParse, "The limit field in delete objects must be 0 or 1. Got %v", n)
	}
	return n == 0, nil
}

// applyDelete compiles a statement's filter and removes the matching documents. A filter that fails to
// compile (or errors during evaluation) is a per-statement write error — mongod compiles and runs the
// query at execution time.
func (d *Dispatcher) applyDelete(ns string, stmt deleteStmt) (int, *mongoerr.CommandError) {
	m, err := query.Parse(stmt.q)
	if err != nil {
		return 0, toCommandError(err)
	}
	if ce := d.validateHint(ns, stmt.hint); ce != nil {
		return 0, ce // a hint to no existing index is a per-statement BadValue write error
	}
	pred := func(raw bson.Raw) (bool, error) {
		doc, derr := value.FromRaw(raw)
		if derr != nil {
			return false, mongoerr.Internal("decode stored document: " + derr.Error())
		}
		return m.Matches(doc, nil)
	}
	removed, perr := d.store.Delete(ns, pred, stmt.deleteAll)
	if perr != nil {
		return removed, toCommandError(perr)
	}
	return removed, nil
}

// toCommandError coerces an error to a *mongoerr.CommandError, wrapping anything unexpected as
// Internal.
func toCommandError(err error) *mongoerr.CommandError {
	var ce *mongoerr.CommandError
	if errors.As(err, &ce) {
		return ce
	}
	return mongoerr.Internal(err.Error())
}
