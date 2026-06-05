package expr

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Object expressions ($mergeObjects/$objectToArray/$arrayToObject), grounded in expression.cpp r8.0.23
// and accumulator_merge_objects.cpp. These are the EXPRESSION forms — $mergeObjects is distinct from
// the $group accumulator (and the expression form uses the classic 40400, not the accumulator's SBE
// 5911200). All argument-error codes are the classic ones and verified identical on the SBE aggregate
// path (probe). A Missing field value is mongod's dropped/absent field: $mergeObjects and $objectToArray
// both ignore it (null and undefined are kept), so moncko's tombstone is skipped, never emitted.

// --- $mergeObjects (variadic) ---

type mergeObjectsExpr struct{ args []Expr }

func (*mergeObjectsExpr) isExpr() {}

func (e *mergeObjectsExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	out := value.NewDocument()
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			continue // a nullish argument is skipped (not an error, unlike $concatArrays)
		}
		doc, ok := v.(*value.Document)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeMergeObjectsExprNonObj,
				"$mergeObjects requires object inputs, but input is of type %s", typeName(v))
		}
		for k, fv := range doc.All() {
			if value.IsMissing(fv) {
				continue // ignore missing values only; null/undefined are kept and overwrite
			}
			out.Set(k, fv) // later fields win, first-occurrence position (MutableDocument::setField)
		}
	}
	return out, nil
}

func (e *mergeObjectsExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $objectToArray (arity 1) ---

type objectToArrayExpr struct{ args []Expr }

func (*objectToArrayExpr) isExpr() {}

func (e *objectToArrayExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	doc, ok := v.(*value.Document)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeObjectToArrayNonDoc,
			"$objectToArray requires a document input, found: %s", typeName(v))
	}
	out := value.Array{}
	for k, fv := range doc.All() {
		if value.IsMissing(fv) {
			continue // a tombstone is a dropped/absent field — not emitted (probe-confirmed)
		}
		kv := value.NewDocument()
		kv.Set("k", value.Str(k))
		kv.Set("v", fv)
		out = append(out, kv)
	}
	return out, nil
}

func (e *objectToArrayExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $arrayToObject (arity 1) ---

type arrayToObjectExpr struct{ args []Expr }

func (*arrayToObjectExpr) isExpr() {}

func (e *arrayToObjectExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	arr, ok := v.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeArrayToObjectNonArray,
			"$arrayToObject requires an array input, found: %s", typeName(v))
	}
	out := value.NewDocument()
	if len(arr) == 0 {
		return out, nil // empty array → empty document
	}
	// The FIRST element fixes the format for the whole array; mixing is rejected.
	arrayFormat := false
	switch arr[0].(type) {
	case value.Array:
		arrayFormat = true
	case *value.Document:
		arrayFormat = false
	default:
		return nil, mongoerr.Newf(mongoerr.CodeArrayToObjectBadFormat,
			"Unrecognised input type format for $arrayToObject: %s", typeName(arr[0]))
	}
	for _, elem := range arr {
		key, val, err := arrayToObjectPair(elem, arrayFormat)
		if err != nil {
			return nil, err
		}
		out.Set(key, val) // duplicate keys: last value wins (output[key] = value)
	}
	return out, nil
}

// arrayToObjectPair extracts the (key, value) of one $arrayToObject element under the established
// format (a [key, val] 2-array or a {k, v} 2-field object), with mongod's per-format error codes.
func arrayToObjectPair(elem value.Value, arrayFormat bool) (string, value.Value, error) {
	if arrayFormat {
		pair, ok := elem.(value.Array)
		if !ok {
			return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectInconsistArr,
				"$arrayToObject requires a consistent input format. Elements must all be arrays or all be objects. Array was detected, now found: %s", typeName(elem))
		}
		if len(pair) != 2 {
			return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectArrSize,
				"$arrayToObject requires an array of size 2 arrays, found array of size: %d", len(pair))
		}
		keyV, ok := pair[0].(value.Str)
		if !ok {
			return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectArrKeyType,
				"$arrayToObject requires an array of key-value pairs, where the key must be of type string. Found key type: %s", typeName(pair[0]))
		}
		key := string(keyV)
		if strings.IndexByte(key, 0) >= 0 {
			return "", nil, mongoerr.New(mongoerr.CodeArrayToObjectArrKeyNul, "Key field cannot contain an embedded null byte")
		}
		return key, pair[1], nil
	}
	obj, ok := elem.(*value.Document)
	if !ok {
		return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectInconsistObj,
			"$arrayToObject requires a consistent input format. Elements must all be arrays or all be objects. Object was detected, now found: %s", typeName(elem))
	}
	// mongod's computeSize() counts the frozen document's fields — a tombstone (missing) field is a
	// dropped/absent field, so it is not counted (matches an object literal with a $$REMOVE field).
	n := 0
	for _, fv := range obj.All() {
		if !value.IsMissing(fv) {
			n++
		}
	}
	if n != 2 {
		return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectObjKeyCount,
			"$arrayToObject requires an object keys of 'k' and 'v'. Found incorrect number of keys: %d", n)
	}
	keyVal, hasK := obj.Get("k")
	val, hasV := obj.Get("v")
	if !hasK || !hasV || value.IsMissing(keyVal) || value.IsMissing(val) {
		return "", nil, mongoerr.New(mongoerr.CodeArrayToObjectObjMissingKV,
			"$arrayToObject requires an object with keys 'k' and 'v'. Missing either or both keys")
	}
	keyV, ok := keyVal.(value.Str)
	if !ok {
		return "", nil, mongoerr.Newf(mongoerr.CodeArrayToObjectObjKeyType,
			"$arrayToObject requires an object with keys 'k' and 'v', where the value of 'k' must be of type string. Found type: %s", typeName(keyVal))
	}
	key := string(keyV)
	if strings.IndexByte(key, 0) >= 0 {
		return "", nil, mongoerr.New(mongoerr.CodeArrayToObjectObjKeyNul, "Key field cannot contain an embedded null byte")
	}
	return key, val, nil
}

func (e *arrayToObjectExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- parsing (dispatched from parseExprOp) ---

func parseMergeObjects(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &mergeObjectsExpr{args: args}, nil // variadic; no args → empty document
}

func parseObjectToArray(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$objectToArray", 1, len(args))
	}
	return &objectToArrayExpr{args: args}, nil
}

func parseArrayToObject(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$arrayToObject", 1, len(args))
	}
	return &arrayToObjectExpr{args: args}, nil
}
