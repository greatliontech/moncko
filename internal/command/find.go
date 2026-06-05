package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/pipeline"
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
	var proj pipeline.RawStage
	if p := subDoc(req.Body, "projection"); p != nil {
		proj, err = pipeline.ParseFindProjection(p)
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
		if err := pipeline.SortDocs(docs, sortSpec); err != nil {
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
		if docs, err = proj(docs); err != nil {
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
