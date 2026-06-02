package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// count implements the count command: it matches the optional query, applies skip then limit, and
// replies with the number of matching documents as {n, ok}. The matcher is parsed eagerly (parse is
// validation, architecture §3), so a malformed/unknown operator errors before any document is examined
// — even over an empty collection.
//
// limit semantics follow mongod's countParseLimit (count_request.cpp): limit and -limit mean the same
// (the count cap is the absolute value), and limit 0 means unlimited. skip must be non-negative (the
// IDL validator); count's collation/hint are result-relevant options moncko cannot yet honor, so they
// are loud-unimplemented rather than silently ignored.
func (d *Dispatcher) count(req *wire.Request) (bson.D, error) {
	matcher, err := query.Parse(subDoc(req.Body, "query"))
	if err != nil {
		return nil, err
	}
	for _, opt := range []string{"collation", "hint"} {
		if present(req.Body, opt) {
			return nil, mongoerr.Unimplemented("count option " + opt)
		}
	}
	ns := nsOf(req.Body, req.Command)
	docs, err := d.match(ns, matcher)
	if err != nil {
		return nil, err
	}
	limit := intVal(req.Body, "limit")
	if limit < 0 {
		limit = -limit // for counts, limit and -limit mean the same thing (countParseLimit)
	}
	docs = skipLimit(docs, intVal(req.Body, "skip"), limit)
	return bson.D{
		{Key: "n", Value: countN(len(docs))},
		{Key: "ok", Value: float64(1)},
	}, nil
}

// countN renders a count as mongod does (BSONObjBuilder::appendNumber): an int32 when it fits in
// int32, else an int64. Pinning the reply type keeps the {n} field byte-faithful to mongod's.
func countN(n int) any {
	if n >= -2147483648 && n <= 2147483647 {
		return int32(n)
	}
	return int64(n)
}
