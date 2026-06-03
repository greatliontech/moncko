package expr

import (
	"math/rand/v2"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// rand.go — $rand (ExpressionRandom, expression.cpp): a non-deterministic operator yielding a uniform
// double in [kMinValue, kMaxValue) = [0.0, 1.0). Its argument must be an EMPTY object (an empty array
// is also accepted — BSONElement::Obj() treats an array as a BSONObj, and [] is empty). A non-empty
// object/array is 3040501; anything that is not an object/array is the generic 10065 from Obj()'s
// embeddedObjectUserCheck. mongod marks $rand SBE-incompatible (the whole pipeline runs classic) and
// its optimize() returns the node unchanged, so it is never constant-folded — each evaluation draws a
// fresh value. moncko has a single engine, so only the per-evaluation, never-folded semantics matter.
//
// (mongod also rejects $rand inside a collection validator with 3040500; moncko loud-fails the create
// 'validator' option before any expression is parsed, so that guard has no reachable path here.)

// parseRand builds the node for {$rand: {}} (or {$rand: []}), enforcing the empty-argument rule.
func parseRand(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	var raw bson.Raw
	switch rv.Type {
	case bson.TypeEmbeddedDocument:
		raw, _ = rv.DocumentOK()
	case bson.TypeArray:
		a, _ := rv.ArrayOK()
		raw = bson.Raw(a)
	default:
		// BSONElement::Obj() on a non-object/array raises 10065 (embeddedObjectUserCheck). The field
		// name in mongod's message is the operator key, "$rand".
		return nil, mongoerr.Newf(mongoerr.CodeExpectedObject, "invalid parameter: expected an object (%s)", "$rand")
	}
	elems, err := raw.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $rand argument")
	}
	if len(elems) != 0 {
		return nil, mongoerr.New(mongoerr.CodeRandArgs, "$rand does not currently accept arguments")
	}
	return &randExpr{}, nil
}

// randExpr is $rand. It holds no children; each Eval draws a fresh uniform double in [0, 1).
type randExpr struct{}

func (*randExpr) isExpr() {}

func (*randExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	return value.Double(rand.Float64()), nil // rand/v2.Float64 is in [0.0, 1.0) and concurrency-safe
}

// Optimize returns the node unchanged: $rand is non-deterministic and must NOT be constant-folded
// (ExpressionRandom::optimize returns this), so it is re-evaluated for every document.
func (r *randExpr) Optimize() (Expr, error) { return r, nil }
