package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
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

// drop removes a collection. An existing collection replies {nIndexesWas, ns, ok} where nIndexesWas
// counts the implicit _id index plus any secondary indexes; dropping a nonexistent collection is a
// no-op success {ok}, as mongod's drop is.
func (d *Dispatcher) drop(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "drop")
	if nIndexesWas, existed := d.store.DropCollection(ns); existed {
		return bson.D{
			{Key: "nIndexesWas", Value: int32(nIndexesWas)},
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
	// A rename to the same namespace is rejected at the command layer with IllegalOperation, BEFORE any
	// source-existence check (rename_collection_cmd.cpp typedRun: uassert "Can't rename a collection to
	// itself" precedes the catalog lookup) — so from==to fails 20 even when the source does not exist.
	if from == to {
		return nil, mongoerr.New(mongoerr.CodeIllegalOperation, "Can't rename a collection to itself")
	}
	if err := d.store.RenameCollection(from, to, boolDefault(req.Body, "dropTarget", false)); err != nil {
		return nil, err
	}
	return bson.D{{Key: "ok", Value: float64(1)}}, nil
}

// listCollections replies with the cursor of collection metadata for the database. The optional
// filter is a match expression over the per-collection info documents; nameOnly trims each entry to
// {name, type}. The cursor is exhausted in one batch (id 0). info.uuid is moncko's deterministic
// per-collection UUID (a server-generated value, not byte-reproducible across servers).
func (d *Dispatcher) listCollections(req *wire.Request) (bson.D, error) {
	db := strVal(req.Body, "$db")
	nameOnly := boolDefault(req.Body, "nameOnly", false)
	matcher, err := query.Parse(subDoc(req.Body, "filter"))
	if err != nil {
		return nil, err
	}
	batch := bson.A{}
	for _, ci := range d.store.ListCollections(db) {
		full := collectionInfoDoc(ci)
		ok, err := matchEntry(matcher, full)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if nameOnly {
			batch = append(batch, bson.D{{Key: "name", Value: ci.Name}, {Key: "type", Value: "collection"}})
		} else {
			batch = append(batch, full)
		}
	}
	return cursorBatchReply("firstBatch", db+".$cmd.listCollections", batch), nil
}

// collectionInfoDoc is one collection's full listCollections entry.
func collectionInfoDoc(ci store.CollInfo) bson.D {
	return bson.D{
		{Key: "name", Value: ci.Name},
		{Key: "type", Value: "collection"},
		{Key: "options", Value: bson.D{}},
		{Key: "info", Value: bson.D{
			{Key: "readOnly", Value: false},
			{Key: "uuid", Value: bson.Binary{Subtype: ci.UUID.Subtype, Data: ci.UUID.Data}},
		}},
		{Key: "idIndex", Value: bson.D{
			{Key: "v", Value: int32(2)},
			{Key: "key", Value: bson.D{{Key: "_id", Value: int32(1)}}},
			{Key: "name", Value: "_id_"},
		}},
	}
}

// listDatabases replies with the databases that hold data — including the pre-created system databases
// (admin/config/local), so the name set matches mongod's. sizeOnDisk and empty are environment state
// moncko does not model (it reports 0/false); the differential compares the database name set.
// nameOnly trims each entry to {name}.
func (d *Dispatcher) listDatabases(req *wire.Request) (bson.D, error) {
	nameOnly := boolDefault(req.Body, "nameOnly", false)
	matcher, err := query.Parse(subDoc(req.Body, "filter"))
	if err != nil {
		return nil, err
	}
	dbs := bson.A{}
	for _, name := range d.store.ListDatabases() {
		entry := bson.D{{Key: "name", Value: name}, {Key: "sizeOnDisk", Value: int64(0)}, {Key: "empty", Value: false}}
		ok, err := matchEntry(matcher, entry)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if nameOnly {
			dbs = append(dbs, bson.D{{Key: "name", Value: name}})
		} else {
			dbs = append(dbs, entry)
		}
	}
	reply := bson.D{{Key: "databases", Value: dbs}}
	if !nameOnly {
		reply = append(reply, bson.E{Key: "totalSize", Value: int64(0)})
	}
	return append(reply, bson.E{Key: "ok", Value: float64(1)}), nil
}

// matchEntry reports whether the constructed metadata document satisfies the filter matcher.
func matchEntry(m query.MatchExpr, entry bson.D) (bool, error) {
	raw, err := bson.Marshal(entry)
	if err != nil {
		return false, mongoerr.Internal("marshal listing entry: " + err.Error())
	}
	doc, err := value.FromRaw(raw)
	if err != nil {
		return false, mongoerr.Internal("decode listing entry: " + err.Error())
	}
	return m.Matches(doc, nil)
}

// cursorBatchReply builds a single-batch (exhausted, id 0) cursor reply over computed documents.
func cursorBatchReply(batchField, ns string, batch bson.A) bson.D {
	return bson.D{
		{Key: "cursor", Value: bson.D{
			{Key: batchField, Value: batch},
			{Key: "id", Value: int64(0)},
			{Key: "ns", Value: ns},
		}},
		{Key: "ok", Value: float64(1)},
	}
}
