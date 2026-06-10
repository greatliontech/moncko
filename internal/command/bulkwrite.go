package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/pipeline"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// bulkWrite implements the MongoDB 8.0 unified write command: a single `ops` array of insert/update/
// delete operations against the namespaces named in `nsInfo`, executed ordered (the default — stop at the
// first failure) or unordered, replying a CURSOR of per-operation result items plus the
// nInserted/nMatched/nModified/nUpserted/nDeleted/nErrors summary counts. It delegates each operation to
// the existing insert/update/delete appliers (store.Insert / applyUpdate / applyDelete), so the per-op
// semantics — and moncko's feature boundaries — are exactly those of the standalone write commands; the
// new work is the unified envelope, the per-op reply items, and the cursor reply shape (mongod's
// bulk_write.cpp / bulk_write.idl). It is a strict command (its top-level field set is declared in the
// spine, so an unknown field loud-fails like the oracle's IDLUnknownField); the unsupported options (let)
// loud-fail here, and the per-op structure/feature validation is the command's own (parseBulkOps), done
// before any operation executes (mongod parses the whole batch first).
func (d *Dispatcher) bulkWrite(req *wire.Request) (bson.D, error) {
	if err := rejectUnsupportedCommandOptions(req.Body, "bulkWrite"); err != nil {
		return nil, err
	}
	namespaces, err := bulkNamespaces(req)
	if err != nil {
		return nil, err
	}
	ops, err := requestDocumentList(req, "bulkWrite", "ops")
	if err != nil {
		return nil, err
	}
	// mongod (bulk_write_common.cpp validateRequest) requires 1..kMaxWriteBatchSize operations.
	if n := len(ops); n == 0 || n > maxWriteBatchSize {
		return nil, mongoerr.Newf(mongoerr.CodeInvalidLength, "Write batch sizes must be between 1 and %d. Got %d operations", maxWriteBatchSize, n)
	}
	parsed, err := parseBulkOps(ops, namespaces)
	if err != nil {
		return nil, err
	}
	ordered := boolDefault(req.Body, "ordered", true)
	errorsOnly := boolDefault(req.Body, "errorsOnly", false)

	var items []bson.Raw
	var c bulkCounts
	for i, op := range parsed {
		item, failed, ierr := d.runBulkOp(i, op, &c)
		if ierr != nil {
			return nil, ierr
		}
		if failed {
			c.nErrors++
		}
		if !errorsOnly || failed {
			raw, merr := bson.Marshal(item)
			if merr != nil {
				return nil, mongoerr.Internal("marshal bulkWrite reply item: " + merr.Error())
			}
			items = append(items, bson.Raw(raw))
		}
		if failed && ordered {
			break
		}
	}
	return d.bulkReply(req, items, c), nil
}

const bulkWriteNS = "admin.$cmd.bulkWrite" // mongod NamespaceString::makeBulkWriteNSS

type bulkCounts struct {
	nErrors, nInserted, nMatched, nModified, nUpserted, nDeleted int
}

type bulkOpKind int

const (
	bulkInsert bulkOpKind = iota
	bulkUpdate
	bulkDelete
)

// bulkOp is one parsed operation: its kind, its target namespace (resolved from the nsInfo index), and
// the per-kind applier input (an insert document, or a reused updateStmt / deleteStmt).
type bulkOp struct {
	kind     bulkOpKind
	ns       string
	document bson.Raw
	update   updateStmt
	del      deleteStmt
}

// bulkNamespaces resolves the `nsInfo` array to the list of "db.coll" namespaces ops index into.
func bulkNamespaces(req *wire.Request) ([]string, error) {
	entries, err := requestDocumentList(req, "bulkWrite", "nsInfo")
	if err != nil {
		return nil, err
	}
	namespaces := make([]string, 0, len(entries))
	for _, e := range entries {
		ns, ok := e.Lookup("ns").StringValueOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'bulkWrite.nsInfo.ns' is the wrong type or missing, expected string")
		}
		namespaces = append(namespaces, ns)
	}
	return namespaces, nil
}

// parseBulkOps validates and types every operation before any executes (mongod parses the whole batch
// first, so a malformed/unsupported op fails the command, not a single statement). The operation kind is
// the discriminator field that is present (insert/update/delete, mongod's variant discrimination), whose
// value is the nsInfo index.
func parseBulkOps(ops []bson.Raw, namespaces []string) ([]bulkOp, error) {
	parsed := make([]bulkOp, 0, len(ops))
	for _, op := range ops {
		kind, idxRV, ok := bulkOpDiscriminator(op)
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeFailedToParse, "BSON field 'bulkWrite.ops' entry must be an insert, update, or delete operation")
		}
		if !idxRV.IsNumber() {
			return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field 'bulkWrite.ops.%s' must be a numeric namespace index", kind)
		}
		nsIdx := safeNumberLong(idxRV)
		if nsIdx < 0 || nsIdx >= int64(len(namespaces)) {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "BSON field 'bulkWrite.ops.%s' references namespace index %d, out of range", kind, nsIdx)
		}
		ns := namespaces[nsIdx]
		var (
			bop  bulkOp
			perr error
		)
		switch kind {
		case "insert":
			bop, perr = parseBulkInsertOp(op, ns)
		case "update":
			bop, perr = parseBulkUpdateOp(op, ns)
		default: // "delete"
			bop, perr = parseBulkDeleteOp(op, ns)
		}
		if perr != nil {
			return nil, perr
		}
		parsed = append(parsed, bop)
	}
	return parsed, nil
}

// bulkOpDiscriminator returns the operation kind and its nsInfo-index value — the insert/update/delete
// field that is present, tried in that order (mongod's variant discrimination is by the discriminator
// field, not field position).
func bulkOpDiscriminator(op bson.Raw) (kind string, idx bson.RawValue, ok bool) {
	for _, k := range []string{"insert", "update", "delete"} {
		if rv, err := op.LookupErr(k); err == nil {
			return k, rv, true
		}
	}
	return "", bson.RawValue{}, false
}

var bulkInsertFields = newFieldSet("insert", "document")

func parseBulkInsertOp(op bson.Raw, ns string) (bulkOp, error) {
	if err := validateNestedFields(op, "bulkWrite.ops", bulkInsertFields); err != nil {
		return bulkOp{}, err
	}
	doc, ok := op.Lookup("document").DocumentOK()
	if !ok {
		return bulkOp{}, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'bulkWrite.ops.document' is the wrong type or missing, expected object")
	}
	return bulkOp{kind: bulkInsert, ns: ns, document: bson.Raw(doc)}, nil
}

var bulkUpdateFields = newFieldSet(
	"update", "filter", "updateMods", "multi", "upsert", "arrayFilters", "hint", "sort", "collation",
	"constants", "upsertSupplied", "sampleId", "$_allowShardKeyUpdatesWithoutFullShardKeyInQuery",
)

func parseBulkUpdateOp(op bson.Raw, ns string) (bulkOp, error) {
	if err := validateNestedFields(op, "bulkWrite.ops", bulkUpdateFields); err != nil {
		return bulkOp{}, err
	}
	multi := boolFromRaw(op.Lookup("multi"))
	if present(op, "sort") {
		if multi {
			return bulkOp{}, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify sort with multi=true")
		}
		return bulkOp{}, mongoerr.Unimplemented("bulkWrite.ops.update.sort")
	}
	// Options moncko implements nowhere (the standalone update command rejects these too) — loud-115 the
	// command, the moncko-wide boundary, rather than silently ignoring a result-affecting option.
	for _, opt := range []string{"collation", "constants", "upsertSupplied", "$_allowShardKeyUpdatesWithoutFullShardKeyInQuery"} {
		if present(op, opt) {
			return bulkOp{}, mongoerr.Unimplemented("bulkWrite.ops.update." + opt)
		}
	}
	filter, ok := op.Lookup("filter").DocumentOK()
	if !ok {
		return bulkOp{}, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'bulkWrite.ops.filter' is the wrong type or missing, expected object")
	}
	st := updateStmt{
		q:            bson.Raw(filter),
		u:            op.Lookup("updateMods"),
		multi:        multi,
		upsert:       boolFromRaw(op.Lookup("upsert")),
		arrayFilters: rawArray(op.Lookup("arrayFilters")),
		hint:         op.Lookup("hint"),
	}
	// Pipeline-update lite parse (mongod's LiteParsedPipeline at command parse): an unknown stage name in
	// the update pipeline fails the whole command before any operation executes, as the standalone update does.
	if err := pipeline.LiteParseUpdate(st.u); err != nil {
		return bulkOp{}, err
	}
	return bulkOp{kind: bulkUpdate, ns: ns, update: st}, nil
}

var bulkDeleteFields = newFieldSet("delete", "filter", "multi", "hint", "collation", "sampleId")

func parseBulkDeleteOp(op bson.Raw, ns string) (bulkOp, error) {
	if err := validateNestedFields(op, "bulkWrite.ops", bulkDeleteFields); err != nil {
		return bulkOp{}, err
	}
	if present(op, "collation") {
		return bulkOp{}, mongoerr.Unimplemented("bulkWrite.ops.delete.collation")
	}
	filter, ok := op.Lookup("filter").DocumentOK()
	if !ok {
		return bulkOp{}, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'bulkWrite.ops.filter' is the wrong type or missing, expected object")
	}
	// A delete op's `multi` is the boolean form of the standalone command's limit: multi=true deletes
	// every match (deleteAll), multi=false (the default) deletes the first.
	return bulkOp{kind: bulkDelete, ns: ns, del: deleteStmt{
		q:         bson.Raw(filter),
		deleteAll: boolFromRaw(op.Lookup("multi")),
		hint:      op.Lookup("hint"),
	}}, nil
}

// runBulkOp executes one operation via its applier, returning the reply item, whether it failed (a per-op
// write error → an error item + nErrors), and a Go error only for an internal failure (reply encoding).
func (d *Dispatcher) runBulkOp(idx int, op bulkOp, c *bulkCounts) (bson.D, bool, error) {
	switch op.kind {
	case bulkInsert:
		n, werrs := d.store.Insert(op.ns, []bson.Raw{op.document}, true)
		if len(werrs) > 0 {
			return bulkErrorItem(idx, werrs[0].Err, nil), true, nil
		}
		c.nInserted += n
		return bulkResultItem(idx, n, nil, nil), false, nil
	case bulkUpdate:
		res, werr := d.applyUpdate(op.ns, op.update)
		if werr != nil {
			// An update op's reply item carries nModified (0 here) even on failure, unlike insert/delete
			// (mongod's BulkWriteReplyItem for an update op).
			zero := 0
			return bulkErrorItem(idx, werr, &zero), true, nil
		}
		nMod := res.Modified
		c.nModified += res.Modified
		if res.UpsertedID != nil {
			idrv, err := encodeValue(res.UpsertedID)
			if err != nil {
				return nil, false, err
			}
			c.nUpserted++
			return bulkResultItem(idx, 1, &nMod, &idrv), false, nil // an upsert reports n=1
		}
		c.nMatched += res.Matched
		return bulkResultItem(idx, res.Matched, &nMod, nil), false, nil
	default: // bulkDelete
		removed, werr := d.applyDelete(op.ns, op.del)
		if werr != nil {
			return bulkErrorItem(idx, werr, nil), true, nil
		}
		c.nDeleted += removed
		return bulkResultItem(idx, removed, nil, nil), false, nil
	}
}

// bulkResultItem builds a success reply item {ok, idx, n, [nModified], [upserted]} in mongod's field
// order (BulkWriteReplyItem::serialize). nModified is set only for updates; upserted only for an upsert.
func bulkResultItem(idx, n int, nModified *int, upsertedID *bson.RawValue) bson.D {
	item := bson.D{
		{Key: "ok", Value: float64(1)},
		{Key: "idx", Value: int32(idx)},
		{Key: "n", Value: int32(n)},
	}
	if nModified != nil {
		item = append(item, bson.E{Key: "nModified", Value: int32(*nModified)})
	}
	if upsertedID != nil {
		item = append(item, bson.E{Key: "upserted", Value: bson.D{{Key: "_id", Value: *upsertedID}}})
	}
	return item
}

// bulkErrorItem builds a failed reply item {ok:0, idx, code, errmsg, n:0, [nModified]} in mongod's field
// order. nModified is set (to 0) only for a failed update op, which carries it like a successful one.
func bulkErrorItem(idx int, err *mongoerr.CommandError, nModified *int) bson.D {
	item := bson.D{
		{Key: "ok", Value: float64(0)},
		{Key: "idx", Value: int32(idx)},
		{Key: "code", Value: int32(err.Code)},
		{Key: "errmsg", Value: err.Message},
		{Key: "n", Value: int32(0)},
	}
	if nModified != nil {
		item = append(item, bson.E{Key: "nModified", Value: int32(*nModified)})
	}
	return item
}

// bulkReply assembles the cursor reply: {cursor: {id, firstBatch, ns}, nErrors, nInserted, nMatched,
// nModified, nUpserted, nDeleted, ok} (mongod's BulkWriteCommandReply field order). When more items
// remain than the cursor batchSize, the overflow is registered as a live cursor (served by getMore).
func (d *Dispatcher) bulkReply(req *wire.Request, items []bson.Raw, c bulkCounts) bson.D {
	batchSize := int64(len(items))
	if cur := subDoc(req.Body, "cursor"); cur != nil {
		if bs, ok, err := nonNegativeSafeInt64Arg(cur, "batchSize"); err == nil && ok {
			batchSize = bs
		}
	}
	first, rest := splitBatch(items, batchSize)
	id := int64(0)
	if len(rest) > 0 {
		id = d.cursors.register(bulkWriteNS, rest)
	}
	batch := bson.A{}
	for _, r := range first {
		batch = append(batch, r)
	}
	return bson.D{
		{Key: "cursor", Value: bson.D{
			{Key: "id", Value: id},
			{Key: "firstBatch", Value: batch},
			{Key: "ns", Value: bulkWriteNS},
		}},
		{Key: "nErrors", Value: int32(c.nErrors)},
		{Key: "nInserted", Value: int32(c.nInserted)},
		{Key: "nMatched", Value: int32(c.nMatched)},
		{Key: "nModified", Value: int32(c.nModified)},
		{Key: "nUpserted", Value: int32(c.nUpserted)},
		{Key: "nDeleted", Value: int32(c.nDeleted)},
		{Key: "ok", Value: float64(1)},
	}
}
