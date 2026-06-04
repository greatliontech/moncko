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
		proj, err = parseProject(p, true, nil) // find projections have no correlated variables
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
	skip, _, err := intArg(req.Body, "skip")
	if err != nil {
		return nil, err
	}
	limit, _, err := intArg(req.Body, "limit")
	if err != nil {
		return nil, err
	}
	docs = skipLimit(docs, skip, limit)
	if proj != nil { // projection applies after sort/skip/limit, to the result documents
		if docs, err = proj.stage(docs); err != nil {
			return nil, err
		}
	}

	firstLimit, err := batchLimit(req.Body)
	if err != nil {
		return nil, err
	}
	first, rest := splitBatch(docs, firstLimit)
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

// sortLess compiles a sort spec ({field: ±1, …}) into a less-comparator over raw documents and a
// parallel-array pre-check. Comparison is value.Compare; an absent sort field is Missing (ordered per
// the canonical rank); ties keep insertion order via the caller's stable sort (sort tie-break is a
// documented lib choice). The check (value.KeyTuples) rejects a document whose sort fields reach two
// distinct arrays before any comparison — a bool comparator cannot raise, so it is a separate pass run
// by every caller over the documents being sorted.
func sortLess(sortSpec bson.Raw) (func(a, b bson.Raw) bool, func([]bson.Raw) *mongoerr.CommandError, error) {
	elems, err := sortSpec.Elements()
	if err != nil {
		return nil, nil, mongoerr.New(mongoerr.CodeBadValue, "malformed sort")
	}
	paths := make([][]string, 0, len(elems))
	desc := make([]bool, 0, len(elems))
	for _, e := range elems {
		dir, _, err := intArg(sortSpec, e.Key())
		if err != nil {
			return nil, nil, err
		}
		if dir != 1 && dir != -1 {
			return nil, nil, mongoerr.Newf(mongoerr.CodeBadValue, "bad sort direction for %q; only 1 and -1 are supported", e.Key())
		}
		paths = append(paths, strings.Split(e.Key(), "."))
		desc = append(desc, dir == -1)
	}
	less := func(a, b bson.Raw) bool {
		return lessTuple(sortKeyTuple(a, paths, desc), sortKeyTuple(b, paths, desc), desc)
	}
	check := func(docs []bson.Raw) *mongoerr.CommandError {
		if len(paths) < 2 { // a single sort field can never conflict with itself
			return nil
		}
		for _, raw := range docs {
			doc, derr := value.FromRaw(raw)
			if derr != nil {
				continue
			}
			if _, parallel := value.KeyTuples(doc, paths); parallel {
				return mongoerr.New(mongoerr.CodeBadValue, "cannot sort with keys that are parallel arrays")
			}
		}
		return nil
	}
	return less, check, nil
}

// sortKeyTuple computes a document's sort key under mongod's SortKeyGenerator: the MINIMUM multikey index
// key for the sort pattern, ordered by each field's direction. Ascending picks the smallest element of an
// array-valued field, descending the largest; fields sharing one array prefix are correlated (the key is
// a whole tuple from one array element, not per-field minima — value.KeyTuples). A missing field is null;
// an empty array is undefined (rank 0, below null). A parallel-array document is rejected by sortLess's
// pre-check before any comparison, so the parallel/empty fallback to an all-null key is never reached.
func sortKeyTuple(raw bson.Raw, paths [][]string, desc []bool) []value.Value {
	doc, err := value.FromRaw(raw)
	if err != nil {
		return nullTuple(len(paths))
	}
	tuples, parallel := value.KeyTuples(doc, paths)
	if parallel || len(tuples) == 0 {
		return nullTuple(len(paths))
	}
	best := tuples[0]
	for _, t := range tuples[1:] {
		if lessTuple(t, best, desc) {
			best = t
		}
	}
	return best
}

func nullTuple(n int) []value.Value {
	t := make([]value.Value, n)
	for i := range t {
		t[i] = value.Null{}
	}
	return t
}

// lessTuple reports whether sort key a sorts before b under the per-field directions: the first differing
// component decides (ascending value.Compare < 0, descending > 0).
func lessTuple(a, b []value.Value, desc []bool) bool {
	for i := range a {
		c := value.Compare(a[i], b[i])
		if c == 0 {
			continue
		}
		if desc[i] {
			return c > 0
		}
		return c < 0
	}
	return false
}

// sortDocs stably sorts docs in place by the sort spec; a parallel-array document errors before sorting.
func sortDocs(docs []bson.Raw, sortSpec bson.Raw) error {
	less, check, err := sortLess(sortSpec)
	if err != nil {
		return err
	}
	if ce := check(docs); ce != nil {
		return ce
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
