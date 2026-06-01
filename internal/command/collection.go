package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// createOptions is the COMPLETE set of collection-defining options the create command accepts in the
// pinned oracle (mongo v8.0 src/mongo/db/commands/create.idl). moncko models none of them yet, so any
// present makes create loud-fail (unimplemented-loud) — never silently ignored, which would be a
// silent wrong result. A plain create (none present) makes an empty collection. The list is complete
// for the pinned v8.0 IDL and is re-verified when the oracle digest bumps; `note` is omitted on
// purpose (informational string, accepted-and-ignored by mongod, so ignoring it is parity).
var createOptions = []string{
	"capped", "size", "max", "validator", "validationLevel", "validationAction",
	"collation", "viewOn", "pipeline", "timeseries", "clusteredIndex", "expireAfterSeconds",
	"storageEngine", "indexOptionDefaults", "changeStreamPreAndPostImages", "autoIndexId",
	"idIndex", "temp", "flags", "encryptedFields", "recordIdsReplicated",
}

// create makes an empty collection. mongod's create is idempotent for matching options, so a plain
// create of an existing collection is a no-op success; an option moncko cannot model is loud-fail.
func (d *Dispatcher) create(req *wire.Request) (bson.D, error) {
	for _, opt := range createOptions {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("create option '" + opt + "'")
		}
	}
	d.store.CreateCollection(nsOf(req.Body, "create"))
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

// drop removes a collection. An existing collection replies {nIndexesWas, ns, ok} (nIndexesWas is 1 —
// the implicit _id index, the only index moncko has); dropping a nonexistent collection is a no-op
// success {ok}, as mongod's drop is.
func (d *Dispatcher) drop(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "drop")
	if d.store.DropCollection(ns) {
		return bson.D{
			{Key: "nIndexesWas", Value: int32(1)},
			{Key: "ns", Value: ns},
			{Key: "ok", Value: float64(1)},
		}, nil
	}
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

// dropDatabase removes a database and all its collections. Idempotent — dropping a nonexistent
// database is a no-op success {ok}, as mongod's dropDatabase is.
func (d *Dispatcher) dropDatabase(req *wire.Request) (bson.D, error) {
	d.store.DropDatabase(strVal(req.Body, "$db"))
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

// renameCollection moves a collection, possibly across databases. It is an admin command whose
// arguments are full namespaces: the renameCollection value (source) and to (target). A missing
// source is NamespaceNotFound; an existing target without dropTarget is NamespaceExists.
func (d *Dispatcher) renameCollection(req *wire.Request) (bson.D, error) {
	from := strVal(req.Body, "renameCollection")
	to := strVal(req.Body, "to")
	if err := d.store.RenameCollection(from, to, boolDefault(req.Body, "dropTarget", false)); err != nil {
		return nil, err
	}
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}
