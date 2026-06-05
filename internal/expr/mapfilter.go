package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// $map, $filter, and $reduce (expression.cpp r8.0.23). Each introduces loop variable(s): $map/$filter a
// single $$<as> (default $$this), $reduce the pair $$this (element) and $$value (accumulator). They
// extend the parse-time variable scope and eval-time EvalCtx binding that $let established. All force the
// classic engine (sbeCompatibility=notCompatible in mongod), so their classic argument-error codes hold
// on the aggregate path too; the differential pins them either way.

// loopVarName resolves the 'as' loop-variable name: absent → "this"; a non-string 'as' is mongod's
// BSONElement::str() empty string (which then fails validation). The name is validated for user write
// (validateVarName → FailedToParse 9), exactly as mongod does even for the "this" default.
func loopVarName(asRV bson.RawValue, have bool) (string, error) {
	varName := "this"
	if have {
		if s, ok := asRV.StringValueOK(); ok {
			varName = s
		} else {
			varName = "" // non-string 'as' → empty (BSONElement::str()), fails validateVarName
		}
	}
	if err := validateVarName(varName); err != nil {
		return "", err
	}
	return varName, nil
}

// --- $map ({input, as?, in}) ---

type mapExpr struct {
	input   Expr
	varName string
	in      Expr
}

func (*mapExpr) isExpr() {}

func (e *mapExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(inputVal) {
		return value.Null{}, nil
	}
	arr, ok := inputVal.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeMapInputNotArray,
			"input to $map must be an array not %s", typeName(inputVal))
	}
	if len(arr) == 0 {
		return arr, nil // empty input returned as-is
	}
	out := make(value.Array, 0, len(arr))
	for _, elem := range arr {
		v, err := e.in.Eval(ctx.withVar(e.varName, elem))
		if err != nil {
			return nil, err
		}
		if value.IsMissing(v) {
			v = value.Null{} // mongod: can't insert a missing value into an array
		}
		out = append(out, v)
	}
	return out, nil
}

// Optimize mirrors ExpressionMap::optimize: optimize the children, never constant-fold the whole node
// (mongod leaves a constant $input unfolded — the "TODO handle when _input is constant").
func (e *mapExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	body, err := e.in.Optimize()
	if err != nil {
		return nil, err
	}
	e.in = body
	return e, nil
}

func parseMap(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeMapNotObject, "$map only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $map object")
	}
	var inputRV, asRV, inRV bson.RawValue
	var haveInput, haveAs, haveIn bool
	for _, el := range elems {
		switch el.Key() {
		case "input":
			inputRV, haveInput = el.Value(), true
		case "as":
			asRV, haveAs = el.Value(), true
		case "in":
			inRV, haveIn = el.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeMapUnknownArg, "Unrecognized parameter to $map: %s", el.Key())
		}
	}
	if !haveInput {
		return nil, mongoerr.New(mongoerr.CodeMapMissingInput, "Missing 'input' parameter to $map")
	}
	if !haveIn {
		return nil, mongoerr.New(mongoerr.CodeMapMissingIn, "Missing 'in' parameter to $map")
	}
	input, err := parseOperand(inputRV, pc) // 'input' sees only outer variables
	if err != nil {
		return nil, err
	}
	varName, err := loopVarName(asRV, haveAs) // validated after input is parsed (mongod order)
	if err != nil {
		return nil, err
	}
	body, err := parseOperand(inRV, pc.withVar(varName)) // 'in' sees the loop variable
	if err != nil {
		return nil, err
	}
	return &mapExpr{input: input, varName: varName, in: body}, nil
}

// --- $filter ({input, as?, cond, limit?}) ---

type filterExpr struct {
	input   Expr
	varName string
	cond    Expr
	limit   Expr // nil when absent
}

func (*filterExpr) isExpr() {}

func (e *filterExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(inputVal) {
		return value.Null{}, nil
	}
	arr, ok := inputVal.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFilterInputNotArray,
			"input to $filter must be an array not %s", typeName(inputVal))
	}
	if len(arr) == 0 {
		return arr, nil // empty input returned as-is (before limit is evaluated, as mongod does)
	}
	limit := -1 // -1 = limit-less
	if e.limit != nil {
		lv, err := e.limit.Eval(ctx) // 'limit' sees only outer variables (no loop var)
		if err != nil {
			return nil, err
		}
		if !isNullish(lv) { // a nullish limit is limit-less
			n, ok := value.Integral32(lv)
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeFilterLimitNotInt,
					"$filter: limit must be represented as a 32-bit integral value")
			}
			if n <= 0 {
				return nil, mongoerr.New(mongoerr.CodeFilterLimitNotPos,
					"$filter: limit must be greater than 0")
			}
			limit = int(n)
		}
	}
	out := value.Array{}
	for _, elem := range arr {
		cv, err := e.cond.Eval(ctx.withVar(e.varName, elem))
		if err != nil {
			return nil, err
		}
		if value.CoerceToBool(cv) {
			out = append(out, elem)
			if limit > 0 {
				if limit--; limit == 0 {
					break // reached the limit's worth of matches
				}
			}
		}
	}
	return out, nil
}

func (e *filterExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	cond, err := e.cond.Optimize()
	if err != nil {
		return nil, err
	}
	e.cond = cond
	if e.limit != nil {
		lim, err := e.limit.Optimize()
		if err != nil {
			return nil, err
		}
		e.limit = lim
	}
	return e, nil
}

func parseFilter(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeFilterNotObject, "$filter only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $filter object")
	}
	var inputRV, asRV, condRV, limitRV bson.RawValue
	var haveInput, haveAs, haveCond, haveLimit bool
	for _, el := range elems {
		switch el.Key() {
		case "input":
			inputRV, haveInput = el.Value(), true
		case "as":
			asRV, haveAs = el.Value(), true
		case "cond":
			condRV, haveCond = el.Value(), true
		case "limit":
			limitRV, haveLimit = el.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeFilterUnknownArg, "Unrecognized parameter to $filter: %s", el.Key())
		}
	}
	if !haveInput {
		return nil, mongoerr.New(mongoerr.CodeFilterMissingInput, "Missing 'input' parameter to $filter")
	}
	if !haveCond {
		return nil, mongoerr.New(mongoerr.CodeFilterMissingCond, "Missing 'cond' parameter to $filter")
	}
	input, err := parseOperand(inputRV, pc) // 'input' sees only outer variables
	if err != nil {
		return nil, err
	}
	varName, err := loopVarName(asRV, haveAs)
	if err != nil {
		return nil, err
	}
	cond, err := parseOperand(condRV, pc.withVar(varName)) // 'cond' sees the loop variable
	if err != nil {
		return nil, err
	}
	var limit Expr
	if haveLimit {
		if limit, err = parseOperand(limitRV, pc); err != nil { // 'limit' sees only outer variables
			return nil, err
		}
	}
	return &filterExpr{input: input, varName: varName, cond: cond, limit: limit}, nil
}

// --- $reduce ({input, initialValue, in}) ---

type reduceExpr struct {
	input   Expr
	initial Expr
	in      Expr // sees $$this (the current element) and $$value (the accumulator)
}

func (*reduceExpr) isExpr() {}

func (e *reduceExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inputVal, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(inputVal) {
		return value.Null{}, nil
	}
	arr, ok := inputVal.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeReduceInputNotArray,
			"$reduce requires that 'input' be an array, found: %s", typeName(inputVal))
	}
	acc, err := e.initial.Eval(ctx) // 'initialValue' sees only outer variables
	if err != nil {
		return nil, err
	}
	for _, elem := range arr {
		acc, err = e.in.Eval(ctx.withVar("this", elem).withVar("value", acc))
		if err != nil {
			return nil, err
		}
	}
	return acc, nil // empty input → initialValue unchanged
}

// Optimize mirrors ExpressionReduce::optimize: optimize the children, never constant-fold the whole node
// ('in' references $$this/$$value, so it is never constant anyway).
func (e *reduceExpr) Optimize() (Expr, error) {
	in, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = in
	initial, err := e.initial.Optimize()
	if err != nil {
		return nil, err
	}
	e.initial = initial
	body, err := e.in.Optimize()
	if err != nil {
		return nil, err
	}
	e.in = body
	return e, nil
}

func parseReduce(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeReduceNotObject, "$reduce requires an object as an argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $reduce object")
	}
	var inputRV, initRV, inRV bson.RawValue
	var haveInput, haveInit, haveIn bool
	for _, el := range elems {
		switch el.Key() {
		case "input":
			inputRV, haveInput = el.Value(), true
		case "initialValue":
			initRV, haveInit = el.Value(), true
		case "in":
			inRV, haveIn = el.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeReduceUnknownArg, "$reduce found an unknown argument: %s", el.Key())
		}
	}
	if !haveInput {
		return nil, mongoerr.New(mongoerr.CodeReduceMissingInput, "$reduce requires 'input' to be specified")
	}
	if !haveInit {
		return nil, mongoerr.New(mongoerr.CodeReduceMissingInit, "$reduce requires 'initialValue' to be specified")
	}
	if !haveIn {
		return nil, mongoerr.New(mongoerr.CodeReduceMissingIn, "$reduce requires 'in' to be specified")
	}
	input, err := parseOperand(inputRV, pc) // 'input' sees only outer variables
	if err != nil {
		return nil, err
	}
	initial, err := parseOperand(initRV, pc) // 'initialValue' sees only outer variables
	if err != nil {
		return nil, err
	}
	body, err := parseOperand(inRV, pc.withVar("this").withVar("value")) // 'in' sees $$this and $$value
	if err != nil {
		return nil, err
	}
	return &reduceExpr{input: input, initial: initial, in: body}, nil
}
