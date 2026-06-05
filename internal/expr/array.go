package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Array expressions, grounded in expression.cpp r8.0.23: the accessors ($size/$arrayElemAt/$first/$last),
// membership/concat ($concatArrays/$in/$anyElementTrue/$allElementsTrue), and the manipulation/search
// ops ($reverseArray/$slice/$indexOfArray). These are the EXPRESSION forms — distinct from the $size
// query operator and the $first/$last $group accumulators (separate nodes). Null/missing propagation and
// the argument-error codes are pinned by the differential; the classic codes match mongod's SBE
// aggregate path too (probe-verified — unlike $switch, these share their codes across engines).
// $indexOfArray's search uses the value comparator (value.Equal — cross-type numeric).

// typeName is the BSON type alias for an error message; a Missing value renders as "missing" (mongod's
// typeName(EOO)). Messages are non-contractual — only the code is compared — so this is for fidelity.
func typeName(v value.Value) string {
	if value.IsMissing(v) {
		return "missing"
	}
	return v.Type().Name()
}

// --- $size (arity 1) ---

type sizeExpr struct{ args []Expr }

func (*sizeExpr) isExpr() {}

func (e *sizeExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := v.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSizeNonArray,
			"The argument to $size must be an array, but was of type: %s", typeName(v))
	}
	return value.IntOrLong(int64(len(arr))), nil
}

func (e *sizeExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $arrayElemAt (arity 2) / $first / $last (arity 1) ---

type arrayElemAtExpr struct {
	op   string // "$arrayElemAt" / "$first" / "$last" (for the op name in the error message)
	args []Expr // [array, index] for $arrayElemAt; [array] for $first/$last
}

func (*arrayElemAtExpr) isExpr() {}

func (e *arrayElemAtExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	array, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	var idx value.Value
	switch e.op {
	case "$first":
		idx = value.Int32(0) // $first ≡ $arrayElemAt:[<array>, 0]
	case "$last":
		idx = value.Int32(-1) // $last ≡ $arrayElemAt:[<array>, -1]
	default:
		if idx, err = e.args[1].Eval(ctx); err != nil {
			return nil, err
		}
	}
	return arrayElemAt(e.op, len(e.args), array, idx)
}

func (e *arrayElemAtExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// arrayElemAt is mongod's shared accessor (expression.cpp arrayElemAt): a null/missing array OR index
// yields null; a non-array array argument is 28689, a non-numeric index 28690, an index not exactly
// representable as a 32-bit integer 28691; a negative index counts from the end; any out-of-range
// index (positive too-large or negative-too-large) yields missing.
func arrayElemAt(opName string, arity int, array, idx value.Value) (value.Value, error) {
	if isNullish(array) || isNullish(idx) {
		return value.Null{}, nil
	}
	arr, ok := array.(value.Array)
	if !ok {
		which := "first argument"
		if arity == 1 {
			which = "argument"
		}
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtNonArray,
			"%s's %s must be an array, but is %s", opName, which, typeName(array))
	}
	if !value.IsNumeric(idx) {
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtIdxType,
			"%s's second argument must be a numeric value, but is %s", opName, typeName(idx))
	}
	i, ok := value.Integral32(idx)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeArrayElemAtIdxInt,
			"%s's second argument must be representable as a 32-bit integer: %v", opName, value.CoerceToDouble(idx))
	}
	n := int64(len(arr))
	if i < 0 {
		if -i > n {
			return value.Missing{}, nil // negative index past the front → missing
		}
		i = n + i
	}
	if i >= n {
		return value.Missing{}, nil // positive index past the end → missing
	}
	return arr[i], nil
}

// --- $concatArrays (variadic) ---

type concatArraysExpr struct{ args []Expr }

func (*concatArraysExpr) isExpr() {}

func (e *concatArraysExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	out := value.Array{}
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil // left-to-right short-circuit: any nullish argument → null
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeConcatArraysNonArray,
				"$concatArrays only supports arrays, not %s", typeName(v))
		}
		out = append(out, arr...)
	}
	return out, nil
}

func (e *concatArraysExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $in (arity 2: [value, array]) ---

type inExpr struct{ args []Expr }

func (*inExpr) isExpr() {}

func (e *inExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arg, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arrVal, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := arrVal.(value.Array)
	if !ok { // no nullish handling: a null/missing second argument is the 40081 error, not false
		return nil, mongoerr.Newf(mongoerr.CodeInSecondArgNonArray,
			"$in requires an array as a second argument, found: %s", typeName(arrVal))
	}
	for _, el := range arr {
		if value.Equal(arg, el) { // exact value equality (default binary comparator), not the matcher's traversal
			return value.Bool(true), nil
		}
	}
	return value.Bool(false), nil
}

func (e *inExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $anyElementTrue / $allElementsTrue (arity 1) ---

type elementsTrueExpr struct {
	all  bool // true → $allElementsTrue; false → $anyElementTrue
	args []Expr
}

func (*elementsTrueExpr) isExpr() {}

func (e *elementsTrueExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arr, ok := v.(value.Array)
	if !ok { // no nullish handling: a null/missing argument is the 17040/17041 error
		code := mongoerr.CodeAnyElementNonArray
		name := "$anyElementTrue"
		if e.all {
			code, name = mongoerr.CodeAllElementsNonArray, "$allElementsTrue"
		}
		return nil, mongoerr.Newf(code, "%s's argument must be an array, but is %s", name, typeName(v))
	}
	for _, el := range arr {
		if value.CoerceToBool(el) != e.all { // $any: stop on truthy→true; $all: stop on falsy→false
			return value.Bool(!e.all), nil
		}
	}
	return value.Bool(e.all), nil // $any exhausted→false; $all exhausted→true
}

func (e *elementsTrueExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- parsing (dispatched from parseExprOp) ---

func parseSize(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$size", 1, len(args))
	}
	return &sizeExpr{args: args}, nil
}

func parseArrayElemAt(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$arrayElemAt", 2, len(args))
	}
	return &arrayElemAtExpr{op: "$arrayElemAt", args: args}, nil
}

func parseFirstLast(op string, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr(op, 1, len(args))
	}
	return &arrayElemAtExpr{op: op, args: args}, nil
}

func parseConcatArrays(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &concatArraysExpr{args: args}, nil // variadic; no args → empty array
}

func parseIn(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$in", 2, len(args))
	}
	return &inExpr{args: args}, nil
}

func parseElementsTrue(all bool, op string, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr(op, 1, len(args))
	}
	return &elementsTrueExpr{all: all, args: args}, nil
}

// --- $reverseArray (arity 1) ---

type reverseArrayExpr struct{ args []Expr }

func (*reverseArrayExpr) isExpr() {}

func (e *reverseArrayExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(v) {
		return value.Null{}, nil
	}
	arr, ok := v.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeReverseArrayNonArray,
			"The argument to $reverseArray must be an array, but was of type: %s", typeName(v))
	}
	out := make(value.Array, len(arr))
	for i, x := range arr {
		out[len(arr)-1-i] = x
	}
	return out, nil
}

func (e *reverseArrayExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $slice (arity 2 or 3) ---

type sliceExpr struct{ args []Expr }

func (*sliceExpr) isExpr() {}

func (e *sliceExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arrV, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	arg2, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(arrV) || isNullish(arg2) {
		return value.Null{}, nil
	}
	arr, ok := arrV.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSliceNonArray,
			"First argument to $slice must be an array, but is of type: %s", typeName(arrV))
	}
	if !value.IsNumeric(arg2) {
		return nil, mongoerr.Newf(mongoerr.CodeSliceArg2NonNumeric,
			"Second argument to $slice must be a numeric value, but is of type: %s", typeName(arg2))
	}
	a2, ok := value.Integral32(arg2)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSliceArg2NonInt,
			"Second argument to $slice can't be represented as a 32-bit integer: %v", value.CoerceToDouble(arg2))
	}
	n := len(arr)
	start, end := 0, n
	if len(e.args) == 2 {
		// Only a count is given: count>=0 takes a prefix; count<0 takes a suffix.
		if count := int(a2); count >= 0 {
			end = minInt(n, count)
		} else {
			start = maxInt(0, n+count)
		}
	} else {
		// A start position and a count.
		if startInt := int(a2); startInt < 0 {
			start = maxInt(0, n+startInt)
		} else {
			start = minInt(n, startInt)
		}
		arg3, err := e.args[2].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(arg3) {
			return value.Null{}, nil
		}
		if !value.IsNumeric(arg3) {
			return nil, mongoerr.Newf(mongoerr.CodeSliceArg3NonNumeric,
				"Third argument to $slice must be numeric, but is of type: %s", typeName(arg3))
		}
		a3, ok := value.Integral32(arg3)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeSliceArg3NonInt,
				"Third argument to $slice can't be represented as a 32-bit integer: %v", value.CoerceToDouble(arg3))
		}
		if a3 <= 0 {
			return nil, mongoerr.Newf(mongoerr.CodeSliceArg3NonPositive,
				"Third argument to $slice must be positive: %d", a3)
		}
		end = minInt(start+int(a3), n)
	}
	out := make(value.Array, end-start)
	copy(out, arr[start:end])
	return out, nil
}

func (e *sliceExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// --- $indexOfArray (arity 2-4: array, search, [start], [end]) ---

type indexOfArrayExpr struct{ args []Expr }

func (*indexOfArrayExpr) isExpr() {}

func (e *indexOfArrayExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	arrV, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(arrV) {
		return value.Null{}, nil
	}
	arr, ok := arrV.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeIndexOfArrayNonArray,
			"$indexOfArray requires an array as a first argument, found: %s", typeName(arrV))
	}
	start := 0
	if len(e.args) > 2 {
		sv, err := e.args[2].Eval(ctx)
		if err != nil {
			return nil, err
		}
		s, err := indexArg(sv, "starting index")
		if err != nil {
			return nil, err
		}
		start = s
	}
	end := len(arr)
	if len(e.args) > 3 {
		ev, err := e.args[3].Eval(ctx)
		if err != nil {
			return nil, err
		}
		ei, err := indexArg(ev, "ending index")
		if err != nil {
			return nil, err
		}
		end = minInt(len(arr), ei)
	}
	search, err := e.args[1].Eval(ctx) // mongod evaluates the search target after start/end
	if err != nil {
		return nil, err
	}
	for i := start; i < end; i++ {
		if value.Equal(arr[i], search) {
			return value.Int32(int32(i)), nil
		}
	}
	return value.Int32(-1), nil
}

// indexArg validates a $indexOf* start/end index: integral (40096) then non-negative (40097).
func indexArg(v value.Value, name string) (int, error) {
	i, ok := value.Integral32(v)
	if !ok {
		return 0, mongoerr.Newf(mongoerr.CodeIndexOfNonIntegralIndex,
			"$indexOfArray requires an integral %s, found a value of type: %s, with value: %v", name, typeName(v), value.CoerceToDouble(v))
	}
	if i < 0 {
		return 0, mongoerr.Newf(mongoerr.CodeIndexOfNegativeIndex,
			"$indexOfArray requires a nonnegative %s, found: %d", name, i)
	}
	return int(i), nil
}

// Optimize replicates ExpressionIndexOfArray::optimize: a constant array operand folds a nullish value to
// null and reports a non-array as 50809 (vs the runtime 40090). The constant-map lookup is a perf-only
// optimization with identical results, so a linear scan suffices.
func (e *indexOfArrayExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	if folded, err := foldIfConst(e, e.args); err != nil || folded != nil {
		return folded, err
	}
	if c, ok := e.args[0].(*constant); ok {
		if isNullish(c.v) {
			return &constant{value.Null{}}, nil
		}
		if _, isArr := c.v.(value.Array); !isArr {
			return nil, mongoerr.Newf(mongoerr.CodeIndexOfArrayConstNonArr,
				"First operand of $indexOfArray must be an array. First argument is of type: %s", typeName(c.v))
		}
	}
	return e, nil
}

// --- $range (arity 2 or 3: start, end, [step]) ---

type rangeExpr struct{ args []Expr }

func (*rangeExpr) isExpr() {}

func (e *rangeExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	startV, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	endV, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	start, err := rangeInt(startV, mongoerr.CodeRangeStartNonNumeric, mongoerr.CodeRangeStartNonInt, "starting")
	if err != nil {
		return nil, err
	}
	end, err := rangeInt(endV, mongoerr.CodeRangeEndNonNumeric, mongoerr.CodeRangeEndNonInt, "ending")
	if err != nil {
		return nil, err
	}
	step := int64(1)
	if len(e.args) == 3 {
		stepV, err := e.args[2].Eval(ctx)
		if err != nil {
			return nil, err
		}
		if step, err = rangeInt(stepV, mongoerr.CodeRangeStepNonNumeric, mongoerr.CodeRangeStepNonInt, "step"); err != nil {
			return nil, err
		}
		if step == 0 {
			return nil, mongoerr.New(mongoerr.CodeRangeStepZero, "$range requires a non-zero step value")
		}
	}
	// Guard an over-large result before allocating (mongod's memNeeded check): 16 B per int Value +
	// 24 B vector overhead vs the 100 MiB internalQueryMaxRangeBytes default.
	steps := (end - start) / step
	length := int64(0)
	if steps >= 0 {
		length = 1 + steps
	}
	const elemSize, vecOverhead, memLimit = 16, 24, 100 * 1024 * 1024
	if memNeeded := vecOverhead + length*elemSize; memNeeded >= memLimit {
		return nil, mongoerr.Newf(mongoerr.CodeExceededMemoryLimit,
			"$range would use too much memory (%d bytes) and cannot spill to disk. Memory limit: %d bytes", memNeeded, memLimit)
	}
	out := value.Array{}
	for cur := start; iff(step > 0, cur < end, cur > end); cur += step {
		out = append(out, value.Int32(int32(cur)))
	}
	return out, nil
}

func (e *rangeExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// iff is a small ternary for the $range loop's direction-dependent bound.
func iff(cond, a, b bool) bool {
	if cond {
		return a
	}
	return b
}

// rangeInt validates a $range bound: numeric (numCode) and representable as a 32-bit integer (intCode).
func rangeInt(v value.Value, numCode, intCode mongoerr.Code, which string) (int64, error) {
	if !value.IsNumeric(v) {
		return 0, mongoerr.Newf(numCode, "$range requires a numeric %s value, found value of type: %s", which, typeName(v))
	}
	i, ok := value.Integral32(v)
	if !ok {
		return 0, mongoerr.Newf(intCode,
			"$range requires a %s value that can be represented as a 32-bit integer, found value: %v", which, value.CoerceToDouble(v))
	}
	return i, nil
}

// --- parsing for $reverseArray / $slice / $indexOfArray / $range ---

func parseReverseArray(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$reverseArray", 1, len(args))
	}
	return &reverseArrayExpr{args: args}, nil
}

func parseSlice(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 2 || len(args) > 3 {
		return nil, rangedArityErr("$slice", 2, 3, len(args))
	}
	return &sliceExpr{args: args}, nil
}

func parseIndexOfArray(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 2 || len(args) > 4 {
		return nil, rangedArityErr("$indexOfArray", 2, 4, len(args))
	}
	return &indexOfArrayExpr{args: args}, nil
}

func parseRange(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 2 || len(args) > 3 {
		return nil, rangedArityErr("$range", 2, 3, len(args))
	}
	return &rangeExpr{args: args}, nil
}
