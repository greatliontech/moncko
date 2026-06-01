// Package store is moncko's in-memory storage engine (architecture §4, wire-command-store.md §5):
// databases → collections → documents, held as byte-faithful raw BSON (insert bytes == find bytes,
// §2.1; decode-on-demand happens above this layer). All access is serialized under a single lock.
package store

import (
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
	mu    sync.RWMutex
	dbs   map[string]map[string]*collection // db → coll → collection
	newID func() bson.ObjectID
}

// New returns an empty Store. newID supplies a server-generated _id for inserts that omit one (the
// deterministic ObjectID source, architecture §1).
func New(newID func() bson.ObjectID) *Store {
	return &Store{dbs: map[string]map[string]*collection{}, newID: newID}
}

// storedDoc is one stored document: its byte-faithful raw BSON and its decoded _id (kept for the
// uniqueness check).
type storedDoc struct {
	raw bson.Raw
	id  value.Value
}

type collection struct {
	docs []storedDoc // insertion order (natural order)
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
// ObjectID is prepended (mongod adds _id at the front); the result is what gets stored and later
// returned by find (byte-faithful). A document that already has an _id is stored verbatim.
func (s *Store) prepareDoc(raw bson.Raw) (bson.Raw, value.Value, *mongoerr.CommandError) {
	rv, err := raw.LookupErr("_id")
	if err != nil { // absent → generate and prepend
		oid := s.newID()
		return prependID(raw, oid), value.ObjectID(oid), nil
	}
	id, derr := value.Decode(rv)
	if derr != nil {
		return nil, nil, mongoerr.New(mongoerr.CodeBadValue, "invalid _id value")
	}
	if id.Type() == value.TypeArray {
		return nil, nil, mongoerr.Newf(mongoerr.CodeBadValue, "The '_id' value cannot be of type %s", id.Type().Name())
	}
	return raw, id, nil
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

// Reset clears all data (a moncko-specific test/harness hook, architecture §1).
func (s *Store) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dbs = map[string]map[string]*collection{}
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
		coll = &collection{}
		colls[name] = coll
	}
	return coll
}

func (s *Store) collForRead(ns string) *collection {
	db, name := splitNS(ns)
	if colls := s.dbs[db]; colls != nil {
		return colls[name]
	}
	return nil
}

// splitNS splits "db.coll" at the first dot (database names contain no dots; collection names may).
func splitNS(ns string) (db, coll string) {
	if i := strings.IndexByte(ns, '.'); i >= 0 {
		return ns[:i], ns[i+1:]
	}
	return ns, ""
}
