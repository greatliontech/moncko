package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/store"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// createIndexes creates one or more secondary indexes on a collection (create_indexes_cmd.cpp). moncko
// answers every query by scanning, so a secondary index never changes results — it is metadata, and
// the parity surface is the create/list/drop replies and the listIndexes spec documents. The reply is
// {numIndexesBefore, numIndexesAfter, createdCollectionAutomatically, note?, ok}; both counts include
// the implicit _id_ index.
func (d *Dispatcher) createIndexes(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "createIndexes")
	arr, ok := req.Body.Lookup("indexes").ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "The field 'indexes' must be an array.")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed indexes array")
	}
	if len(elems) == 0 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "Must specify at least one index to create.")
	}
	specs := make([]store.IndexSpec, 0, len(elems))
	for _, e := range elems {
		sp, err := parseIndexSpec(e.Value())
		if err != nil {
			return nil, err
		}
		specs = append(specs, sp)
	}
	before, after, created, cerr := d.store.CreateIndexes(ns, specs)
	if cerr != nil {
		return nil, cerr
	}
	reply := bson.D{
		{Key: "numIndexesBefore", Value: int32(before)},
		{Key: "numIndexesAfter", Value: int32(after)},
		{Key: "createdCollectionAutomatically", Value: created},
	}
	if after == before {
		reply = append(reply, bson.E{Key: "note", Value: "all indexes already exist"})
	} else if after < before+len(specs) {
		reply = append(reply, bson.E{Key: "note", Value: "index already exists"})
	}
	reply = append(reply, bson.E{Key: "ok", Value: float64(1)})
	return reply, nil
}

// parseIndexSpec validates one index specification {key, name, v?, unique?, partialFilterExpression?}
// and normalizes it into a store.IndexSpec. key and name are required (FailedToParse, mirroring
// index_key_validate.cpp); unique is accepted because the store enforces it; partialFilterExpression
// is accepted and compiled into the store's membership predicate (compilePartialFilter); any option
// beyond those is loud-unimplemented rather than silently accepted.
func parseIndexSpec(rv bson.RawValue) (store.IndexSpec, error) {
	doc, ok := rv.DocumentOK()
	if !ok {
		return store.IndexSpec{}, mongoerr.New(mongoerr.CodeTypeMismatch, "The index specification must be an object.")
	}
	elems, _ := bson.Raw(doc).Elements()
	var keyDoc bson.Raw
	var name string
	var partialFilter bson.Raw
	haveKey, haveName, havePartial := false, false, false
	v := int32(2)
	unique := false
	for _, e := range elems {
		switch e.Key() {
		case "key":
			kd, ok := e.Value().DocumentOK()
			if !ok {
				return store.IndexSpec{}, mongoerr.New(mongoerr.CodeTypeMismatch, "The field 'key' must be an object.")
			}
			keyDoc = bson.Raw(kd)
			haveKey = true
		case "name":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return store.IndexSpec{}, mongoerr.New(mongoerr.CodeTypeMismatch, "The field 'name' must be a string.")
			}
			name = s
			haveName = true
		case "v":
			if n, ok := e.Value().Int32OK(); ok {
				v = n
			} else if n, ok := e.Value().Int64OK(); ok {
				v = int32(n)
			}
		case "unique":
			unique = trueValue(e.Value()) // index_key_validate.cpp: unique is the element's trueValue
		case "partialFilterExpression":
			pfe, ok := e.Value().DocumentOK()
			if !ok {
				return store.IndexSpec{}, mongoerr.New(mongoerr.CodeCannotCreateIndex, "'partialFilterExpression' for an index must be a document")
			}
			partialFilter = bson.Raw(pfe)
			havePartial = true
		default:
			return store.IndexSpec{}, mongoerr.Unimplemented("createIndexes option '" + e.Key() + "'")
		}
	}
	if !haveKey {
		return store.IndexSpec{}, mongoerr.New(mongoerr.CodeFailedToParse, "The 'key' field is a required property of an index specification")
	}
	if keyElems, _ := keyDoc.Elements(); len(keyElems) == 0 {
		return store.IndexSpec{}, mongoerr.New(mongoerr.CodeCannotCreateIndex, "Index keys cannot be empty.")
	}
	if textIndexKey(keyDoc) {
		return store.IndexSpec{}, mongoerr.Unimplemented("text index")
	}
	if !haveName {
		return store.IndexSpec{}, mongoerr.New(mongoerr.CodeFailedToParse, "The 'name' field is a required property of an index specification")
	}
	var partial func(bson.Raw) (bool, error)
	if havePartial {
		// The _id index cannot carry a partialFilterExpression. The oracle rejects this with
		// InvalidIndexSpecificationOption (197) from IDL-level option validation, which runs BEFORE the
		// filter-operator/depth check — verified by differential: an _id index with an INVALID partial
		// filter ($ne) still reports 197, not the 67 a bad filter alone yields. So the _id gate precedes
		// compilePartialFilter and the code is the probed 197, not the source's later CannotCreateIndex.
		if idIndexKeyPattern(keyDoc) {
			return store.IndexSpec{}, mongoerr.New(mongoerr.CodeInvalidIndexSpecificationOption, "_id index cannot have a partialFilterExpression")
		}
		p, err := compilePartialFilter(partialFilter)
		if err != nil {
			return store.IndexSpec{}, err
		}
		partial = p
	}
	spec := bson.D{
		{Key: "v", Value: v},
		{Key: "key", Value: keyDoc},
		{Key: "name", Value: name},
	}
	if unique {
		spec = append(spec, bson.E{Key: "unique", Value: true}) // listIndexes echoes unique only when set
	}
	if havePartial {
		spec = append(spec, bson.E{Key: "partialFilterExpression", Value: partialFilter}) // echoed by listIndexes
	}
	docRaw, err := bson.Marshal(spec)
	if err != nil {
		return store.IndexSpec{}, mongoerr.Internal("encode index spec: " + err.Error())
	}
	return store.IndexSpec{Name: name, Key: keyDoc, Doc: bson.Raw(docRaw), Unique: unique, Partial: partial}, nil
}

// compilePartialFilter parses a partialFilterExpression, validates it against the operators and depth
// MongoDB permits in a partial index (query.CheckPartialIndexFilter — CannotCreateIndex on a
// violation), and returns the membership predicate the store evaluates per document: a document is
// indexed iff the filter matches it. The matcher decodes each document on demand (decode-on-demand,
// architecture §2.1) and runs moncko's query engine — the same match path as find — so partial
// membership is byte-for-byte the query semantics, not a second implementation.
func compilePartialFilter(filter bson.Raw) (func(bson.Raw) (bool, error), error) {
	m, err := query.Parse(filter)
	if err != nil {
		return nil, err
	}
	if err := query.CheckPartialIndexFilter(m, filter); err != nil {
		return nil, err
	}
	return func(raw bson.Raw) (bool, error) {
		doc, derr := value.FromRaw(raw)
		if derr != nil {
			return false, derr
		}
		return m.Matches(doc, nil)
	}, nil
}

// idIndexKeyPattern mirrors mongo's IndexDescriptor::isIdIndexPattern (index_descriptor.h:315): a
// single-field key on "_id" whose numeric value is 1 or -1. Such a key IS the _id index, which mongo
// forbids from carrying a partialFilterExpression (index_catalog_impl.cpp:1052). The gate is on the
// key pattern, not the index name — so {key:{_id:1}, name:"anything", partialFilterExpression:…} is
// rejected. (This is a wider notion than store.isIDKey, which matches only {_id:1} for its no-op
// short-circuit; the _id index pattern also includes the descending {_id:-1} form.)
func idIndexKeyPattern(key bson.Raw) bool {
	elems, err := key.Elements()
	if err != nil || len(elems) != 1 || elems[0].Key() != "_id" {
		return false
	}
	var n int64
	switch v := elems[0].Value(); v.Type {
	case bson.TypeInt32:
		n = int64(v.Int32())
	case bson.TypeInt64:
		n = v.Int64()
	case bson.TypeDouble:
		n = int64(v.Double()) // safeNumberInt truncates toward zero, as mongo does
	default:
		return false
	}
	return n == 1 || n == -1
}

func textIndexKey(key bson.Raw) bool {
	elems, err := key.Elements()
	if err != nil {
		return false
	}
	for _, e := range elems {
		if s, ok := e.Value().StringValueOK(); ok && s == "text" {
			return true
		}
	}
	return false
}

// trueValue mirrors BSONElement::trueValue for the bool/numeric option values: false / numeric zero /
// null / missing are false, everything else true.
func trueValue(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeBoolean:
		b, _ := rv.BooleanOK()
		return b
	case bson.TypeInt32:
		return rv.Int32() != 0
	case bson.TypeInt64:
		return rv.Int64() != 0
	case bson.TypeDouble:
		return rv.Double() != 0
	case bson.TypeNull, bson.TypeUndefined:
		return false
	default:
		return true
	}
}

// listIndexes returns the cursor of index spec documents for a collection (the _id_ index first). A
// missing collection is NamespaceNotFound.
func (d *Dispatcher) listIndexes(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "listIndexes")
	specs, ok := d.store.ListIndexes(ns)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeNamespaceNotFound, "ns does not exist: %s", ns)
	}
	batch := bson.A{}
	for _, s := range specs {
		batch = append(batch, s)
	}
	return exhaustedCursorReply("firstBatch", ns, batch), nil
}

// dropIndexes drops indexes by name, by "*" (all secondary indexes), by key pattern, or by an array of
// names (drop_indexes.cpp). The reply is {nIndexesWas, ok}. _id_ cannot be dropped; an unknown
// name/key is IndexNotFound.
func (d *Dispatcher) dropIndexes(req *wire.Request) (bson.D, error) {
	ns := nsOf(req.Body, "dropIndexes")
	arg := req.Body.Lookup("index")
	var names []string
	var key bson.Raw
	var dropAll bool
	switch arg.Type {
	case bson.TypeString:
		s, _ := arg.StringValueOK()
		if s == "*" {
			dropAll = true
		} else {
			names = []string{s}
		}
	case bson.TypeArray:
		els, _ := bson.Raw(arg.Array()).Elements()
		for _, e := range els {
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "dropIndexes 'index' array must contain only strings")
			}
			names = append(names, s)
		}
	case bson.TypeEmbeddedDocument:
		key = bson.Raw(arg.Document())
	default:
		return nil, mongoerr.New(mongoerr.CodeTypeMismatch, "dropIndexes 'index' must be a string, an array of strings, or a key pattern")
	}
	nWas, cerr := d.store.DropIndexes(ns, names, key, dropAll)
	if cerr != nil {
		return nil, cerr
	}
	return bson.D{
		{Key: "nIndexesWas", Value: int32(nWas)},
		{Key: "ok", Value: float64(1)},
	}, nil
}
