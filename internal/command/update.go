package command

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/pipeline"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/update"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// update applies each statement's update to the documents its filter matches and replies
// {n, nModified, upserted?, writeErrors?, ok}. n counts matched documents plus upserted inserts;
// nModified counts documents whose stored value actually changed (mongod's update command).
func (d *Dispatcher) update(req *wire.Request) (bson.D, error) {
	if err := rejectUnsupportedCommandOptions(req.Body, "update"); err != nil {
		return nil, err
	}
	ns := nsOf(req.Body, "update")
	stmts, err := updateStatements(req)
	if err != nil {
		return nil, err
	}
	// Pipeline-update lite parse (mongod's LiteParsedPipeline at command parse): an unrecognized stage
	// name in any pipeline `u` fails the whole command (UnknownStage) before any statement executes. The
	// allow-check (a known-but-disallowed stage) is a per-statement writeError, raised in applyUpdate.
	for _, st := range stmts {
		if err := pipeline.LiteParseUpdate(st.u); err != nil {
			return nil, err
		}
	}
	ordered := boolDefault(req.Body, "ordered", true)
	n, nModified := 0, 0
	var werrs, upserted bson.A
	for i, st := range stmts {
		res, werr := d.applyUpdate(ns, st)
		if werr != nil {
			werrs = appendWriteError(werrs, i, werr)
			if ordered {
				break
			}
			continue
		}
		n += res.Matched
		nModified += res.Modified
		if res.UpsertedID != nil {
			n++ // the upsert-inserted document counts toward n
			idrv, err := encodeValue(res.UpsertedID)
			if err != nil {
				return nil, err
			}
			upserted = append(upserted, upsertedDoc(i, idrv))
		}
	}
	return updateWriteReply(n, nModified, upserted, werrs), nil
}

type updateStmt struct {
	q            bson.Raw
	u            bson.RawValue
	multi        bool
	upsert       bool
	arrayFilters []bson.Raw    // the statement's arrayFilters (drive the $[<id>] form); nil when absent
	hint         bson.RawValue // per-statement index hint; validated then ignored (a zero value = absent)
}

var updateStatementFields = newFieldSet(
	"q", "u", "c", "sort", "arrayFilters", "hint", "multi", "upsert", "upsertSupplied", "collation",
	"sampleId", "$_allowShardKeyUpdatesWithoutFullShardKeyInQuery",
)

// updateStatements gathers and parses the `updates` statements.
func updateStatements(req *wire.Request) ([]updateStmt, error) {
	raws, err := requestDocumentList(req, "update", "updates")
	if err != nil {
		return nil, err
	}
	stmts := make([]updateStmt, 0, len(raws))
	for _, raw := range raws {
		if err := validateNestedFields(raw, "update.updates", updateStatementFields); err != nil {
			return nil, err
		}
		multi := boolFromRaw(raw.Lookup("multi"))
		if present(raw, "sort") {
			if multi {
				return nil, mongoerr.New(mongoerr.CodeFailedToParse, "Cannot specify sort with multi=true")
			}
			return nil, mongoerr.Unimplemented("updates[].sort")
		}
		for _, opt := range []string{"c", "collation", "upsertSupplied", "$_allowShardKeyUpdatesWithoutFullShardKeyInQuery"} {
			if present(raw, opt) {
				return nil, mongoerr.Unimplemented("updates[]." + opt)
			}
		}
		qDoc, ok := raw.Lookup("q").DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "BSON field 'update.updates.q' is the wrong type, expected object")
		}
		stmts = append(stmts, updateStmt{
			q:            bson.Raw(qDoc),
			u:            raw.Lookup("u"),
			multi:        multi,
			upsert:       boolFromRaw(raw.Lookup("upsert")),
			arrayFilters: rawArray(raw.Lookup("arrayFilters")),
			hint:         raw.Lookup("hint"),
		})
	}
	return stmts, nil
}

// applyUpdate compiles a statement's filter and update and applies it via the store. A malformed
// filter or update is a per-statement write error (compiled at execution).
func (d *Dispatcher) applyUpdate(ns string, st updateStmt) (store.UpdateResult, *mongoerr.CommandError) {
	// The update spec is validated before the filter (mongod parses the write op before the query), so
	// a replacement+multi error (9) outranks a malformed-filter error (2) on the same statement. The
	// array filters are compiled first, as the update parse validates each $[<id>] against them.
	filters, err := update.ParseArrayFilters(st.arrayFilters)
	if err != nil {
		return store.UpdateResult{}, toCommandError(err)
	}
	db, _, _ := strings.Cut(ns, ".")
	buildPipeline := func(spec bson.RawValue) (update.PipelineApplier, error) {
		return pipeline.ParseUpdate(pipeline.Context{Store: d.store, DB: db}, spec, nil)
	}
	upd, err := update.Parse(st.u, filters, buildPipeline)
	if err != nil {
		return store.UpdateResult{}, toCommandError(err)
	}
	if st.multi && upd.IsReplacement() {
		return store.UpdateResult{}, mongoerr.New(mongoerr.CodeFailedToParse,
			"multi update is not supported for replacement-style update")
	}
	m, err := query.Parse(st.q)
	if err != nil {
		return store.UpdateResult{}, toCommandError(err)
	}
	if ce := d.validateHint(ns, st.hint); ce != nil {
		return store.UpdateResult{}, ce // a hint to no existing index is a per-statement BadValue write error
	}
	pred := func(raw bson.Raw) (bool, error) {
		doc, derr := value.FromRaw(raw)
		if derr != nil {
			return false, mongoerr.Internal("decode stored document: " + derr.Error())
		}
		return m.Matches(doc, nil)
	}
	apply := func(doc *value.Document) (bool, error) {
		matchedField, perr := positionalField(upd, m, doc)
		if perr != nil {
			return false, perr
		}
		return upd.Apply(doc, false, matchedField) // returns the authoritative "modified" flag (per-operator semantics)
	}
	mkInsert := func() (bson.Raw, error) {
		// An upsert insert has no matched document, so a positional $ cannot resolve (matchedField "")
		// — Apply turns that into the "positional operator did not find the match" error, as mongod does.
		seed := equalitySeed(st.q)
		if _, e := upd.Apply(seed, true, ""); e != nil {
			return nil, e
		}
		return seed.ToRaw()
	}
	// A NON-EMPTY replacement-style update follows mongod's binaryEqual(original, replacement) noop rule,
	// so the store needs the raw replacement document. An empty replacement ({}) and operator updates
	// pass nil and use the byte-compare (final vs original) rule, matching mongod's observed nModified.
	var replacementRaw bson.Raw
	if upd.IsReplacement() {
		if rep, ok := st.u.DocumentOK(); ok {
			if elems, _ := bson.Raw(rep).Elements(); len(elems) > 0 {
				replacementRaw = bson.Raw(rep)
			}
		}
	}
	return d.store.Update(ns, pred, apply, st.multi, st.upsert, mkInsert, replacementRaw)
}

// positionalField resolves the array index a positional $ in upd refers to, by re-running the filter m
// over the matched document and reading the recorded match offset (MongoDB 8.0 re-matches with
// requestElemMatchKey). It returns "" for a non-positional update or when the match
// did not bind to an array element — Apply turns the latter into the positional-no-match error.
func positionalField(upd update.Update, m query.MatchExpr, doc *value.Document) (string, error) {
	if !upd.IsPositional() {
		return "", nil
	}
	key, _, err := query.FirstArrayMatch(m, doc)
	return key, err
}

// equalitySeed builds the document an upsert insert starts from: the filter's top-level equality
// fields ({field: <non-operator value>}). Operator clauses and $-prefixed/ dotted keys are skipped
// (the common upsert case; richer seeding lands with the array operators).
func equalitySeed(filter bson.Raw) *value.Document {
	d := value.NewDocument()
	seedEqualities(filter, d)
	return d
}

// seedEqualities walks a query and adds each equality — field == value, including the {field:{$eq:v}} form
// — to the upsert-insert seed by full dotted path, recursing into $and. This mirrors MongoDB 8.0's upsert
// seeding (it builds the new document from every equality the query pins). $or/$nor/$expr and inequality
// operators ($gt, $in, …) pin no single value and contribute nothing.
func seedEqualities(filter bson.Raw, d *value.Document) {
	if filter == nil {
		return
	}
	elems, err := filter.Elements()
	if err != nil {
		return
	}
	for _, e := range elems {
		k := e.Key()
		if k == "$and" {
			arr, ok := e.Value().ArrayOK()
			if !ok {
				continue
			}
			vals, _ := bson.Raw(arr).Values()
			for _, cv := range vals {
				if sub, ok := cv.DocumentOK(); ok {
					seedEqualities(bson.Raw(sub), d)
				}
			}
			continue
		}
		if strings.HasPrefix(k, "$") {
			continue // $or/$nor/$expr/… pin no single equality
		}
		if v, ok := equalityValue(e.Value()); ok {
			setDottedSeed(d, k, v)
		}
	}
}

// equalityValue returns the value a predicate's right-hand side pins its path to: a bare value is itself; a
// {$eq: v} document unwraps to v; any other operator document (e.g. {$gt: …}) is not an equality.
func equalityValue(rv bson.RawValue) (value.Value, bool) {
	if rv.Type == bson.TypeEmbeddedDocument && isOperatorDoc(rv) {
		doc, _ := rv.DocumentOK()
		elems, _ := bson.Raw(doc).Elements()
		if len(elems) == 1 && elems[0].Key() == "$eq" {
			if v, err := value.Decode(elems[0].Value()); err == nil {
				return v, true
			}
		}
		return nil, false
	}
	v, err := value.Decode(rv)
	return v, err == nil
}

// setDottedSeed sets a possibly-dotted path in the seed document, creating intermediate sub-documents.
func setDottedSeed(d *value.Document, path string, v value.Value) {
	parts := strings.Split(path, ".")
	cur := d
	for _, p := range parts[:len(parts)-1] {
		existing, ok := cur.Get(p)
		sub, isDoc := existing.(*value.Document)
		if !ok || !isDoc {
			sub = value.NewDocument()
			cur.Set(p, sub)
		}
		cur = sub
	}
	cur.Set(parts[len(parts)-1], v)
}

// isOperatorDoc reports whether rv is a document whose first field is a $-operator.
func isOperatorDoc(rv bson.RawValue) bool {
	doc, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	elems, _ := bson.Raw(doc).Elements()
	return len(elems) > 0 && strings.HasPrefix(elems[0].Key(), "$")
}

// boolFromRaw reads a bool-ish flag (bool/number); absent or other → false.
func boolFromRaw(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeBoolean:
		return rv.Boolean()
	case bson.TypeInt32:
		return rv.Int32() != 0
	case bson.TypeInt64:
		return rv.Int64() != 0
	case bson.TypeDouble:
		return rv.Double() != 0
	default:
		return false
	}
}

// encodeValue renders a value.Value as a bson.RawValue (via the value codec) for inclusion in a reply.
func encodeValue(v value.Value) (bson.RawValue, error) {
	d := value.NewDocument()
	d.Set("x", v)
	raw, err := d.ToRaw()
	if err != nil {
		return bson.RawValue{}, mongoerr.Internal("encode value: " + err.Error())
	}
	return raw.Lookup("x"), nil
}
