package expr

import (
	"math"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// parseExprOp dispatches a single-$-field operator object ({$op: <arg>}) to its node (the §3.2
// dispatch table as a switch). op includes the leading '$' (the element key). The implemented set is
// comparison / boolean / conditional / $let / $literal (M.3 core, expr.md §9); every other operator
// the r8.0.23 source registers is recognized → loud Unimplemented (the trichotomy's unimplemented-loud,
// a temporary state en route to parity); an unregistered name is the 168 parse error mongo raises.
func parseExprOp(op string, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	switch op {
	case "$eq":
		return parseCmp(cmpEQ, rv, pc)
	case "$ne":
		return parseCmp(cmpNE, rv, pc)
	case "$lt":
		return parseCmp(cmpLT, rv, pc)
	case "$lte":
		return parseCmp(cmpLTE, rv, pc)
	case "$gt":
		return parseCmp(cmpGT, rv, pc)
	case "$gte":
		return parseCmp(cmpGTE, rv, pc)
	case "$cmp":
		return parseCmp(cmpCMP, rv, pc)
	case "$and":
		return parseBool(false, rv, pc)
	case "$or":
		return parseBool(true, rv, pc)
	case "$not":
		return parseNot(rv, pc)
	case "$cond":
		return parseCond(rv, pc)
	case "$ifNull":
		return parseIfNull(rv, pc)
	case "$switch":
		return parseSwitch(rv, pc)
	case "$let":
		return parseLet(rv, pc)
	case "$literal", "$const":
		return parseLiteral(rv)
	case "$meta":
		return parseMeta(rv)
	case "$add":
		return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &addExpr{args: a} })
	case "$multiply":
		return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &multiplyExpr{args: a} })
	case "$subtract":
		return parseBinaryArith("$subtract", rv, pc, func(a []Expr) Expr { return &subtractExpr{args: a} })
	case "$divide":
		return parseBinaryArith("$divide", rv, pc, func(a []Expr) Expr { return &divideExpr{args: a} })
	case "$mod":
		return parseBinaryArith("$mod", rv, pc, func(a []Expr) Expr { return &modExpr{args: a} })
	case "$size":
		return parseSize(rv, pc)
	case "$arrayElemAt":
		return parseArrayElemAt(rv, pc)
	case "$first":
		return parseFirstLast("$first", rv, pc)
	case "$last":
		return parseFirstLast("$last", rv, pc)
	case "$map":
		return parseMap(rv, pc)
	case "$filter":
		return parseFilter(rv, pc)
	case "$reduce":
		return parseReduce(rv, pc)
	case "$concatArrays":
		return parseConcatArrays(rv, pc)
	case "$in":
		return parseIn(rv, pc)
	case "$setUnion":
		return parseSetUnion(rv, pc)
	case "$setIntersection":
		return parseSetIntersection(rv, pc)
	case "$setDifference":
		return parseSetDifference(rv, pc)
	case "$setEquals":
		return parseSetEquals(rv, pc)
	case "$setIsSubset":
		return parseSetIsSubset(rv, pc)
	case "$reverseArray":
		return parseReverseArray(rv, pc)
	case "$slice":
		return parseSlice(rv, pc)
	case "$indexOfArray":
		return parseIndexOfArray(rv, pc)
	case "$range":
		return parseRange(rv, pc)
	case "$sortArray":
		return parseSortArray(rv, pc)
	case "$zip":
		return parseZip(rv, pc)
	case "$anyElementTrue":
		return parseElementsTrue(false, "$anyElementTrue", rv, pc)
	case "$allElementsTrue":
		return parseElementsTrue(true, "$allElementsTrue", rv, pc)
	case "$mergeObjects":
		return parseMergeObjects(rv, pc)
	case "$objectToArray":
		return parseObjectToArray(rv, pc)
	case "$arrayToObject":
		return parseArrayToObject(rv, pc)
	case "$regexMatch":
		return parseRegexExpr("$regexMatch", regexMatchKind)(rv, pc)
	case "$regexFind":
		return parseRegexExpr("$regexFind", regexFindKind)(rv, pc)
	case "$regexFindAll":
		return parseRegexExpr("$regexFindAll", regexFindAllKind)(rv, pc)
	case "$concat":
		return parseConcat(rv, pc)
	case "$strLenBytes":
		return parseStrLen("$strLenBytes", false, mongoerr.CodeStrLenBytesType)(rv, pc)
	case "$strLenCP":
		return parseStrLen("$strLenCP", true, mongoerr.CodeStrLenCPType)(rv, pc)
	case "$toLower":
		return parseCase("$toLower", false)(rv, pc)
	case "$toUpper":
		return parseCase("$toUpper", true)(rv, pc)
	case "$strcasecmp":
		return parseStrcasecmp(rv, pc)
	case "$substrBytes":
		return parseSubstrBytes("$substrBytes")(rv, pc)
	case "$substr": // deprecated alias of $substrBytes (same parse + behavior)
		return parseSubstrBytes("$substrBytes")(rv, pc)
	case "$substrCP":
		return parseSubstrCP(rv, pc)
	case "$split":
		return parseSplit(rv, pc)
	case "$trim":
		return parseTrim("$trim", true, true)(rv, pc)
	case "$ltrim":
		return parseTrim("$ltrim", true, false)(rv, pc)
	case "$rtrim":
		return parseTrim("$rtrim", false, true)(rv, pc)
	case "$indexOfBytes":
		return parseIndexOfStr("$indexOfBytes", false)(rv, pc)
	case "$indexOfCP":
		return parseIndexOfStr("$indexOfCP", true)(rv, pc)
	case "$replaceOne":
		return parseReplace("$replaceOne", false)(rv, pc)
	case "$replaceAll":
		return parseReplace("$replaceAll", true)(rv, pc)
	case "$bitAnd":
		return parseBitwise("$bitAnd", -1, func(a, b int64) int64 { return a & b })(rv, pc)
	case "$bitOr":
		return parseBitwise("$bitOr", 0, func(a, b int64) int64 { return a | b })(rv, pc)
	case "$bitXor":
		return parseBitwise("$bitXor", 0, func(a, b int64) int64 { return a ^ b })(rv, pc)
	case "$bitNot":
		return parseBitNot(rv, pc)
	case "$type":
		return parseSingleArg("$type", typeOf)(rv, pc)
	case "$isArray":
		return parseSingleArg("$isArray", isArrayOf)(rv, pc)
	case "$isNumber":
		return parseSingleArg("$isNumber", isNumberOf)(rv, pc)
	case "$binarySize":
		return parseSingleArg("$binarySize", binarySizeOf)(rv, pc)
	case "$bsonSize":
		return parseSingleArg("$bsonSize", bsonSizeOf)(rv, pc)
	case "$getField":
		return parseGetField(rv, pc)
	case "$setField":
		return parseSetField("$setField", false)(rv, pc)
	case "$unsetField":
		return parseSetField("$unsetField", true)(rv, pc)
	case "$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
		"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear":
		return parseDateExtract(op)(rv, pc)
	case "$dateToParts":
		return parseDateToParts(rv, pc)
	case "$dateFromParts":
		return parseDateFromParts(rv, pc)
	case "$dateAdd":
		return parseDateArith("$dateAdd", false)(rv, pc)
	case "$dateSubtract":
		return parseDateArith("$dateSubtract", true)(rv, pc)
	case "$dateDiff":
		return parseDateDiff(rv, pc)
	case "$dateTrunc":
		return parseDateTrunc(rv, pc)
	case "$dateToString":
		return parseDateToString(rv, pc)
	case "$tsSecond":
		return parseSingleArg("$tsSecond", tsSecondOf)(rv, pc)
	case "$tsIncrement":
		return parseSingleArg("$tsIncrement", tsIncrementOf)(rv, pc)
	case "$toHashedIndexKey":
		return parseToHashedIndexKey(rv, pc)
	case "$rand":
		return parseRand(rv, pc)
	case "$expr":
		// $expr as an aggregation expression is the "parenthesis" identity wrapper
		// (expression.cpp:parseParenthesisExprObj): {$expr: X} parses to exactly X. (This is distinct
		// from the query/$match $expr operator, which lives in the matcher layer.)
		return parseOperand(rv, pc)
	case "$convert":
		return parseConvert(rv, pc)
	case "$toString":
		return parseConvertAlias("$toString", "string", "auto", -1)(rv, pc)
	case "$toBool":
		return parseConvertAlias("$toBool", "bool", "", -1)(rv, pc)
	case "$toInt":
		return parseConvertAlias("$toInt", "int", "", -1)(rv, pc)
	case "$toLong":
		return parseConvertAlias("$toLong", "long", "", -1)(rv, pc)
	case "$toDouble":
		return parseConvertAlias("$toDouble", "double", "", -1)(rv, pc)
	case "$toDecimal":
		return parseConvertAlias("$toDecimal", "decimal", "", -1)(rv, pc)
	case "$toDate":
		return parseConvertAlias("$toDate", "date", "", -1)(rv, pc)
	case "$toObjectId":
		return parseConvertAlias("$toObjectId", "objectId", "", -1)(rv, pc)
	case "$toUUID":
		return parseConvertAlias("$toUUID", "binData", "uuid", 4)(rv, pc)
	case "$abs":
		return parseSingleNumeric("$abs", absNumeric, decAbsFn)(rv, pc)
	case "$ceil":
		return parseSingleNumeric("$ceil", ceilNumeric, decCeilFn)(rv, pc)
	case "$floor":
		return parseSingleNumeric("$floor", floorNumeric, decFloorFn)(rv, pc)
	case "$sqrt":
		return parseSingleNumeric("$sqrt", sqrtNumeric, decSqrtFn)(rv, pc)
	// $exp/$ln/$log10 (and $log/$pow): decimal is loud-unimplemented (nil decFn) — ericlagergren's
	// decimal transcendentals are 1 ULP off mongod's Intel-BID rounding.
	case "$exp":
		return parseSingleNumeric("$exp", expNumeric, nil)(rv, pc)
	case "$ln":
		return parseSingleNumeric("$ln", lnNumeric, nil)(rv, pc)
	case "$log10":
		return parseSingleNumeric("$log10", log10Numeric, nil)(rv, pc)
	case "$log":
		return parseLog(rv, pc)
	case "$pow":
		return parsePow(rv, pc)
	case "$round":
		return parseRoundTrunc("$round", true, rv, pc)
	case "$trunc":
		return parseRoundTrunc("$trunc", false, rv, pc)
	// Trig + degree/radian conversions: int/long/double only; decimal is loud-unimplemented (nil decFn)
	// — ericlagergren's decimal trig is 1 ULP off mongod.
	case "$sin":
		return parseSingleNumeric("$sin", trigBounded("$sin", math.Sin, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
	case "$cos":
		return parseSingleNumeric("$cos", trigBounded("$cos", math.Cos, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
	case "$tan":
		return parseSingleNumeric("$tan", trigBounded("$tan", math.Tan, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
	case "$asin":
		return parseSingleNumeric("$asin", trigBounded("$asin", math.Asin, -1, 1, true), nil)(rv, pc)
	case "$acos":
		return parseSingleNumeric("$acos", trigBounded("$acos", math.Acos, -1, 1, true), nil)(rv, pc)
	case "$atanh":
		return parseSingleNumeric("$atanh", trigBounded("$atanh", math.Atanh, -1, 1, true), nil)(rv, pc)
	case "$acosh":
		return parseSingleNumeric("$acosh", trigBounded("$acosh", math.Acosh, 1, math.Inf(1), true), nil)(rv, pc)
	case "$atan":
		return parseSingleNumeric("$atan", trigUnbounded(math.Atan), nil)(rv, pc)
	case "$sinh":
		return parseSingleNumeric("$sinh", trigUnbounded(math.Sinh), nil)(rv, pc)
	case "$cosh":
		return parseSingleNumeric("$cosh", trigUnbounded(math.Cosh), nil)(rv, pc)
	case "$tanh":
		return parseSingleNumeric("$tanh", trigUnbounded(math.Tanh), nil)(rv, pc)
	case "$asinh":
		return parseSingleNumeric("$asinh", trigUnbounded(math.Asinh), nil)(rv, pc)
	case "$atan2":
		return parseTwoNumeric("$atan2", atan2Numeric)(rv, pc)
	case "$degreesToRadians":
		return parseSingleNumeric("$degreesToRadians", degreeRadian(math.Pi/180.0), nil)(rv, pc)
	case "$radiansToDegrees":
		return parseSingleNumeric("$radiansToDegrees", degreeRadian(180.0/math.Pi), nil)(rv, pc)
	}
	if unimplementedExprOps[op[1:]] { // op[1:] strips the leading '$'
		return nil, mongoerr.Unimplemented(op)
	}
	return nil, mongoerr.Newf(mongoerr.CodeInvalidPipelineOperator, "Unrecognized expression '%s'", op)
}

// arityErr is mongo's fixed-arity failure (expression.h:647, code 16020). The message (incl. mongod's
// "arguments" even for one) matches the source; parity pins the code.
func arityErr(name string, want, got int) error {
	return mongoerr.Newf(mongoerr.CodeExprArity,
		"Expression %s takes exactly %d arguments. %d were passed in.", name, want, got)
}

// rangedArityErr is mongod's ExpressionRangedArity failure (code 28667): the operator takes between min
// and max arguments inclusive. The message matches the source; parity pins the code.
func rangedArityErr(name string, min, max, got int) error {
	return mongoerr.Newf(mongoerr.CodeRangedArity,
		"Expression %s takes at least %d arguments, and at most %d, but %d were passed in.", name, min, max, got)
}

// --- comparison ($eq/$ne/$lt/$lte/$gt/$gte/$cmp) ---

// cmpOp is an expression comparison kind. NOTE: expression comparison uses value.Compare's TOTAL
// ORDER and is NOT type-bracketed — that bracketing is a matcher-layer rule only (query.md). $cmp
// yields the sign as an int; the rest yield a bool.
type cmpOp int

const (
	cmpEQ cmpOp = iota
	cmpNE
	cmpLT
	cmpLTE
	cmpGT
	cmpGTE
	cmpCMP
)

func cmpName(op cmpOp) string {
	switch op {
	case cmpEQ:
		return "$eq"
	case cmpNE:
		return "$ne"
	case cmpLT:
		return "$lt"
	case cmpLTE:
		return "$lte"
	case cmpGT:
		return "$gt"
	case cmpGTE:
		return "$gte"
	default:
		return "$cmp"
	}
}

func parseCmp(op cmpOp, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr(cmpName(op), 2, len(args))
	}
	return &cmpExpr{op: op, args: args}, nil
}

type cmpExpr struct {
	op   cmpOp
	args []Expr
}

func (*cmpExpr) isExpr() {}

func (c *cmpExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	l, err := c.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	r, err := c.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	sign := compareForCtx(l, r, ctx)
	switch {
	case sign < 0:
		sign = -1
	case sign > 0:
		sign = 1
	}
	if c.op == cmpCMP {
		return value.Int32(int32(sign)), nil
	}
	return value.Bool(cmpTruth(c.op, sign)), nil
}

func compareForCtx(l, r value.Value, ctx *EvalCtx) int {
	if ctx != nil && ctx.SBEMissingBeforeMinKey {
		_, lMissing := l.(value.Missing)
		_, rMissing := r.(value.Missing)
		_, lMinKey := l.(value.MinKey)
		_, rMinKey := r.(value.MinKey)
		switch {
		case lMissing && rMinKey:
			return -1
		case lMinKey && rMissing:
			return 1
		}
	}
	return value.Compare(l, r)
}

func (c *cmpExpr) Optimize() (Expr, error) { return optFold(c, c.args) }

// cmpTruth maps a -1/0/1 sign to the operator's boolean result (mongo's cmpLookup truth table).
func cmpTruth(op cmpOp, sign int) bool {
	switch op {
	case cmpEQ:
		return sign == 0
	case cmpNE:
		return sign != 0
	case cmpLT:
		return sign < 0
	case cmpLTE:
		return sign <= 0
	case cmpGT:
		return sign > 0
	case cmpGTE:
		return sign >= 0
	default:
		return false
	}
}

// --- boolean ($and/$or) ---

func parseBool(or bool, rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &boolExpr{or: or, args: args}, nil // variadic; empty $and→true, empty $or→false
}

type boolExpr struct {
	or   bool
	args []Expr
}

func (*boolExpr) isExpr() {}

func (b *boolExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	for _, a := range b.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		t := value.CoerceToBool(v)
		if b.or == t { // $or short-circuits on true; $and short-circuits on false
			return value.Bool(t), nil
		}
	}
	return value.Bool(!b.or), nil // $and exhausted→true; $or exhausted→false
}

func (b *boolExpr) Optimize() (Expr, error) {
	if err := optimizeKids(b.args); err != nil {
		return nil, err
	}
	// Short-circuit constant folding (ExpressionAnd/Or::optimize): a constant operand that fixes the
	// result collapses the whole expression — $and with a falsy constant is false, $or with a truthy
	// constant is true — discarding the other (possibly non-constant) operands. (The matching eval
	// short-circuit is `b.or == t` above.)
	for _, a := range b.args {
		if c, ok := a.(*constant); ok && value.CoerceToBool(c.v) == b.or {
			return &constant{value.Bool(b.or)}, nil
		}
	}
	folded, err := foldIfConst(b, b.args)
	if err != nil {
		return nil, err
	}
	if folded != nil {
		return folded, nil
	}
	return b, nil
}

// --- $not (arity 1) ---

func parseNot(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, arityErr("$not", 1, len(args))
	}
	return &notExpr{args: args}, nil
}

type notExpr struct{ args []Expr }

func (*notExpr) isExpr() {}

func (n *notExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := n.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	return value.Bool(!value.CoerceToBool(v)), nil
}

func (n *notExpr) Optimize() (Expr, error) { return optFold(n, n.args) }

// --- $cond (array [if,then,else] arity 3, or object {if,then,else}) ---

func parseCond(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		// array (or any non-object) form: fixed arity 3 (ExpressionCond's Base::parse).
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 3 {
			return nil, arityErr("$cond", 3, len(args))
		}
		return &condExpr{args: args}, nil
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $cond object")
	}
	var ifE, thenE, elseE Expr
	for _, e := range elems {
		switch e.Key() {
		case "if":
			if ifE, err = parseOperand(e.Value(), pc); err != nil {
				return nil, err
			}
		case "then":
			if thenE, err = parseOperand(e.Value(), pc); err != nil {
				return nil, err
			}
		case "else":
			if elseE, err = parseOperand(e.Value(), pc); err != nil {
				return nil, err
			}
		default:
			return nil, mongoerr.Newf(mongoerr.CodeCondUnknownArg, "Unrecognized parameter to $cond: %s", e.Key())
		}
	}
	if ifE == nil {
		return nil, mongoerr.New(mongoerr.CodeCondMissingIf, "Missing 'if' parameter to $cond")
	}
	if thenE == nil {
		return nil, mongoerr.New(mongoerr.CodeCondMissingThen, "Missing 'then' parameter to $cond")
	}
	if elseE == nil {
		return nil, mongoerr.New(mongoerr.CodeCondMissingElse, "Missing 'else' parameter to $cond")
	}
	return &condExpr{args: []Expr{ifE, thenE, elseE}}, nil
}

type condExpr struct{ args []Expr } // [if, then, else]

func (*condExpr) isExpr() {}

func (c *condExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	cond, err := c.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if value.CoerceToBool(cond) {
		return c.args[1].Eval(ctx)
	}
	return c.args[2].Eval(ctx)
}

func (c *condExpr) Optimize() (Expr, error) {
	if err := optimizeKids(c.args); err != nil {
		return nil, err
	}
	// ExpressionCond::optimize: a constant 'if' collapses to the chosen branch, discarding the other
	// (possibly non-constant) branch — so {$cond:[true, 0, "$a"]} folds to the constant 0.
	if cc, ok := c.args[0].(*constant); ok {
		if value.CoerceToBool(cc.v) {
			return c.args[1], nil
		}
		return c.args[2], nil
	}
	return c, nil
}

// --- $ifNull (variadic, ≥2: first non-nullish operand, else the last) ---

func parseIfNull(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 2 {
		return nil, mongoerr.Newf(mongoerr.CodeIfNullTooFewArgs,
			"$ifNull needs at least two arguments, had: %d", len(args))
	}
	return &ifNullExpr{args: args}, nil
}

type ifNullExpr struct{ args []Expr }

func (*ifNullExpr) isExpr() {}

func (n *ifNullExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	last := len(n.args) - 1
	for i, a := range n.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if i == last || !isNullish(v) {
			return v, nil
		}
	}
	return value.Missing{}, nil // unreachable: len(args) >= 2
}

func (n *ifNullExpr) Optimize() (Expr, error) {
	if err := optimizeKids(n.args); err != nil {
		return nil, err
	}
	folded, err := foldIfConst(n, n.args)
	if err != nil {
		return nil, err
	}
	if folded != nil {
		return folded, nil
	}
	// ExpressionIfNull::optimize: among all but the last operand, drop nullish constants; the first
	// non-null constant becomes the result and truncates everything after it; a lone survivor collapses.
	kept := make([]Expr, 0, len(n.args))
	for i, a := range n.args {
		if i == len(n.args)-1 {
			kept = append(kept, a) // the last operand (the replacement) is always kept
			break
		}
		c, ok := a.(*constant)
		if !ok {
			kept = append(kept, a)
			continue
		}
		if isNullish(c.v) {
			continue // drop a nullish constant before the last operand
		}
		kept = append(kept, a) // a non-null constant is the result; drop everything after it
		break
	}
	if len(kept) == 1 {
		return kept[0], nil
	}
	n.args = kept
	return n, nil
}

// isNullish is mongo's Value::nullish (value.h:193): null, missing, or undefined.
func isNullish(v value.Value) bool {
	switch v.(type) {
	case value.Null, value.Missing, value.Undefined:
		return true
	default:
		return false
	}
}

// --- $switch ({branches:[{case,then},…], default?}) ---

func parseSwitch(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeSwitchNotObject,
			"$switch requires an object as an argument, found: %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $switch object")
	}
	sw := &switchExpr{}
	for _, e := range elems {
		switch e.Key() {
		case "branches":
			bv := e.Value()
			if bv.Type != bson.TypeArray {
				return nil, mongoerr.Newf(mongoerr.CodeSwitchBranchesNotArr,
					"$switch expected an array for 'branches', found: %s", bv.Type.String())
			}
			arr, _ := bv.ArrayOK()
			brElems, err := bson.Raw(arr).Elements()
			if err != nil {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $switch branches")
			}
			for _, br := range brElems {
				branch, err := parseSwitchBranch(br.Value(), pc)
				if err != nil {
					return nil, err
				}
				sw.branches = append(sw.branches, branch)
			}
		case "default":
			d, err := parseOperand(e.Value(), pc)
			if err != nil {
				return nil, err
			}
			sw.def = d
		default:
			return nil, mongoerr.Newf(mongoerr.CodeSwitchUnknownArg,
				"$switch found an unknown argument: %s", e.Key())
		}
	}
	return sw, nil
}

func parseSwitchBranch(rv bson.RawValue, pc *parseCtx) (switchBranch, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return switchBranch{}, mongoerr.Newf(mongoerr.CodeSwitchBranchNotObject,
			"$switch expected each branch to be an object, found: %s", rv.Type.String())
	}
	doc, _ := rv.DocumentOK()
	fields, err := bson.Raw(doc).Elements()
	if err != nil {
		return switchBranch{}, mongoerr.New(mongoerr.CodeBadValue, "malformed $switch branch")
	}
	var caseE, thenE Expr
	for _, f := range fields {
		switch f.Key() {
		case "case":
			if caseE, err = parseOperand(f.Value(), pc); err != nil {
				return switchBranch{}, err
			}
		case "then":
			if thenE, err = parseOperand(f.Value(), pc); err != nil {
				return switchBranch{}, err
			}
		default:
			return switchBranch{}, mongoerr.Newf(mongoerr.CodeSwitchBranchUnknownA,
				"$switch found an unknown argument to a branch: %s", f.Key())
		}
	}
	if caseE == nil {
		return switchBranch{}, mongoerr.New(mongoerr.CodeSwitchBranchNoCase,
			"$switch requires each branch have a 'case' expression")
	}
	if thenE == nil {
		return switchBranch{}, mongoerr.New(mongoerr.CodeSwitchBranchNoThen,
			"$switch requires each branch have a 'then' expression.")
	}
	return switchBranch{caseE: caseE, thenE: thenE}, nil
}

type switchBranch struct{ caseE, thenE Expr }

type switchExpr struct {
	branches []switchBranch
	def      Expr // nil if no default
}

func (*switchExpr) isExpr() {}

func (s *switchExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	for _, br := range s.branches {
		cv, err := br.caseE.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if value.CoerceToBool(cv) {
			return br.thenE.Eval(ctx)
		}
	}
	if s.def == nil {
		code := mongoerr.CodeSwitchNoMatchNoDflt
		if ctx != nil && ctx.SBESwitchNoMatchCode {
			code = mongoerr.CodeSwitchNoMatchSBE
		}
		return nil, mongoerr.New(code,
			"$switch could not find a matching branch for an input, and no default was specified.")
	}
	return s.def.Eval(ctx)
}

// Optimize mirrors ExpressionSwitch::optimize (expression.cpp): a const-false case drops its branch;
// a const-true case makes its 'then' the default and drops it and every later branch; if no branches
// remain it collapses to the default, or errors 40069 when there is none.
func (s *switchExpr) Optimize() (Expr, error) {
	if s.def != nil {
		d, err := s.def.Optimize()
		if err != nil {
			return nil, err
		}
		s.def = d
	}
	kept := make([]switchBranch, 0, len(s.branches))
	for i := range s.branches {
		ce, err := s.branches[i].caseE.Optimize()
		if err != nil {
			return nil, err
		}
		if cc, ok := ce.(*constant); ok {
			if !value.CoerceToBool(cc.v) {
				continue // const-false: drop this branch
			}
			// const-true: its 'then' becomes the default; drop this and every later branch.
			te, err := s.branches[i].thenE.Optimize()
			if err != nil {
				return nil, err
			}
			s.def = te
			s.branches = kept
			return s.collapse()
		}
		te, err := s.branches[i].thenE.Optimize()
		if err != nil {
			return nil, err
		}
		kept = append(kept, switchBranch{caseE: ce, thenE: te})
	}
	s.branches = kept
	return s.collapse()
}

func (s *switchExpr) collapse() (Expr, error) {
	if len(s.branches) == 0 {
		if s.def == nil {
			return nil, mongoerr.New(mongoerr.CodeSwitchAllFalseNoDflt,
				"Cannot execute a switch statement where all the cases evaluate to false without a default")
		}
		return s.def, nil
	}
	return s, nil
}

// --- $let ({vars:{name:expr,…}, in:body}) ---

func parseLet(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	if rv.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.New(mongoerr.CodeLetNotObject, "$let only supports an object as its argument")
	}
	doc, _ := rv.DocumentOK()
	elems, err := bson.Raw(doc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $let object")
	}
	var varsRV, inRV bson.RawValue
	var haveVars, haveIn bool
	for _, e := range elems {
		switch e.Key() {
		case "vars":
			varsRV, haveVars = e.Value(), true
		case "in":
			inRV, haveIn = e.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeLetUnknownArg, "Unrecognized parameter to $let: %s", e.Key())
		}
	}
	if !haveVars {
		return nil, mongoerr.New(mongoerr.CodeLetMissingVars, "Missing 'vars' parameter to $let")
	}
	if !haveIn {
		return nil, mongoerr.New(mongoerr.CodeLetMissingIn, "Missing 'in' parameter to $let")
	}
	if varsRV.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeExpectedObject, "invalid parameter: expected an object (%s)", "vars")
	}
	varsDoc, _ := varsRV.DocumentOK()
	varElems, err := bson.Raw(varsDoc).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $let vars")
	}
	// Binding values are parsed in the OUTER scope (siblings cannot reference each other).
	bindings := make([]letBinding, 0, len(varElems))
	for _, ve := range varElems {
		be, err := parseOperand(ve.Value(), pc)
		if err != nil {
			return nil, err
		}
		bindings = append(bindings, letBinding{name: ve.Key(), expr: be})
	}
	// Validate names, then parse the body with all bindings in scope.
	sub := pc
	for i := range bindings {
		if err := validateVarName(bindings[i].name); err != nil {
			return nil, err
		}
		sub = sub.withVar(bindings[i].name)
	}
	body, err := parseOperand(inRV, sub)
	if err != nil {
		return nil, err
	}
	return &letExpr{bindings: bindings, body: body}, nil
}

// validateVarName is mongo's variableValidation::validateNameForUserWrite (variable_validation.cpp):
// non-empty; first byte lowercase-ascii or non-ascii; the rest [A-Za-z0-9_] or non-ascii; "CURRENT"
// is allowed. Violations are FailedToParse (9).
func validateVarName(name string) error {
	if name == "CURRENT" {
		return nil
	}
	if name == "" {
		return mongoerr.New(mongoerr.CodeFailedToParse, "empty variable names are not allowed")
	}
	if c := name[0]; !((c >= 'a' && c <= 'z') || c >= 0x80) {
		return mongoerr.Newf(mongoerr.CodeFailedToParse,
			"'%s' starts with an invalid character for a user variable name", name)
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c >= 0x80) {
			return mongoerr.Newf(mongoerr.CodeFailedToParse,
				"'%s' contains an invalid character for a variable name: '%c'", name, c)
		}
	}
	return nil
}

type letBinding struct {
	name string
	expr Expr
}

type letExpr struct {
	bindings []letBinding
	body     Expr
}

func (*letExpr) isExpr() {}

func (l *letExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	// Every binding evaluates against the outer scope; then the body sees them all.
	vals := make([]value.Value, len(l.bindings))
	for i := range l.bindings {
		v, err := l.bindings[i].expr.Eval(ctx)
		if err != nil {
			return nil, err
		}
		vals[i] = v
	}
	child := ctx
	for i := range l.bindings {
		child = child.withVar(l.bindings[i].name, vals[i])
	}
	return l.body.Eval(child)
}

func (l *letExpr) Optimize() (Expr, error) {
	if len(l.bindings) == 0 {
		return l.body.Optimize() // no vars: collapse to the body
	}
	for i := range l.bindings {
		oe, err := l.bindings[i].expr.Optimize()
		if err != nil {
			return nil, err
		}
		l.bindings[i].expr = oe
	}
	ob, err := l.body.Optimize()
	if err != nil {
		return nil, err
	}
	l.body = ob
	return l, nil
}

// --- $literal / $const (decode the argument as a value, NOT as an expression) ---

func parseLiteral(rv bson.RawValue) (Expr, error) {
	v, err := value.Decode(rv)
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid $literal value")
	}
	return &constant{v}, nil
}

// --- $meta (implemented only for names whose no-source value is missing) ---

func parseMeta(rv bson.RawValue) (Expr, error) {
	name, ok := rv.StringValueOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeMetaNonString, "$meta only supports string arguments")
	}
	switch name {
	case "vectorSearchScore", "indexKey", "randVal", "searchHighlights", "searchScore",
		"searchScoreDetails", "searchSequenceToken", "timeseriesBucketMinTime", "timeseriesBucketMaxTime":
		return &metaExpr{}, nil
	case "score", "scoreDetails":
		return nil, mongoerr.New(mongoerr.CodeFailedToParse,
			"'featureFlagRankFusionFull' must be enabled to use 'score' or 'scoreDetails' meta field")
	case "textScore", "geoNearDistance", "geoNearPoint", "sortKey", "recordId":
		return nil, mongoerr.Unimplemented("$meta " + name + " metadata")
	default:
		return nil, mongoerr.Newf(mongoerr.CodeMetaUnknown, "Unsupported $meta field: %s", name)
	}
}

type metaExpr struct{}

func (*metaExpr) isExpr() {}

func (*metaExpr) Eval(*EvalCtx) (value.Value, error) { return value.Missing{}, nil }

func (m *metaExpr) Optimize() (Expr, error) { return m, nil }

// --- shared optimize for the fold-iff-all-const operators (cmp/bool/not/cond/ifNull) ---

// optFold optimizes the children in place and, if they are all constant, folds the node to a Constant
// (surfacing any constant eval error at parse, ExpressionNary::optimize). Switch and let override this.
func optFold(node Expr, args []Expr) (Expr, error) {
	if err := optimizeKids(args); err != nil {
		return nil, err
	}
	folded, err := foldIfConst(node, args)
	if err != nil {
		return nil, err
	}
	if folded != nil {
		return folded, nil
	}
	return node, nil
}

// unimplementedExprOps is every aggregation-expression operator the r8.0.23 source registers that M.3
// does not yet implement (names without the '$'). Recognized → loud Unimplemented, so an unknown name
// (168) stays distinct from a known-but-pending one. Generated from the REGISTER_*_EXPRESSION set.
var unimplementedExprOps = map[string]bool{
	"_internalFindAllValuesAtPath": true,
	"_internalFleBetween":          true,
	"_internalFleEq":               true,
	"_internalJsEmit":              true,
	"_internalKeyStringValue":      true,
	"_internalSortKey":             true,
	"avg":                          true,
	"dateFromString":               true,
	"firstN":                       true,
	"function":                     true,
	"lastN":                        true,
	"max":                          true,
	"maxN":                         true,
	"median":                       true,
	"min":                          true,
	"minN":                         true,
	"percentile":                   true,
	"stdDevPop":                    true,
	"stdDevSamp":                   true,
	"sum":                          true,
}
