// Package store is moncko's in-memory storage engine (architecture §4, wire-command-store.md §5):
// databases → collections → documents, held as byte-faithful raw BSON (insert bytes == find bytes,
// §2.1; decode-on-demand happens above this layer). All access is serialized under a single lock.
package store

import (
	"bytes"
	"sort"
	"strings"
	"sync"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// Store holds all databases. It is safe for concurrent use (one RWMutex serializes every read and
// write — the project invariant that no torn read or concurrent-map write can occur).
type Store struct {
	mu      sync.RWMutex
	dbs     map[string]map[string]*collection // db → coll → collection
	newID   func() bson.ObjectID
	newTS   func() value.Timestamp
	newUUID func() value.Binary
}

// systemDatabases are the databases (and their default collection) mongod always presents on a
// standalone once a client has connected (verified against the pinned oracle: admin/system.version,
// local/startup_log, config/system.sessions). moncko pre-creates them so listDatabases and
// listCollections report the same namespaces. Their CONTENTS are mongod internals (the FCV document,
// the startup log, session records) and are NOT modeled — reading them is not byte-faithful, only
// their existence and names are. Re-verify when the oracle digest bumps.
var systemDatabases = map[string]string{
	"admin":  "system.version",
	"local":  "startup_log",
	"config": "system.sessions",
}

// New returns a Store seeded with the system databases. newID supplies a server-generated _id for
// inserts that omit one, newTS a server cluster timestamp for empty-timestamp replacement, and newUUID
// a per-collection UUID (listCollections) — all deterministic moncko-specific sources, architecture §1.
func New(newID func() bson.ObjectID, newTS func() value.Timestamp, newUUID func() value.Binary) *Store {
	s := &Store{dbs: map[string]map[string]*collection{}, newID: newID, newTS: newTS, newUUID: newUUID}
	for db, coll := range systemDatabases {
		s.collForWrite(db + "." + coll) // materialize the system db + its default (empty) collection
	}
	return s
}

// storedDoc is one stored document: its byte-faithful raw BSON and its decoded _id (kept for the
// uniqueness check).
type storedDoc struct {
	raw bson.Raw
	id  value.Value
}

type collection struct {
	docs    []storedDoc // insertion order (natural order)
	uuid    value.Binary
	indexes []storedIndex // secondary indexes (the implicit _id_ index is synthesized, not stored)
}

// storedIndex is one secondary index: its name, key pattern (for conflict/drop matching), and the full
// normalized spec document echoed by listIndexes ({v, key, name, …}). Secondary indexes are metadata
// only — moncko answers every query by scanning, so an index never changes results, only (notionally)
// performance (wire-command-store.md §6). The parity surface is the index metadata and the
// create/list/drop replies + errors, not query plans.
type storedIndex struct {
	name   string
	key    bson.Raw
	spec   bson.Raw
	unique bool
	// partial, when non-nil, is the membership predicate of a partialFilterExpression: a document
	// participates in this index (and thus in its uniqueness check) iff partial(doc) is true. nil for a
	// full (non-partial) index. The predicate is compiled in the command layer from moncko's query
	// matcher, so the store stays free of any query/expr dependency (architecture §4).
	partial func(bson.Raw) (bool, error)
}

// hasID reports whether the collection already holds a document whose _id equals id, by value
// (so 1 and 1.0 collide, as mongod's unique _id index does). O(n) — a hash index is a later
// optimization; correctness first.
func (c *collection) hasID(id value.Value) bool {
	for i := range c.docs {
		if value.Compare(c.docs[i].id, id) == 0 {
			return true
		}
	}
	return false
}

// WriteError reports a per-document insert failure: its index in the batch and the coded error.
type WriteError struct {
	Index int
	Err   *mongoerr.CommandError
}

// Insert stores each document into ns (db.coll), generating an _id when absent. It returns the
// number inserted and any per-document write errors. With ordered=true it stops at the first error;
// otherwise it continues. Duplicate _id → 11000; an array _id → BadValue.
func (s *Store) Insert(ns string, docs []bson.Raw, ordered bool) (int, []WriteError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	coll := s.collForWrite(ns)
	n := 0
	var werrs []WriteError
	for i, raw := range docs {
		doc, id, err := s.prepareDoc(raw)
		if err == nil && coll.hasID(id) {
			err = mongoerr.DuplicateKey(ns)
		}
		if err == nil {
			err = coll.checkUnique(doc, -1) // secondary unique indexes (incl. prior docs in this batch)
		}
		if err != nil {
			werrs = append(werrs, WriteError{Index: i, Err: err})
			if ordered {
				break
			}
			continue
		}
		coll.docs = append(coll.docs, storedDoc{raw: doc, id: id})
		n++
	}
	return n, werrs
}

// prepareDoc returns the document to store and its decoded _id. If the document has no _id, a fresh
// ObjectID is prepended (mongod adds _id at the front). Any top-level field that is an empty timestamp
// (Timestamp(0,0)) is replaced with a server cluster timestamp, exactly as mongod does on insert
// (object_replace_executor.cpp); _id and nested fields are exempt. The result is what gets stored and
// later returned by find (byte-faithful — untouched unless a replacement actually occurs).
func (s *Store) prepareDoc(raw bson.Raw) (bson.Raw, value.Value, *mongoerr.CommandError) {
	var doc bson.Raw
	var id value.Value
	if rv, err := raw.LookupErr("_id"); err != nil { // absent → generate and prepend
		oid := s.newID()
		doc, id = prependID(raw, oid), value.ObjectID(oid)
	} else {
		decoded, derr := value.Decode(rv)
		if derr != nil {
			return nil, nil, mongoerr.New(mongoerr.CodeBadValue, "invalid _id value")
		}
		if decoded.Type() == value.TypeArray {
			return nil, nil, mongoerr.Newf(mongoerr.CodeBadValue, "The '_id' value cannot be of type %s", decoded.Type().Name())
		}
		doc, id = raw, decoded
	}
	return s.replaceEmptyTimestamps(doc), id, nil
}

// replaceEmptyTimestamps rewrites every top-level field that is an empty timestamp (Timestamp(0,0))
// with a fresh server cluster timestamp — mongod's insert behavior (object_replace_executor.cpp:78):
// the loop is top-level only (nested timestamps are kept) and _id is exempt. The exact value is a
// server-generated source (like a generated _id), not byte-reproducible across servers. The bytes are
// returned untouched when no top-level empty timestamp is present (the common case).
func (s *Store) replaceEmptyTimestamps(raw bson.Raw) bson.Raw {
	elems, err := raw.Elements()
	if err != nil {
		return raw
	}
	hasEmpty := false
	for _, e := range elems {
		if isEmptyTimestamp(e) {
			hasEmpty = true
			break
		}
	}
	if !hasEmpty {
		return raw
	}
	idx, dst := bsoncore.AppendDocumentStart(nil)
	for _, e := range elems {
		if isEmptyTimestamp(e) {
			ts := s.newTS()
			dst = bsoncore.AppendTimestampElement(dst, e.Key(), ts.T, ts.I)
		} else {
			dst = append(dst, e...)
		}
	}
	dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
	return bson.Raw(dst)
}

// isEmptyTimestamp reports whether e is a non-_id field holding Timestamp(0,0) (the 64-bit value is 0).
func isEmptyTimestamp(e bson.RawElement) bool {
	if e.Key() == "_id" {
		return false
	}
	t, i, ok := e.Value().TimestampOK()
	return ok && t == 0 && i == 0
}

// prependID builds {_id: oid, <original fields...>} byte-faithfully (the original elements are copied
// verbatim after the generated _id).
func prependID(raw bson.Raw, oid bson.ObjectID) bson.Raw {
	idx, dst := bsoncore.AppendDocumentStart(nil)
	dst = bsoncore.AppendObjectIDElement(dst, "_id", oid)
	if elems, err := raw.Elements(); err == nil {
		for _, e := range elems {
			dst = append(dst, e...)
		}
	}
	dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
	return bson.Raw(dst)
}

// Find returns a snapshot of every document in ns in natural order (match-all). A missing
// database/collection yields no documents. The returned bson.Raw values are the stored bytes
// (byte-faithful); callers must not mutate them.
func (s *Store) Find(ns string) []bson.Raw {
	s.mu.RLock()
	defer s.mu.RUnlock()
	coll := s.collForRead(ns)
	if coll == nil {
		return nil
	}
	out := make([]bson.Raw, len(coll.docs))
	for i := range coll.docs {
		out[i] = coll.docs[i].raw
	}
	return out
}

// Delete removes documents in ns matched by pred. With deleteAll, every match is removed; otherwise
// only the first in natural (insertion) order. It returns the number removed. pred is evaluated under
// the write lock against each stored document (the caller's closure decodes + matches). A single
// delete statement is atomic: if pred errors mid-scan, NOTHING is deleted (the statement rolls back,
// as mongod's WiredTiger transaction does) and the error is returned. A missing database/collection
// deletes nothing (no error, and none is created).
func (s *Store) Delete(ns string, pred func(bson.Raw) (bool, error), deleteAll bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	coll := s.collForRead(ns)
	if coll == nil {
		return 0, nil
	}
	old := coll.docs
	kept := make([]storedDoc, 0, len(old))
	removed := 0
	for i, doc := range old {
		if removed > 0 && !deleteAll { // deleteOne: keep everything from here on
			kept = append(kept, old[i:]...)
			break
		}
		match, err := pred(doc.raw)
		if err != nil {
			return 0, err // roll back: leave the collection untouched
		}
		if match {
			removed++
			continue
		}
		kept = append(kept, doc)
	}
	coll.docs = kept // apply only after a clean scan
	return removed, nil
}

// CreateCollection ensures an empty collection exists at ns, creating it (and its database) if
// absent. It is idempotent — creating an existing collection with the same (default) options is a
// no-op success, as mongod's create is. Collection options moncko does not model are rejected by the
// command layer before this is called.
func (s *Store) CreateCollection(ns string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collForWrite(ns) // materializes the db + (empty) collection
}

// DropCollection removes the collection at ns, reporting whether it existed and how many indexes it
// held (1 + secondary indexes, counting the implicit _id_), for the drop reply's nIndexesWas. The
// (possibly now empty) database is left in place — mongod keeps it until dropDatabase.
func (s *Store) DropCollection(ns string) (nIndexesWas int, existed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, name := splitNS(ns)
	colls := s.dbs[db]
	if colls == nil {
		return 0, false
	}
	coll, ok := colls[name]
	if !ok {
		return 0, false
	}
	delete(colls, name)
	return 1 + len(coll.indexes), true
}

// DropDatabase removes the database db and all its collections, reporting whether it existed.
// Idempotent — dropping a nonexistent database is a no-op, as mongod's dropDatabase is.
func (s *Store) DropDatabase(db string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.dbs[db]; !ok {
		return false
	}
	delete(s.dbs, db)
	return true
}

// RenameCollection moves the collection at from ("db.coll") to to ("db.coll"), possibly across
// databases. A missing source is NamespaceNotFound (26); an existing target without dropTarget is
// NamespaceExists (48); with dropTarget the target is replaced.
func (s *Store) RenameCollection(from, to string, dropTarget bool) *mongoerr.CommandError {
	s.mu.Lock()
	defer s.mu.Unlock()
	fdb, fname := splitNS(from)
	fcolls := s.dbs[fdb]
	if fcolls == nil || fcolls[fname] == nil {
		return mongoerr.New(mongoerr.CodeNamespaceNotFound, "source namespace does not exist")
	}
	tdb, tname := splitNS(to)
	if tcolls := s.dbs[tdb]; tcolls != nil && tcolls[tname] != nil {
		if !dropTarget {
			return mongoerr.New(mongoerr.CodeNamespaceExists, "target namespace exists")
		}
		delete(tcolls, tname)
	}
	coll := fcolls[fname]
	delete(fcolls, fname)
	tcolls := s.dbs[tdb]
	if tcolls == nil {
		tcolls = map[string]*collection{}
		s.dbs[tdb] = tcolls
	}
	tcolls[tname] = coll
	return nil
}

// UpdateResult reports an update's outcome: documents matched, documents the update layer reports as
// modified, and — on an upsert insert — the _id of the inserted document.
type UpdateResult struct {
	Matched    int
	Modified   int
	UpsertedID value.Value
}

// Update applies apply to documents in ns matched by pred — every match if multi, else the first.
// apply mutates a decoded copy; the apply layer decides whether mongod would count the document as
// modified (byte-equality for stored-value ops, SafeNum identity for update arithmetic). With upsert and
// no match, the document built by mkInsert is inserted (its _id generated like a normal insert). Matching,
// mutation, and the upsert are atomic under the write lock.
// replacementRaw, when non-nil, is the raw replacement document for a replacement-style update: nModified
// then follows mongod's object_replace_executor noop rule (binaryEqual(original, replacement)) rather
// than the operator rule (the re-encoded document differs from the original), so a replacement that
// omits _id but reconstructs the same stored bytes still counts as modified.
func (s *Store) Update(ns string, pred func(bson.Raw) (bool, error), apply func(*value.Document) (bool, error), multi, upsert bool, mkInsert func() (bson.Raw, error), replacementRaw bson.Raw) (UpdateResult, *mongoerr.CommandError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := UpdateResult{}
	coll := s.collForRead(ns)
	if coll != nil {
		for i := range coll.docs {
			match, err := pred(coll.docs[i].raw)
			if err != nil {
				return res, asErr(err)
			}
			if !match {
				continue
			}
			res.Matched++
			doc, derr := value.FromRaw(coll.docs[i].raw)
			if derr != nil {
				return res, mongoerr.Internal("decode stored document: " + derr.Error())
			}
			applyModified, aerr := apply(doc)
			if aerr != nil {
				return res, asErr(aerr)
			}
			raw, eerr := doc.ToRaw()
			if eerr != nil {
				return res, mongoerr.Internal("encode updated document: " + eerr.Error())
			}
			// The apply layer reports the authoritative per-operator "modified" (byte-equality for $set
			// and the value ops, SafeNum::isIdentical for $inc/$mul, whole-doc for an empty replacement);
			// a non-empty replacement instead follows mongod's binaryEqual(original, replacement) rule.
			modified := applyModified
			if replacementRaw != nil {
				modified = !bytes.Equal(coll.docs[i].raw, replacementRaw)
			}
			if modified {
				if ue := coll.checkUnique(raw, i); ue != nil { // the updated value must stay unique (excluding itself)
					return res, ue
				}
				id, _ := doc.Get("_id")
				coll.docs[i] = storedDoc{raw: raw, id: id}
				res.Modified++
			}
			if !multi {
				return res, nil
			}
		}
	}
	if res.Matched == 0 && upsert {
		raw, err := mkInsert()
		if err != nil {
			return res, asErr(err)
		}
		stored, id, perr := s.prepareDoc(raw)
		if perr != nil {
			return res, perr
		}
		c := s.collForWrite(ns)
		if c.hasID(id) {
			return res, mongoerr.DuplicateKey(ns)
		}
		if ue := c.checkUnique(stored, -1); ue != nil {
			return res, ue
		}
		c.docs = append(c.docs, storedDoc{raw: stored, id: id})
		res.UpsertedID = id
	}
	return res, nil
}

// FindModifyResult is the outcome of FindAndModify: the affected document (the pre- or post-image, nil
// if there was none), whether a document matched, and — on an upsert insert — the new _id.
type FindModifyResult struct {
	Value      bson.Raw
	Matched    int
	UpsertedID value.Value
}

// FindAndModify atomically finds the documents matching pred, orders them by less (the command's sort;
// nil = natural order), and acts on the FIRST: with remove it deletes and returns it; otherwise it
// applies apply (an operator or replacement update) and returns the pre- or post-image per returnNew.
// With no match and upsert it inserts mkInsert's document. sortCheck (nil = no sort) rejects a parallel-
// array document among the matches before ordering — mongod generates sort keys for every matched
// document, so the error fires even when the chosen document would not be the parallel one. The whole
// find-order-modify runs under the write lock, so it is a single atomic step (mongod's findAndModify
// contract).
func (s *Store) FindAndModify(ns string, pred func(bson.Raw) (bool, error), less func(a, b bson.Raw) bool, sortCheck func([]bson.Raw) *mongoerr.CommandError, remove bool, apply func(*value.Document) (bool, error), returnNew, upsert bool, mkInsert func() (bson.Raw, error)) (FindModifyResult, *mongoerr.CommandError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := FindModifyResult{}
	coll := s.collForRead(ns)
	var matches []int
	if coll != nil {
		for i := range coll.docs {
			ok, err := pred(coll.docs[i].raw)
			if err != nil {
				return res, asErr(err)
			}
			if ok {
				matches = append(matches, i)
			}
		}
	}
	if sortCheck != nil {
		raws := make([]bson.Raw, len(matches))
		for i, m := range matches {
			raws[i] = coll.docs[m].raw
		}
		if ce := sortCheck(raws); ce != nil {
			return res, ce
		}
	}
	if less != nil {
		sort.SliceStable(matches, func(a, b int) bool { return less(coll.docs[matches[a]].raw, coll.docs[matches[b]].raw) })
	}
	if len(matches) == 0 {
		if remove || !upsert {
			return res, nil
		}
		raw, err := mkInsert()
		if err != nil {
			return res, asErr(err)
		}
		stored, id, perr := s.prepareDoc(raw)
		if perr != nil {
			return res, perr
		}
		c := s.collForWrite(ns)
		if c.hasID(id) {
			return res, mongoerr.DuplicateKey(ns)
		}
		if ue := c.checkUnique(stored, -1); ue != nil {
			return res, ue
		}
		c.docs = append(c.docs, storedDoc{raw: stored, id: id})
		res.UpsertedID = id
		if returnNew {
			res.Value = stored
		}
		return res, nil
	}
	i := matches[0]
	pre := coll.docs[i].raw
	res.Matched = 1
	if remove {
		res.Value = pre
		coll.docs = append(coll.docs[:i], coll.docs[i+1:]...)
		return res, nil
	}
	doc, derr := value.FromRaw(pre)
	if derr != nil {
		return res, mongoerr.Internal("decode stored document: " + derr.Error())
	}
	if _, aerr := apply(doc); aerr != nil {
		return res, asErr(aerr)
	}
	newRaw, eerr := doc.ToRaw()
	if eerr != nil {
		return res, mongoerr.Internal("encode updated document: " + eerr.Error())
	}
	if ue := coll.checkUnique(newRaw, i); ue != nil {
		return res, ue
	}
	id, _ := doc.Get("_id")
	coll.docs[i] = storedDoc{raw: newRaw, id: id}
	if returnNew {
		res.Value = newRaw
	} else {
		res.Value = pre
	}
	return res, nil
}

// asErr coerces a closure error to a *mongoerr.CommandError (matcher/update errors already are).
func asErr(err error) *mongoerr.CommandError {
	if ce, ok := err.(*mongoerr.CommandError); ok {
		return ce
	}
	return mongoerr.Internal(err.Error())
}

// Reset clears all user data, returning the store to its freshly-constructed state — the system
// databases are re-seeded (a moncko-specific test/harness hook, architecture §1).
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dbs = map[string]map[string]*collection{}
	for db, coll := range systemDatabases {
		s.collForWrite(db + "." + coll)
	}
}

func (s *Store) collForWrite(ns string) *collection {
	db, name := splitNS(ns)
	colls := s.dbs[db]
	if colls == nil {
		colls = map[string]*collection{}
		s.dbs[db] = colls
	}
	coll := colls[name]
	if coll == nil {
		coll = &collection{uuid: s.newUUID()}
		colls[name] = coll
	}
	return coll
}

// CollInfo is one collection's listCollections metadata: its name and server-generated UUID.
type CollInfo struct {
	Name string
	UUID value.Binary
}

// ListCollections returns the collections in db (name + UUID), in name order for determinism.
func (s *Store) ListCollections(db string) []CollInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	colls := s.dbs[db]
	out := make([]CollInfo, 0, len(colls))
	for name, c := range colls {
		out = append(out, CollInfo{Name: name, UUID: c.uuid})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ListDatabases returns the names of databases that hold at least one collection, in name order. A
// database whose collections were all dropped is gone, as in mongod's listDatabases.
func (s *Store) ListDatabases() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.dbs))
	for db, colls := range s.dbs {
		if len(colls) > 0 {
			out = append(out, db)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Store) collForRead(ns string) *collection {
	db, name := splitNS(ns)
	if colls := s.dbs[db]; colls != nil {
		return colls[name]
	}
	return nil
}

// --- indexes ---

// IndexSpec is a validated, normalized index to create: its name, key pattern (for conflict/drop
// matching), and the full spec document (with v) that listIndexes echoes.
type IndexSpec struct {
	Name   string
	Key    bson.Raw
	Doc    bson.Raw
	Unique bool
	// Partial is the membership predicate for a partialFilterExpression index (nil for a full index):
	// only documents satisfying it are indexed, so only they participate in a unique index's conflict
	// set. The Doc already carries the partialFilterExpression for listIndexes; Partial is the compiled
	// matcher the store evaluates. Compiled in the command layer (keeping store query-free).
	Partial func(bson.Raw) (bool, error)
}

// idIndexDoc is the implicit default index every collection carries: {v:2, key:{_id:1}, name:"_id_"}.
var idIndexDoc = func() bson.Raw {
	raw, err := bson.Marshal(bson.D{
		{Key: "v", Value: int32(2)},
		{Key: "key", Value: bson.D{{Key: "_id", Value: int32(1)}}},
		{Key: "name", Value: "_id_"},
	})
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}()

// CreateIndexes adds the given indexes to ns, materializing the collection if absent (reported as
// createdCollectionAutomatically). It returns the index counts before/after (both counting the
// implicit _id_ index). Creating _id_ or an already-present identical index is a no-op; an existing
// index with the same name but a different key is an IndexKeySpecsConflict (86).
func (s *Store) CreateIndexes(ns string, specs []IndexSpec) (before, after int, created bool, cerr *mongoerr.CommandError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, name := splitNS(ns)
	colls := s.dbs[db]
	if colls == nil {
		colls = map[string]*collection{}
		s.dbs[db] = colls
	}
	coll := colls[name]
	if coll == nil {
		coll = &collection{uuid: s.newUUID()}
		colls[name] = coll
		created = true
	}
	before = 1 + len(coll.indexes)
	for _, sp := range specs {
		if sp.Name == "_id_" || isIDKey(sp.Key) {
			continue // the _id_ index always exists; (re)creating it is a no-op
		}
		if ex := coll.findIndex(sp.Name); ex != nil {
			if bytes.Equal(ex.key, sp.Key) {
				continue // identical index already exists
			}
			cerr = mongoerr.Newf(mongoerr.CodeIndexKeySpecsConflict,
				"An existing index has the same name as the requested index. Requested index: %s, existing index: %s",
				sp.Doc.String(), ex.spec.String())
			return
		}
		if sp.Unique { // a unique index cannot be built over a collection that already holds duplicate keys
			if dup := coll.hasDupForKey(sp.Key, sp.Name, sp.Partial); dup != nil {
				cerr = dup
				return
			}
		}
		coll.indexes = append(coll.indexes, storedIndex{name: sp.Name, key: sp.Key, spec: sp.Doc, unique: sp.Unique, partial: sp.Partial})
	}
	after = 1 + len(coll.indexes)
	return
}

// ListIndexes returns the spec documents for ns (the _id_ index first, then created indexes in
// creation order) and whether the collection exists.
func (s *Store) ListIndexes(ns string) ([]bson.Raw, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	coll := s.collForRead(ns)
	if coll == nil {
		return nil, false
	}
	out := make([]bson.Raw, 0, 1+len(coll.indexes))
	out = append(out, idIndexDoc)
	for _, ix := range coll.indexes {
		out = append(out, ix.spec)
	}
	return out, true
}

// HasSupportingUniqueIndexFor reports whether ns has a ready, non-partial unique index whose key
// pattern's field names are exactly fields, ignoring order. The implicit {_id:1} index supports only
// the singleton _id key, even when the collection does not yet exist; secondary indexes are metadata in
// moncko, so every stored unique index is ready, non-partial, and default-collation.
func (s *Store) HasSupportingUniqueIndexFor(ns string, fields []string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(fields) == 1 && fields[0] == "_id" {
		return true
	}
	coll := s.collForRead(ns)
	if coll == nil {
		return false
	}
	for _, ix := range coll.indexes {
		// A partial unique index does not guarantee global uniqueness over its key fields (only over the
		// documents its filter covers), so it cannot support a $merge 'on' target — exactly as mongod's
		// $merge requires a non-partial unique index.
		if ix.unique && ix.partial == nil && keyPatternNamesExactFields(ix.key, fields) {
			return true
		}
	}
	return false
}

// HintMatchesIndex reports whether a query hint resolves to an existing index for ns: an index NAME
// (string, incl. the implicit "_id_"), the {$natural: ±1} scan hint, the _id key {_id: 1}, or an exact
// key-pattern (document) match against a secondary index. A hint over a non-existent collection is
// accepted — there is no index catalog to validate against and the query returns empty, which is what
// mongod does. Any other hint shape does not resolve. mongod uses an index hint only to choose a query
// plan, never to change which documents match; moncko has no planner, so a resolved hint is ignored and
// only an UNRESOLVED hint is observable (BadValue), which this drives.
func (s *Store) HintMatchesIndex(ns string, hint bson.RawValue) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	coll := s.collForRead(ns)
	if coll == nil {
		return true
	}
	switch hint.Type {
	case bson.TypeString:
		name, _ := hint.StringValueOK()
		return name == "_id_" || coll.indexOf(name) >= 0
	case bson.TypeEmbeddedDocument:
		doc, _ := hint.DocumentOK()
		key := bson.Raw(doc)
		if elems, _ := key.Elements(); len(elems) == 1 && elems[0].Key() == "$natural" {
			return true
		}
		return isIDKey(key) || coll.indexByKey(key) >= 0
	default:
		return false
	}
}

// DropIndexes removes indexes from ns and returns the index count before the drop (nIndexesWas).
// Exactly one selector applies: dropAll ("*") clears every secondary index; key (a key pattern)
// drops the index with that key; otherwise names drops each named index. _id_ cannot be dropped
// (InvalidOptions); an unknown name/key is IndexNotFound; a missing collection is NamespaceNotFound.
func (s *Store) DropIndexes(ns string, names []string, key bson.Raw, dropAll bool) (nWas int, cerr *mongoerr.CommandError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	coll := s.collForRead(ns)
	if coll == nil {
		return 0, mongoerr.Newf(mongoerr.CodeNamespaceNotFound, "ns not found %s", ns)
	}
	nWas = 1 + len(coll.indexes)
	if dropAll {
		coll.indexes = nil
		return nWas, nil
	}
	if key != nil {
		if isIDKey(key) {
			return nWas, mongoerr.New(mongoerr.CodeInvalidOptions, "cannot drop _id index")
		}
		i := coll.indexByKey(key)
		if i < 0 {
			return nWas, mongoerr.Newf(mongoerr.CodeIndexNotFound, "can't find index with key: %s", key.String())
		}
		coll.indexes = append(coll.indexes[:i], coll.indexes[i+1:]...)
		return nWas, nil
	}
	for _, n := range names {
		if n == "_id_" {
			return nWas, mongoerr.New(mongoerr.CodeInvalidOptions, "cannot drop _id index")
		}
		i := coll.indexOf(n)
		if i < 0 {
			return nWas, mongoerr.Newf(mongoerr.CodeIndexNotFound, "index not found with name [%s]", n)
		}
		coll.indexes = append(coll.indexes[:i], coll.indexes[i+1:]...)
	}
	return nWas, nil
}

func (c *collection) findIndex(name string) *storedIndex {
	if i := c.indexOf(name); i >= 0 {
		return &c.indexes[i]
	}
	return nil
}

func (c *collection) indexOf(name string) int {
	for i := range c.indexes {
		if c.indexes[i].name == name {
			return i
		}
	}
	return -1
}

func (c *collection) indexByKey(key bson.Raw) int {
	for i := range c.indexes {
		if bytes.Equal(c.indexes[i].key, key) {
			return i
		}
	}
	return -1
}

func keyPatternNamesExactFields(key bson.Raw, fields []string) bool {
	elems, err := key.Elements()
	if err != nil || len(elems) != len(fields) {
		return false
	}
	want := make(map[string]bool, len(fields))
	for _, f := range fields {
		want[f] = true
	}
	for _, e := range elems {
		if strings.HasPrefix(e.Key(), "$") || !isNumericKeyComponent(e.Value()) || !want[e.Key()] {
			return false
		}
		delete(want, e.Key())
	}
	return len(want) == 0
}

func isNumericKeyComponent(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeDouble, bson.TypeInt32, bson.TypeInt64, bson.TypeDecimal128:
		return true
	default:
		return false
	}
}

// indexKeyTuples generates a document's deduplicated SET of key tuples for an index's key pattern via the
// shared key generator (value.KeyTuples — mongod's BtreeKeyGenerator). A scalar field contributes one
// value; a multikey (array) field contributes one key per element (a missing field → null; an empty
// array → undefined, distinct from null); fields whose paths share one array prefix expand in CORRELATION
// (not a cartesian product). The set is deduplicated so a within-document repeated element does not
// self-conflict. Two documents collide on a unique index when their tuple sets intersect (share any
// tuple). A document whose key fields reach two DISTINCT arrays is "parallel arrays", which mongod cannot
// index (CannotIndexParallelArrays, 171) — a shared-prefix compound key (e.g. {a.x:1, a.y:1} over an
// array of subdocuments) is NOT parallel and is indexed correlated.
func indexKeyTuples(raw bson.Raw, keyPattern bson.Raw) ([][]value.Value, *mongoerr.CommandError) {
	doc, err := value.FromRaw(raw)
	if err != nil {
		return nil, mongoerr.Internal("decode stored document: " + err.Error())
	}
	fields, _ := keyPattern.Elements()
	paths := make([][]string, len(fields))
	for i, f := range fields {
		paths[i] = strings.Split(f.Key(), ".")
	}
	tuples, parallel := value.KeyTuples(doc, paths)
	if parallel {
		return nil, mongoerr.New(mongoerr.CodeCannotIndexParallelArrays, "cannot index parallel arrays")
	}
	return dedupeTuples(tuples), nil
}

// dedupeTuples removes value-equal duplicate key tuples (within-document multikey dedup).
func dedupeTuples(tuples [][]value.Value) [][]value.Value {
	var out [][]value.Value
	for _, t := range tuples {
		dup := false
		for _, o := range out {
			if equalKeyTuple(o, t) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, t)
		}
	}
	return out
}

// tuplesIntersect reports whether two key-tuple sets share any tuple (a unique-index collision).
func tuplesIntersect(a, b [][]value.Value) bool {
	for _, x := range a {
		for _, y := range b {
			if equalKeyTuple(x, y) {
				return true
			}
		}
	}
	return false
}

// equalKeyTuple reports whether two index key tuples are equal by the canonical value order (so 1, 1L
// and 1.0 collide, as a unique index's key comparison does).
func equalKeyTuple(a, b []value.Value) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if value.Compare(a[i], b[i]) != 0 {
			return false
		}
	}
	return true
}

// checkUnique reports a DuplicateKey error if doc would violate any unique index, comparing against
// every stored document except the one at exclude (-1 for a fresh insert; the updated document's own
// slot for an in-place update, so a doc never conflicts with itself).
func (c *collection) checkUnique(doc bson.Raw, exclude int) *mongoerr.CommandError {
	for _, ix := range c.indexes {
		if !ix.unique {
			continue
		}
		// A partial index covers only documents matching its filter: a candidate the filter excludes is
		// not in the index and so can never collide (mongo: it is simply not indexed). The matcher errors
		// only for $expr, which a partial filter forbids (query.CheckPartialIndexFilter) — so a non-nil
		// error here is a real internal fault, surfaced rather than swallowed.
		if ix.partial != nil {
			in, err := ix.partial(doc)
			if err != nil {
				return mongoerr.Internal("partial index predicate: " + err.Error())
			}
			if !in {
				continue
			}
		}
		keys, perr := indexKeyTuples(doc, ix.key)
		if perr != nil {
			return perr // parallel arrays in the inserted/updated document → 171
		}
		for i := range c.docs {
			if i == exclude {
				continue
			}
			if ix.partial != nil { // a stored doc the filter excludes is not in the index — skip it
				in, err := ix.partial(c.docs[i].raw)
				if err != nil { // surfaced symmetrically with the candidate side (unreachable for the permitted op set)
					return mongoerr.Internal("partial index predicate: " + err.Error())
				}
				if !in {
					continue
				}
			}
			other, oerr := indexKeyTuples(c.docs[i].raw, ix.key)
			if oerr != nil {
				continue // a stored doc could not have parallel arrays under this index; skip defensively
			}
			if tuplesIntersect(keys, other) {
				return dupKeyErr(ix.name)
			}
		}
	}
	return nil
}

// hasDupForKey reports a DuplicateKey error if any two stored documents share a key tuple for the given
// key pattern — used to reject building a unique index over a collection that already holds duplicates.
// partial, when non-nil, restricts the check to documents the index's filter covers (a partial unique
// index permits duplicates among documents it does not index).
func (c *collection) hasDupForKey(keyPattern bson.Raw, name string, partial func(bson.Raw) (bool, error)) *mongoerr.CommandError {
	tuples := make([][][]value.Value, len(c.docs))
	for i := range c.docs {
		if partial != nil { // documents outside the filter are not indexed, so cannot conflict
			in, err := partial(c.docs[i].raw)
			if err != nil {
				return mongoerr.Internal("partial index predicate: " + err.Error())
			}
			if !in {
				continue // leave tuples[i] nil; tuplesIntersect(nil, _) is false
			}
		}
		kt, perr := indexKeyTuples(c.docs[i].raw, keyPattern)
		if perr != nil {
			return perr // cannot build a (unique) index over a document with parallel arrays → 171
		}
		tuples[i] = kt
	}
	for i := range tuples {
		for j := i + 1; j < len(tuples); j++ {
			if tuplesIntersect(tuples[i], tuples[j]) {
				return dupKeyErr(name)
			}
		}
	}
	return nil
}

// dupKeyErr builds the 11000 duplicate-key error for a named index (the code is the contract; the
// message text is non-contractual).
func dupKeyErr(indexName string) *mongoerr.CommandError {
	return mongoerr.Newf(mongoerr.CodeDuplicateKey, "E11000 duplicate key error: index: %s", indexName)
}

// isIDKey reports whether a key pattern is exactly {_id: 1} (the default index's key).
func isIDKey(key bson.Raw) bool {
	elems, err := key.Elements()
	if err != nil || len(elems) != 1 || elems[0].Key() != "_id" {
		return false
	}
	n, ok := elems[0].Value().Int32OK()
	return ok && n == 1
}

// splitNS splits "db.coll" at the first dot (database names contain no dots; collection names may).
func splitNS(ns string) (db, coll string) {
	if i := strings.IndexByte(ns, '.'); i >= 0 {
		return ns[:i], ns[i+1:]
	}
	return ns, ""
}
