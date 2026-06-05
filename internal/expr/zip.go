package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// $zip ({inputs, useLongestLength?, defaults?}), grounded in expression.cpp r8.0.23. Transposes parallel
// arrays: row r of the output is [inputs[0][r], inputs[1][r], ...]. A nullish input yields null; a
// non-array input is 34468. The output length is the longest input (useLongestLength: true) or the
// shortest (default false); a row past an input's end takes that input's default (null if none), and the
// defaults are evaluated only when the inputs differ in length (mongod's evaluate).

type zipExpr struct {
	inputs           []Expr
	defaults         []Expr // empty, or exactly one per input
	useLongestLength bool
}

func (*zipExpr) isExpr() {}

func (e *zipExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arrays := make([]value.Array, len(e.inputs))
	minLen, maxLen := 0, 0
	for i, in := range e.inputs {
		v, err := in.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeZipInputNonArray,
				"$zip found a non-array expression in input: %s", typeName(v))
		}
		arrays[i] = arr
		switch {
		case i == 0:
			minLen, maxLen = len(arr), len(arr)
		case len(arr) < minLen:
			minLen = len(arr)
		case len(arr) > maxLen:
			maxLen = len(arr)
		}
	}
	defs := make(value.Array, len(e.inputs))
	for i := range defs {
		defs[i] = value.Null{}
	}
	if minLen != maxLen { // defaults are evaluated only when the inputs differ in length
		for i, d := range e.defaults {
			dv, err := d.Eval(ctx)
			if err != nil {
				return nil, err
			}
			if value.IsMissing(dv) {
				dv = value.Null{} // a missing value cannot be an array element
			}
			defs[i] = dv
		}
	}
	outLen := minLen
	if e.useLongestLength {
		outLen = maxLen
	}
	out := make(value.Array, 0, outLen)
	for row := 0; row < outLen; row++ {
		child := make(value.Array, len(arrays))
		for col := range arrays {
			if row < len(arrays[col]) {
				child[col] = arrays[col][row]
			} else {
				child[col] = defs[col]
			}
		}
		out = append(out, child)
	}
	return out, nil
}

func (e *zipExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.inputs); err != nil {
		return nil, err
	}
	if err := optimizeKids(e.defaults); err != nil {
		return nil, err
	}
	return e, nil
}

func parseZip(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeZipNotObject, "$zip only supports an object as an argument, found %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $zip object")
	}
	var inputs, defaults []Expr
	useLongest := false
	for _, el := range elems {
		switch el.Key() {
		case "inputs":
			subs, err := zipSubExprs(el.Value(), pc, mongoerr.CodeZipInputsNotArray, "inputs")
			if err != nil {
				return nil, err
			}
			inputs = subs
		case "defaults":
			subs, err := zipSubExprs(el.Value(), pc, mongoerr.CodeZipDefaultsNotArray, "defaults")
			if err != nil {
				return nil, err
			}
			defaults = subs
		case "useLongestLength":
			if el.Value().Type != bson.TypeBoolean {
				return nil, mongoerr.Newf(mongoerr.CodeZipUseLongestNotBool, "useLongestLength must be a bool, found %s", el.Value().Type.String())
			}
			useLongest = el.Value().Boolean()
		default:
			return nil, mongoerr.Newf(mongoerr.CodeZipUnknownArg, "$zip found an unknown argument: %s", el.Key())
		}
	}
	if len(inputs) == 0 {
		return nil, mongoerr.New(mongoerr.CodeZipNoInputs, "$zip requires at least one input array")
	}
	if !useLongest && len(defaults) > 0 {
		return nil, mongoerr.New(mongoerr.CodeZipDefaultsNoLongest, "cannot specify defaults unless useLongestLength is true")
	}
	if len(defaults) > 0 && len(defaults) != len(inputs) {
		return nil, mongoerr.New(mongoerr.CodeZipDefaultsLenMismatch, "defaults and inputs must have the same length")
	}
	return &zipExpr{inputs: inputs, defaults: defaults, useLongestLength: useLongest}, nil
}

// zipSubExprs parses an "inputs"/"defaults" array-of-expressions, with code for a non-array value.
func zipSubExprs(rv bson.RawValue, pc *parseCtx, notArray mongoerr.Code, field string) ([]Expr, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.Newf(notArray, "%s must be an array of expressions, found %s", field, rv.Type.String())
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $zip "+field)
	}
	out := make([]Expr, 0, len(elems))
	for _, el := range elems {
		sub, err := parseOperand(el.Value(), pc)
		if err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, nil
}
