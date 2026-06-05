package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/pipeline"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// aggregate runs an aggregation pipeline over a collection and returns the first cursor batch. Command
// owns the wire envelope, options, namespace, hint validation, cursor batching, and reply shape; the
// pipeline package owns stage parse/validation/execution.
func (d *Dispatcher) aggregate(req *wire.Request) (bson.D, error) {
	cmdVal := req.Body.Lookup(req.Command)
	collName, isStr := cmdVal.StringValueOK()
	collectionless := !isStr && pipeline.IsCollectionlessAggregate(cmdVal) // {aggregate: 1} — a collectionless source pipeline
	if !isStr && !collectionless {
		return nil, mongoerr.Unimplemented("aggregate with a non-string, non-1 target")
	}
	for _, opt := range []string{"collation", "explain"} {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("aggregate option " + opt)
		}
	}
	db := strVal(req.Body, "$db")
	pipelineRV := req.Body.Lookup("pipeline")
	pipe, err := pipeline.Parse(pipeline.Context{Store: d.store, DB: db}, pipelineRV)
	if err != nil {
		return nil, err
	}
	if err := pipe.Optimize(); err != nil {
		return nil, err
	}
	if ce := pipeline.ValidateCollectionlessAggregate(collectionless, pipelineRV); ce != nil {
		return nil, ce
	}
	var ns string
	var rawDocs []bson.Raw
	if collectionless {
		ns = db + ".$cmd.aggregate" // collectionless aggregate cursor namespace; the source stage generates the input
	} else {
		ns = db + "." + collName
		if ce := d.validateHint(ns, req.Body.Lookup("hint")); ce != nil {
			return nil, ce
		}
		rawDocs = d.store.Find(ns)
	}
	rawOut, err := pipe.RunRaw(rawDocs)
	if err != nil {
		return nil, err
	}
	limit, err := batchLimit(req.Body)
	if err != nil {
		return nil, err
	}
	first, rest := splitBatch(rawOut, limit)
	id := int64(0)
	if len(rest) > 0 {
		id = d.cursors.register(ns, rest)
	}
	return cursorReply("firstBatch", id, ns, first), nil
}
