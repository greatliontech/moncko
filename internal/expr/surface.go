package expr

import (
	"math"
	"sync"

	"github.com/greatliontech/moncko/internal/accumulator"
	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type exprParser func(bson.RawValue, *parseCtx) (Expr, error)

var (
	exprOpRegistryOnce sync.Once
	exprOpRegistry     surface.Registry[exprParser]
)

func expressionRegistry() surface.Registry[exprParser] {
	exprOpRegistryOnce.Do(func() {
		exprOpRegistry = surface.Bind(catalogue.Expressions(), exprParsers())
	})
	return exprOpRegistry
}

// exprParsers binds the implemented aggregation-expression operators. Every name must be an expression
// the catalogue declares — surface.Bind enforces it; declared operators absent here dispatch to loud
// Unimplemented (docs/design/surface.md §6).
func exprParsers() map[string]exprParser {
	parsers := map[string]exprParser{
		"$eq":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpEQ, rv, pc) },
		"$ne":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpNE, rv, pc) },
		"$lt":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpLT, rv, pc) },
		"$lte":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpLTE, rv, pc) },
		"$gt":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpGT, rv, pc) },
		"$gte":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpGTE, rv, pc) },
		"$cmp":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpCMP, rv, pc) },
		"$and":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseBool(false, rv, pc) },
		"$or":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseBool(true, rv, pc) },
		"$not":     parseNot,
		"$cond":    parseCond,
		"$ifNull":  parseIfNull,
		"$switch":  parseSwitch,
		"$let":     parseLet,
		"$literal": func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseLiteral(rv) },
		"$const":   func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseLiteral(rv) },
		"$meta":    func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseMeta(rv) },
		// Accumulators mongod also exposes as aggregation expressions (ExpressionFromAccumulator) — reusing the
		// shared internal/accumulator kernels the $group stage drives.
		"$sum":        parseAccumExpr(accumulator.Sum),
		"$avg":        parseAccumExpr(accumulator.Avg),
		"$min":        parseAccumExpr(accumulator.MinExpr),
		"$max":        parseAccumExpr(accumulator.MaxExpr),
		"$stdDevPop":  parseAccumExpr(accumulator.StdDevPop),
		"$stdDevSamp": parseAccumExpr(accumulator.StdDevSamp),
		// The {n, input} accumulators (ExpressionFromAccumulatorN) — input must be an array.
		"$minN":   parseAccumNExpr(mongoerr.CodeNAccMinMaxSpec, accumulator.MinN),
		"$maxN":   parseAccumNExpr(mongoerr.CodeNAccMinMaxSpec, accumulator.MaxN),
		"$firstN": parseAccumNExpr(mongoerr.CodeNAccFirstLastSpec, accumulator.FirstN),
		"$lastN":  parseAccumNExpr(mongoerr.CodeNAccFirstLastSpec, accumulator.LastN),
		"$add": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &addExpr{args: a} })
		},
		"$multiply": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &multiplyExpr{args: a} })
		},
		"$subtract": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$subtract", rv, pc, func(a []Expr) Expr { return &subtractExpr{args: a} })
		},
		"$divide": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$divide", rv, pc, func(a []Expr) Expr { return &divideExpr{args: a} })
		},
		"$mod": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$mod", rv, pc, func(a []Expr) Expr { return &modExpr{args: a} })
		},
		"$size":            parseSize,
		"$arrayElemAt":     parseArrayElemAt,
		"$first":           func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseFirstLast("$first", rv, pc) },
		"$last":            func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseFirstLast("$last", rv, pc) },
		"$map":             parseMap,
		"$filter":          parseFilter,
		"$reduce":          parseReduce,
		"$concatArrays":    parseConcatArrays,
		"$in":              parseIn,
		"$setUnion":        parseSetUnion,
		"$setIntersection": parseSetIntersection,
		"$setDifference":   parseSetDifference,
		"$setEquals":       parseSetEquals,
		"$setIsSubset":     parseSetIsSubset,
		"$reverseArray":    parseReverseArray,
		"$slice":           parseSlice,
		"$indexOfArray":    parseIndexOfArray,
		"$range":           parseRange,
		"$sortArray":       parseSortArray,
		"$zip":             parseZip,
		"$anyElementTrue": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseElementsTrue(false, "$anyElementTrue", rv, pc)
		},
		"$allElementsTrue": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseElementsTrue(true, "$allElementsTrue", rv, pc)
		},
		"$mergeObjects":  parseMergeObjects,
		"$objectToArray": parseObjectToArray,
		"$arrayToObject": parseArrayToObject,
		"$regexMatch": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexMatch", regexMatchKind)(rv, pc)
		},
		"$regexFind": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexFind", regexFindKind)(rv, pc)
		},
		"$regexFindAll": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexFindAll", regexFindAllKind)(rv, pc)
		},
		"$concat": parseConcat,
		"$strLenBytes": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseStrLen("$strLenBytes", false, mongoerr.CodeStrLenBytesType)(rv, pc)
		},
		"$strLenCP": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseStrLen("$strLenCP", true, mongoerr.CodeStrLenCPType)(rv, pc)
		},
		"$toLower":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCase("$toLower", false)(rv, pc) },
		"$toUpper":     func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCase("$toUpper", true)(rv, pc) },
		"$strcasecmp":  parseStrcasecmp,
		"$substrBytes": func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSubstrBytes("$substrBytes")(rv, pc) },
		"$substr":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSubstrBytes("$substrBytes")(rv, pc) },
		"$substrCP":    parseSubstrCP,
		"$split":       parseSplit,
		"$trim":        func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$trim", true, true)(rv, pc) },
		"$ltrim":       func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$ltrim", true, false)(rv, pc) },
		"$rtrim":       func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$rtrim", false, true)(rv, pc) },
		"$indexOfBytes": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseIndexOfStr("$indexOfBytes", false)(rv, pc)
		},
		"$indexOfCP":  func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseIndexOfStr("$indexOfCP", true)(rv, pc) },
		"$replaceOne": func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseReplace("$replaceOne", false)(rv, pc) },
		"$replaceAll": func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseReplace("$replaceAll", true)(rv, pc) },
		"$bitAnd": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitAnd", -1, func(a, b int64) int64 { return a & b })(rv, pc)
		},
		"$bitOr": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitOr", 0, func(a, b int64) int64 { return a | b })(rv, pc)
		},
		"$bitXor": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitXor", 0, func(a, b int64) int64 { return a ^ b })(rv, pc)
		},
		"$bitNot": parseBitNot,
		"$type":   func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSingleArg("$type", typeOf)(rv, pc) },
		"$isArray": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$isArray", isArrayOf)(rv, pc)
		},
		"$isNumber": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$isNumber", isNumberOf)(rv, pc)
		},
		"$binarySize": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$binarySize", binarySizeOf)(rv, pc)
		},
		"$bsonSize": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$bsonSize", bsonSizeOf)(rv, pc)
		},
		"$getField":      parseGetField,
		"$setField":      func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSetField("$setField", false)(rv, pc) },
		"$unsetField":    func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSetField("$unsetField", true)(rv, pc) },
		"$dateToParts":   parseDateToParts,
		"$dateFromParts": parseDateFromParts,
		"$dateAdd":       func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseDateArith("$dateAdd", false)(rv, pc) },
		"$dateSubtract": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseDateArith("$dateSubtract", true)(rv, pc)
		},
		"$dateDiff":     parseDateDiff,
		"$dateTrunc":    parseDateTrunc,
		"$dateToString": parseDateToString,
		"$tsSecond": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$tsSecond", tsSecondOf)(rv, pc)
		},
		"$tsIncrement": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$tsIncrement", tsIncrementOf)(rv, pc)
		},
		"$toHashedIndexKey": parseToHashedIndexKey,
		"$rand":             parseRand,
		"$expr":             parseOperand,
		"$convert":          parseConvert,
		"$toString": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toString", "string", "auto", -1)(rv, pc)
		},
		"$toBool": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toBool", "bool", "", -1)(rv, pc)
		},
		"$toInt": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toInt", "int", "", -1)(rv, pc)
		},
		"$toLong": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toLong", "long", "", -1)(rv, pc)
		},
		"$toDouble": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDouble", "double", "", -1)(rv, pc)
		},
		"$toDecimal": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDecimal", "decimal", "", -1)(rv, pc)
		},
		"$toDate": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDate", "date", "", -1)(rv, pc)
		},
		"$toObjectId": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toObjectId", "objectId", "", -1)(rv, pc)
		},
		"$toUUID": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toUUID", "binData", "uuid", 4)(rv, pc)
		},
		"$round": func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseRoundTrunc("$round", true, rv, pc) },
		"$trunc": func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseRoundTrunc("$trunc", false, rv, pc) },
		"$abs": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$abs", absNumeric, decAbsFn)(rv, pc)
		},
		"$ceil": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$ceil", ceilNumeric, decCeilFn)(rv, pc)
		},
		"$floor": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$floor", floorNumeric, decFloorFn)(rv, pc)
		},
		"$sqrt": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sqrt", sqrtNumeric, decSqrtFn)(rv, pc)
		},
		"$exp": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$exp", expNumeric, nil)(rv, pc)
		},
		"$ln": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$ln", lnNumeric, nil)(rv, pc)
		},
		"$log10": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$log10", log10Numeric, nil)(rv, pc)
		},
		"$log": parseLog,
		"$pow": parsePow,
		"$sin": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sin", trigBounded("$sin", math.Sin, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		},
		"$cos": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$cos", trigBounded("$cos", math.Cos, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		},
		"$tan": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$tan", trigBounded("$tan", math.Tan, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		},
		"$asin": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$asin", trigBounded("$asin", math.Asin, -1, 1, true), nil)(rv, pc)
		},
		"$acos": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$acos", trigBounded("$acos", math.Acos, -1, 1, true), nil)(rv, pc)
		},
		"$atanh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$atanh", trigBounded("$atanh", math.Atanh, -1, 1, true), nil)(rv, pc)
		},
		"$acosh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$acosh", trigBounded("$acosh", math.Acosh, 1, math.Inf(1), true), nil)(rv, pc)
		},
		"$atan": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$atan", trigUnbounded(math.Atan), nil)(rv, pc)
		},
		"$sinh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sinh", trigUnbounded(math.Sinh), nil)(rv, pc)
		},
		"$cosh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$cosh", trigUnbounded(math.Cosh), nil)(rv, pc)
		},
		"$tanh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$tanh", trigUnbounded(math.Tanh), nil)(rv, pc)
		},
		"$asinh": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$asinh", trigUnbounded(math.Asinh), nil)(rv, pc)
		},
		"$atan2": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseTwoNumeric("$atan2", atan2Numeric)(rv, pc)
		},
		"$degreesToRadians": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$degreesToRadians", degreeRadian(math.Pi/180.0), nil)(rv, pc)
		},
		"$radiansToDegrees": func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$radiansToDegrees", degreeRadian(180.0/math.Pi), nil)(rv, pc)
		},
	}

	for _, op := range []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond", "$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"} {
		parsers[op] = func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseDateExtract(op)(rv, pc) }
	}
	return parsers
}
