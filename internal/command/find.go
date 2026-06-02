package command

import (
	"sort"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// find implements a match-all read: sort + skip + limit over the collection, returned as a cursor's
// first batch. A non-empty filter or a projection is loud-unimplemented (the matcher and projection
// are later layers); result-changing options moncko cannot yet honor are loud too — never silently
// ignored. Filtering arrives with the query layer.
func (d *Dispatcher) find(req *wire.Request) (bson.D, error) {
	// Parse the filter eagerly — parse is validation, so a malformed/unknown operator errors here,
	// before any document is examined (and so even over an empty collection). A nil/empty filter
	// matches everything.
	matcher, err := query.Parse(subDoc(req.Body, "filter"))
	if err != nil {
		return nil, err
	}
	// Parse the projection eagerly (parse is validation — a bad projection errors here, even over an
	// empty collection). find allows an empty projection {} (a no-op); reshaping reuses the $project
	// executor (inclusion/exclusion/computed). The find-only $slice/$elemMatch/positional operators are
	// not yet supported (they would be parsed as computed fields and loud-fail).
	var proj *projExec
	if p := subDoc(req.Body, "projection"); p != nil {
		proj, err = parseProject(p, true)
		if err != nil {
			return nil, err
		}
	}
	for _, opt := range []string{"collation", "let", "min", "max", "returnKey", "showRecordId", "tailable", "awaitData"} {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("find option " + opt)
		}
	}

	ns := nsOf(req.Body, req.Command)
	if ce := d.validateHint(ns, req.Body.Lookup("hint")); ce != nil {
		return nil, ce
	}
	docs, err := d.match(ns, matcher)
	if err != nil {
		return nil, err
	}
	if sortSpec := subDoc(req.Body, "sort"); sortSpec != nil {
		if err := sortDocs(docs, sortSpec); err != nil {
			return nil, err
		}
	}
	docs = skipLimit(docs, intVal(req.Body, "skip"), intVal(req.Body, "limit"))
	if proj != nil { // projection applies after sort/skip/limit, to the result documents
		if docs, err = proj.stage(docs); err != nil {
			return nil, err
		}
	}

	first, rest := splitBatch(docs, batchLimit(req.Body))
	id := int64(0)
	if len(rest) > 0 {
		id = d.cursors.register(ns, rest)
	}
	return cursorReply("firstBatch", id, ns, first), nil
}

// match returns the stored documents in ns that satisfy the matcher. Each candidate is decoded to a
// value.Document for matching (decode-on-demand), but the byte-faithful stored raw is what is
// returned for a hit (passthrough bytes on read, §2.1).
func (d *Dispatcher) match(ns string, m query.MatchExpr) ([]bson.Raw, error) {
	var hits []bson.Raw
	for _, raw := range d.store.Find(ns) {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		ok, err := m.Matches(doc, nil)
		if err != nil {
			return nil, err
		}
		if ok {
			hits = append(hits, raw)
		}
	}
	return hits, nil
}

// cursorReply builds {cursor: {<batchField>: [...], id, ns}, ok: 1}. The batch documents are the
// stored raw BSON, re-emitted verbatim (byte-faithful).
func cursorReply(batchField string, id int64, ns string, docs []bson.Raw) bson.D {
	batch := bson.A{}
	for _, raw := range docs {
		batch = append(batch, raw)
	}
	return bson.D{
		{Key: "cursor", Value: bson.D{
			{Key: batchField, Value: batch},
			{Key: "id", Value: id},
			{Key: "ns", Value: ns},
		}},
		{Key: "ok", Value: float64(1)},
	}
}

// sortLess compiles a sort spec ({field: ±1, …}) into a less-comparator over raw documents. Comparison
// is value.Compare; an absent sort field is Missing (ordered per the canonical rank); ties keep
// insertion order via the caller's stable sort (sort tie-break is a documented lib choice).
func sortLess(sortSpec bson.Raw) (func(a, b bson.Raw) bool, error) {
	type key struct {
		path []string
		desc bool
	}
	elems, err := sortSpec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed sort")
	}
	keys := make([]key, 0, len(elems))
	for _, e := range elems {
		dir := intVal(sortSpec, e.Key())
		if dir != 1 && dir != -1 {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "bad sort direction for %q; only 1 and -1 are supported", e.Key())
		}
		keys = append(keys, key{path: strings.Split(e.Key(), "."), desc: dir == -1})
	}
	return func(a, b bson.Raw) bool {
		for _, k := range keys {
			c := value.Compare(multikeySortKey(a, k.path, k.desc), multikeySortKey(b, k.path, k.desc))
			if c == 0 {
				continue
			}
			if k.desc {
				return c > 0
			}
			return c < 0
		}
		return false
	}, nil
}

// multikeySortKey computes a document's sort key for one field path, with mongod's SortKeyGenerator
// (index-key) rules: a missing field is null; an array-valued field contributes its MINIMUM element for
// an ascending sort and its MAXIMUM for a descending one (the multikey rule); an empty array is undefined
// (canonical rank 0 — below null), represented here by value.Missing. A dotted path descends documents
// and expands arrays (collecting a candidate per element). (Two array-valued sort fields in one document
// are "parallel arrays", which mongod rejects — deferred, docs/issues/sort-parallel-arrays.md.)
func multikeySortKey(raw bson.Raw, path []string, desc bool) value.Value {
	rv, err := raw.LookupErr(path[0])
	if err != nil {
		return value.Null{} // missing field → null (mongod extractKeyPart)
	}
	v, derr := value.Decode(rv)
	if derr != nil {
		return value.Null{}
	}
	cands := sortKeyCandidates(v, path[1:])
	best := cands[0]
	for _, c := range cands[1:] {
		cmp := value.Compare(c, best)
		if (!desc && cmp < 0) || (desc && cmp > 0) {
			best = c
		}
	}
	return best
}

// sortKeyCandidates returns the multikey-expanded candidate key values at the remaining path within v
// (always non-empty). A leaf array yields one candidate per element (an empty leaf array → undefined, as
// value.Missing); an array mid-path expands each element under the same remaining path; a missing field
// or a path through a non-document yields null.
func sortKeyCandidates(v value.Value, path []string) []value.Value {
	if len(path) == 0 {
		if arr, ok := v.(value.Array); ok {
			if len(arr) == 0 {
				return []value.Value{value.Missing{}} // empty array → undefined (rank 0)
			}
			out := make([]value.Value, len(arr))
			copy(out, arr)
			return out
		}
		return []value.Value{v}
	}
	switch x := v.(type) {
	case *value.Document:
		fv, found := x.Get(path[0])
		if !found {
			return []value.Value{value.Null{}}
		}
		return sortKeyCandidates(fv, path[1:])
	case value.Array:
		if len(x) == 0 {
			return []value.Value{value.Null{}} // empty array mid-path → no sub-keys → null
		}
		var out []value.Value
		for _, e := range x {
			out = append(out, sortKeyCandidates(e, path)...)
		}
		return out
	default:
		return []value.Value{value.Null{}} // path descends through a scalar → field absent → null
	}
}

// sortDocs stably sorts docs in place by the sort spec.
func sortDocs(docs []bson.Raw, sortSpec bson.Raw) error {
	less, err := sortLess(sortSpec)
	if err != nil {
		return err
	}
	sort.SliceStable(docs, func(i, j int) bool { return less(docs[i], docs[j]) })
	return nil
}

// skipLimit applies skip then limit. limit ≤ 0 means no limit.
func skipLimit(docs []bson.Raw, skip, limit int64) []bson.Raw {
	if skip > 0 {
		if skip >= int64(len(docs)) {
			return nil
		}
		docs = docs[skip:]
	}
	if limit > 0 && limit < int64(len(docs)) {
		docs = docs[:limit]
	}
	return docs
}
