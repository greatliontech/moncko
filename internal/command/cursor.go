package command

import (
	"sync"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

const (
	defaultBatchSize = 101              // find/aggregate default firstBatch document count
	maxBatchBytes    = 16 * 1024 * 1024 // a batch fills until this many cumulative bytes
)

// cursorRegistry holds open cursors — server state shared across connections, under its own lock. A
// cursor id is a positive int64; id 0 in a reply means exhausted / no cursor.
type cursorRegistry struct {
	mu      sync.Mutex
	next    int64
	cursors map[int64]*cursorState
}

type cursorState struct {
	ns        string
	remaining []bson.Raw
}

type firstCursorOptions struct {
	batchSize       int64
	closeAfterFirst bool
}

func newCursorRegistry() *cursorRegistry {
	return &cursorRegistry{cursors: map[int64]*cursorState{}}
}

// register stores a cursor over the remaining documents and returns its (non-zero) id.
func (r *cursorRegistry) register(ns string, docs []bson.Raw) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	id := r.next
	r.cursors[id] = &cursorState{ns: ns, remaining: docs}
	return id
}

// take returns the next batch for cursor id (up to limit documents / maxBatchBytes), its namespace,
// whether the cursor is still alive afterward, and whether the id was found. An exhausted cursor is
// removed.
func (r *cursorRegistry) take(id int64, limit int64) (batch []bson.Raw, ns string, alive, found bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.cursors[id]
	if !ok {
		return nil, "", false, false
	}
	batch, rest := splitBatch(cur.remaining, limit)
	if len(rest) == 0 {
		delete(r.cursors, id)
		return batch, cur.ns, false, true
	}
	cur.remaining = rest
	return batch, cur.ns, true, true
}

// remove drops a cursor, reporting whether it existed.
func (r *cursorRegistry) remove(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.cursors[id]; ok {
		delete(r.cursors, id)
		return true
	}
	return false
}

func (r *cursorRegistry) exists(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.cursors[id]
	return ok
}

// splitBatch returns the first batch (up to limit documents, and up to maxBatchBytes cumulative) and
// the remainder. A negative limit means no document-count cap; zero is an explicit empty batch.
func splitBatch(docs []bson.Raw, limit int64) (batch, rest []bson.Raw) {
	if limit < 0 || limit > int64(len(docs)) {
		limit = int64(len(docs))
	}
	n, bytes := 0, 0
	for int64(n) < limit {
		bytes += len(docs[n])
		if n > 0 && bytes > maxBatchBytes {
			break
		}
		n++
	}
	return docs[:n], docs[n:]
}

// firstCursorReply emits a firstBatch cursor reply for find/aggregate, registering a live cursor only
// when documents remain after the first batch and the command did not request a single batch.
func (d *Dispatcher) firstCursorReply(ns string, docs []bson.Raw, opts firstCursorOptions) bson.D {
	first, rest := splitBatch(docs, opts.batchSize)
	id := int64(0)
	if len(rest) > 0 && !opts.closeAfterFirst {
		id = d.cursors.register(ns, rest)
	}
	return cursorReply("firstBatch", id, ns, first)
}

// cursorReply builds {cursor: {<batchField>: [...], id, ns}, ok: 1}. The batch documents are raw BSON,
// re-emitted verbatim for byte-faithful read paths.
func cursorReply(batchField string, id int64, ns string, docs []bson.Raw) bson.D {
	batch := bson.A{}
	for _, raw := range docs {
		batch = append(batch, raw)
	}
	return cursorBatchReply(batchField, id, ns, batch)
}

// cursorBatchReply builds a cursor reply over already-computed batch documents.
func cursorBatchReply(batchField string, id int64, ns string, batch bson.A) bson.D {
	return bson.D{
		{Key: "cursor", Value: bson.D{
			{Key: batchField, Value: batch},
			{Key: "id", Value: id},
			{Key: "ns", Value: ns},
		}},
		{Key: "ok", Value: float64(1)},
	}
}

// exhaustedCursorReply builds a single-batch cursor reply over computed documents.
func exhaustedCursorReply(batchField, ns string, batch bson.A) bson.D {
	return cursorBatchReply(batchField, 0, ns, batch)
}

// getMore returns the next batch for a cursor: {cursor: {nextBatch, id, ns}, ok}. An unknown or
// exhausted id is CursorNotFound (43).
func (d *Dispatcher) getMore(req *wire.Request) (bson.D, error) {
	id, _, err := intArg(req.Body, req.Command) // the getMore field carries the cursor id
	if err != nil {
		return nil, err
	}
	limit, ok, err := nonNegativeSafeInt64Arg(req.Body, "batchSize")
	if err != nil {
		return nil, err
	}
	if !ok || limit == 0 {
		limit = -1
	}
	if _, hasMaxTimeMS, err := safeInt64Arg(req.Body, "maxTimeMS"); err != nil {
		return nil, err
	} else if hasMaxTimeMS {
		if !d.cursors.exists(id) {
			return nil, mongoerr.CursorNotFound(id)
		}
		return nil, mongoerr.New(mongoerr.CodeBadValue, "cannot set maxTimeMS on getMore command for a non-awaitData cursor")
	}
	batch, ns, alive, found := d.cursors.take(id, limit)
	if !found {
		return nil, mongoerr.CursorNotFound(id)
	}
	newID := int64(0)
	if alive {
		newID = id
	}
	return cursorReply("nextBatch", newID, ns, batch), nil
}

// killCursors releases the listed cursors and reports the outcome.
func (d *Dispatcher) killCursors(req *wire.Request) (bson.D, error) {
	killed, notFound := bson.A{}, bson.A{}
	for _, id := range int64Slice(req.Body, "cursors") {
		if d.cursors.remove(id) {
			killed = append(killed, id)
		} else {
			notFound = append(notFound, id)
		}
	}
	return bson.D{
		{Key: "cursorsKilled", Value: killed},
		{Key: "cursorsNotFound", Value: notFound},
		{Key: "cursorsAlive", Value: bson.A{}},
		{Key: "cursorsUnknown", Value: bson.A{}},
		{Key: "ok", Value: float64(1)},
	}, nil
}
