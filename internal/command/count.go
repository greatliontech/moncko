package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// count implements the count command: it matches the optional query, applies skip then limit, and
// replies with the number of matching documents as {n, ok}. The matcher is parsed eagerly (parse is
// validation, architecture §3), so a malformed/unknown operator errors before any document is examined
// — even over an empty collection.
//
// limit semantics follow MongoDB 8.0: limit and -limit mean the same
// (the count cap is the absolute value), and limit 0 means unlimited. skip must be non-negative
// (MongoDB 8.0 rejects a negative skip). collation is result-relevant and not yet honored, so it is loud-unimplemented; hint
// only selects a plan, so it is validated (a hint to no existing index is BadValue) and then ignored.
func (d *Dispatcher) count(req *wire.Request) (bson.D, error) {
	// MongoDB 8.0 validates limit and skip while deserializing the command — before the query is parsed
	// into a matcher — so a malformed limit/skip outranks a malformed query.
	limit, _, err := countLimit(req.Body)
	if err != nil {
		return nil, err
	}
	if limit == -1<<63 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "limit value for count cannot be min long")
	}
	if limit < 0 {
		limit = -limit // for counts, limit and -limit mean the same thing (countParseLimit)
	}
	skip, _, err := nonNegativeSafeInt64Arg(req.Body, "skip")
	if err != nil {
		return nil, err
	}
	matcher, err := query.Parse(subDoc(req.Body, "query"))
	if err != nil {
		return nil, err
	}
	if err := rejectUnsupportedCommandOptions(req.Body, "count"); err != nil {
		return nil, err
	}
	ns := nsOf(req.Body, req.Command)
	if ce := d.validateHint(ns, req.Body.Lookup("hint")); ce != nil {
		return nil, ce
	}
	docs, err := d.match(ns, matcher)
	if err != nil {
		return nil, err
	}
	docs = skipLimit(docs, skip, limit)
	return bson.D{
		{Key: "n", Value: countN(len(docs))},
		{Key: "ok", Value: float64(1)},
	}, nil
}

// countLimit parses count's `limit`, matching MongoDB 8.0's countParseLimit: a non-number is BadValue, a
// non-integral / NaN / out-of-range number is FailedToParse, and an integral NumberDecimal is accepted
// (parseIntegerElementToLong). An absent limit is (0, false, nil); limit and -limit mean the same, so the
// abs and min-long rules are the caller's.
func countLimit(body bson.Raw) (int64, bool, error) {
	rv, err := body.LookupErr("limit")
	if err != nil {
		return 0, false, nil
	}
	v, derr := value.Decode(rv)
	if derr != nil || !v.Type().IsNumeric() {
		return 0, true, mongoerr.New(mongoerr.CodeBadValue, "limit value is not a valid number")
	}
	n, ok := value.Integral64(v)
	if !ok {
		return 0, true, mongoerr.New(mongoerr.CodeFailedToParse, "Expected an integer for the count limit")
	}
	return n, true, nil
}

// countN renders a count as MongoDB 8.0 does: an int32 when it fits in
// int32, else an int64. Pinning the reply type keeps the {n} field byte-faithful to mongod's.
func countN(n int) any {
	if n >= -2147483648 && n <= 2147483647 {
		return int32(n)
	}
	return int64(n)
}
