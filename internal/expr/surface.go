package expr

import (
	"math"
	"sync"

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
		exprOpRegistry = surface.NewRegistry[exprParser](surface.FamilyExpr, func(name string) error {
			return mongoerr.Newf(mongoerr.CodeInvalidPipelineOperator, "Unrecognized expression '%s'", name)
		}, exprEntries())
	})
	return exprOpRegistry
}

func exprEntries() []surface.Entry[exprParser] {
	entries := []surface.Entry[exprParser]{
		exprOp("$eq", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpEQ, rv, pc) }),
		exprOp("$ne", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpNE, rv, pc) }),
		exprOp("$lt", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpLT, rv, pc) }),
		exprOp("$lte", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpLTE, rv, pc) }),
		exprOp("$gt", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpGT, rv, pc) }),
		exprOp("$gte", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpGTE, rv, pc) }),
		exprOp("$cmp", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCmp(cmpCMP, rv, pc) }),
		exprOp("$and", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseBool(false, rv, pc) }),
		exprOp("$or", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseBool(true, rv, pc) }),
		exprOp("$not", parseNot),
		exprOp("$cond", parseCond),
		exprOp("$ifNull", parseIfNull),
		exprOp("$switch", parseSwitch),
		exprOp("$let", parseLet),
		exprOp("$literal", func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseLiteral(rv) }),
		exprOp("$const", func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseLiteral(rv) }),
		exprOp("$meta", func(rv bson.RawValue, _ *parseCtx) (Expr, error) { return parseMeta(rv) },
			metaParseError("project non-string argument", surface.EvidenceCaseMetaNonString),
			metaParseError("project unknown name", surface.EvidenceCaseMetaUnknownName),
			metaParseError("project score feature flag", surface.EvidenceCaseMetaScoreFeatureFlag),
			metaParseError("project scoreDetails feature flag", surface.EvidenceCaseMetaScoreDetailsFeatureFlag),
		),
		exprOp("$add", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &addExpr{args: a} })
		}, parity("$add", "decimal+int/long", surface.CompareByteExact)),
		exprOp("$multiply", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseVariadicArith(rv, pc, func(a []Expr) Expr { return &multiplyExpr{args: a} })
		}, parity("$multiply", "decimal+int/long", surface.CompareByteExact)),
		exprOp("$subtract", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$subtract", rv, pc, func(a []Expr) Expr { return &subtractExpr{args: a} })
		}, parity("$subtract", "decimal+int/long", surface.CompareByteExact)),
		exprOp("$divide", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$divide", rv, pc, func(a []Expr) Expr { return &divideExpr{args: a} })
		}, parity("$divide", "decimal+int/long", surface.CompareByteExact)),
		exprOp("$mod", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBinaryArith("$mod", rv, pc, func(a []Expr) Expr { return &modExpr{args: a} })
		}, parity("$mod", "decimal+int/long", surface.CompareByteExact)),
		exprOp("$size", parseSize),
		exprOp("$arrayElemAt", parseArrayElemAt),
		exprOp("$first", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseFirstLast("$first", rv, pc) }),
		exprOp("$last", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseFirstLast("$last", rv, pc) }),
		exprOp("$map", parseMap),
		exprOp("$filter", parseFilter),
		exprOp("$reduce", parseReduce),
		exprOp("$concatArrays", parseConcatArrays),
		exprOp("$in", parseIn),
		exprOp("$setUnion", parseSetUnion),
		exprOp("$setIntersection", parseSetIntersection),
		exprOp("$setDifference", parseSetDifference),
		exprOp("$setEquals", parseSetEquals),
		exprOp("$setIsSubset", parseSetIsSubset),
		exprOp("$reverseArray", parseReverseArray),
		exprOp("$slice", parseSlice),
		exprOp("$indexOfArray", parseIndexOfArray),
		exprOp("$range", parseRange),
		exprOp("$sortArray", parseSortArray),
		exprOp("$zip", parseZip),
		exprOp("$anyElementTrue", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseElementsTrue(false, "$anyElementTrue", rv, pc)
		}),
		exprOp("$allElementsTrue", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseElementsTrue(true, "$allElementsTrue", rv, pc)
		}),
		exprOp("$mergeObjects", parseMergeObjects),
		exprOp("$objectToArray", parseObjectToArray),
		exprOp("$arrayToObject", parseArrayToObject),
		exprOp("$regexMatch", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexMatch", regexMatchKind)(rv, pc)
		}),
		exprOp("$regexFind", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexFind", regexFindKind)(rv, pc)
		}),
		exprOp("$regexFindAll", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseRegexExpr("$regexFindAll", regexFindAllKind)(rv, pc)
		}),
		exprOp("$concat", parseConcat),
		exprOp("$strLenBytes", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseStrLen("$strLenBytes", false, mongoerr.CodeStrLenBytesType)(rv, pc)
		}),
		exprOp("$strLenCP", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseStrLen("$strLenCP", true, mongoerr.CodeStrLenCPType)(rv, pc)
		}),
		exprOp("$toLower", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCase("$toLower", false)(rv, pc) }),
		exprOp("$toUpper", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseCase("$toUpper", true)(rv, pc) }),
		exprOp("$strcasecmp", parseStrcasecmp),
		exprOp("$substrBytes", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSubstrBytes("$substrBytes")(rv, pc) }),
		exprOp("$substr", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSubstrBytes("$substrBytes")(rv, pc) }),
		exprOp("$substrCP", parseSubstrCP),
		exprOp("$split", parseSplit),
		exprOp("$trim", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$trim", true, true)(rv, pc) }),
		exprOp("$ltrim", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$ltrim", true, false)(rv, pc) }),
		exprOp("$rtrim", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseTrim("$rtrim", false, true)(rv, pc) }),
		exprOp("$indexOfBytes", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseIndexOfStr("$indexOfBytes", false)(rv, pc)
		}),
		exprOp("$indexOfCP", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseIndexOfStr("$indexOfCP", true)(rv, pc) }),
		exprOp("$replaceOne", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseReplace("$replaceOne", false)(rv, pc) }),
		exprOp("$replaceAll", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseReplace("$replaceAll", true)(rv, pc) }),
		exprOp("$bitAnd", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitAnd", -1, func(a, b int64) int64 { return a & b })(rv, pc)
		}),
		exprOp("$bitOr", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitOr", 0, func(a, b int64) int64 { return a | b })(rv, pc)
		}),
		exprOp("$bitXor", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseBitwise("$bitXor", 0, func(a, b int64) int64 { return a ^ b })(rv, pc)
		}),
		exprOp("$bitNot", parseBitNot),
		exprOp("$type", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSingleArg("$type", typeOf)(rv, pc) }),
		exprOp("$isArray", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$isArray", isArrayOf)(rv, pc)
		}),
		exprOp("$isNumber", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$isNumber", isNumberOf)(rv, pc)
		}),
		exprOp("$binarySize", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$binarySize", binarySizeOf)(rv, pc)
		}),
		exprOp("$bsonSize", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$bsonSize", bsonSizeOf)(rv, pc)
		}),
		exprOp("$getField", parseGetField),
		exprOp("$setField", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSetField("$setField", false)(rv, pc) }),
		exprOp("$unsetField", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseSetField("$unsetField", true)(rv, pc) }),
		exprOp("$dateToParts", parseDateToParts),
		exprOp("$dateFromParts", parseDateFromParts),
		exprOp("$dateAdd", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseDateArith("$dateAdd", false)(rv, pc) }),
		exprOp("$dateSubtract", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseDateArith("$dateSubtract", true)(rv, pc)
		}),
		exprOp("$dateDiff", parseDateDiff),
		exprOp("$dateTrunc", parseDateTrunc),
		exprOp("$dateToString", parseDateToString),
		exprOp("$tsSecond", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$tsSecond", tsSecondOf)(rv, pc)
		}),
		exprOp("$tsIncrement", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleArg("$tsIncrement", tsIncrementOf)(rv, pc)
		}),
		exprOp("$toHashedIndexKey", parseToHashedIndexKey),
		exprOp("$rand", parseRand),
		exprOp("$expr", parseOperand),
		exprOp("$convert", parseConvert),
		exprOp("$toString", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toString", "string", "auto", -1)(rv, pc)
		}),
		exprOp("$toBool", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toBool", "bool", "", -1)(rv, pc)
		}),
		exprOp("$toInt", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toInt", "int", "", -1)(rv, pc)
		}),
		exprOp("$toLong", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toLong", "long", "", -1)(rv, pc)
		}),
		exprOp("$toDouble", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDouble", "double", "", -1)(rv, pc)
		}),
		exprOp("$toDecimal", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDecimal", "decimal", "", -1)(rv, pc)
		}),
		exprOp("$toDate", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toDate", "date", "", -1)(rv, pc)
		}),
		exprOp("$toObjectId", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toObjectId", "objectId", "", -1)(rv, pc)
		}),
		exprOp("$toUUID", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseConvertAlias("$toUUID", "binData", "uuid", 4)(rv, pc)
		}),
		exprOp("$round", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseRoundTrunc("$round", true, rv, pc) }),
		exprOp("$trunc", func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseRoundTrunc("$trunc", false, rv, pc) }),
	}

	for _, op := range []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond", "$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"} {
		op := op
		entries = append(entries, exprOp(op, func(rv bson.RawValue, pc *parseCtx) (Expr, error) { return parseDateExtract(op)(rv, pc) }))
	}
	entries = append(entries,
		exprOp("$abs", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$abs", absNumeric, decAbsFn)(rv, pc)
		}, exactMathGuarantees("$abs")...),
		exprOp("$ceil", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$ceil", ceilNumeric, decCeilFn)(rv, pc)
		}, exactMathGuarantees("$ceil")...),
		exprOp("$floor", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$floor", floorNumeric, decFloorFn)(rv, pc)
		}, exactMathGuarantees("$floor")...),
		exprOp("$sqrt", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sqrt", sqrtNumeric, decSqrtFn)(rv, pc)
		}, exactMathGuarantees("$sqrt")...),
		exprOp("$exp", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$exp", expNumeric, nil)(rv, pc)
		}, transcendentalGuarantees("$exp")...),
		exprOp("$ln", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$ln", lnNumeric, nil)(rv, pc)
		}, transcendentalGuarantees("$ln")...),
		exprOp("$log10", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$log10", log10Numeric, nil)(rv, pc)
		}, transcendentalGuarantees("$log10")...),
		exprOp("$log", parseLog, transcendentalGuarantees("$log")...),
		exprOp("$pow", parsePow, transcendentalGuarantees("$pow")...),
		exprOp("$sin", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sin", trigBounded("$sin", math.Sin, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		}, trigGuarantees("$sin")...),
		exprOp("$cos", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$cos", trigBounded("$cos", math.Cos, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		}, trigGuarantees("$cos")...),
		exprOp("$tan", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$tan", trigBounded("$tan", math.Tan, math.Inf(-1), math.Inf(1), false), nil)(rv, pc)
		}, trigGuarantees("$tan")...),
		exprOp("$asin", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$asin", trigBounded("$asin", math.Asin, -1, 1, true), nil)(rv, pc)
		}, trigGuarantees("$asin")...),
		exprOp("$acos", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$acos", trigBounded("$acos", math.Acos, -1, 1, true), nil)(rv, pc)
		}, trigGuarantees("$acos")...),
		exprOp("$atanh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$atanh", trigBounded("$atanh", math.Atanh, -1, 1, true), nil)(rv, pc)
		}, trigGuarantees("$atanh")...),
		exprOp("$acosh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$acosh", trigBounded("$acosh", math.Acosh, 1, math.Inf(1), true), nil)(rv, pc)
		}, trigGuarantees("$acosh")...),
		exprOp("$atan", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$atan", trigUnbounded(math.Atan), nil)(rv, pc)
		}, trigGuarantees("$atan")...),
		exprOp("$sinh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$sinh", trigUnbounded(math.Sinh), nil)(rv, pc)
		}, trigGuarantees("$sinh")...),
		exprOp("$cosh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$cosh", trigUnbounded(math.Cosh), nil)(rv, pc)
		}, trigGuarantees("$cosh")...),
		exprOp("$tanh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$tanh", trigUnbounded(math.Tanh), nil)(rv, pc)
		}, trigGuarantees("$tanh")...),
		exprOp("$asinh", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$asinh", trigUnbounded(math.Asinh), nil)(rv, pc)
		}, trigGuarantees("$asinh")...),
		exprOp("$atan2", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseTwoNumeric("$atan2", atan2Numeric)(rv, pc)
		}, trigGuarantees("$atan2")...),
		exprOp("$degreesToRadians", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$degreesToRadians", degreeRadian(math.Pi/180.0), nil)(rv, pc)
		}, trigGuarantees("$degreesToRadians")...),
		exprOp("$radiansToDegrees", func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
			return parseSingleNumeric("$radiansToDegrees", degreeRadian(180.0/math.Pi), nil)(rv, pc)
		}, trigGuarantees("$radiansToDegrees")...),
	)
	for _, name := range unimplementedExprNames {
		op := "$" + name
		entries = append(entries, exprOpUnimplemented(op, unimplementedGuarantees(op)...))
	}
	return entries
}

func exprOp(name string, parse exprParser, guarantees ...surface.Guarantee) surface.Entry[exprParser] {
	return surface.Entry[exprParser]{Name: name, Atom: surface.Atom{Family: surface.FamilyExpr, Name: name}, Exec: parse, Guarantees: guarantees}
}

func exprOpUnimplemented(name string, guarantees ...surface.Guarantee) surface.Entry[exprParser] {
	return exprOp(name, func(bson.RawValue, *parseCtx) (Expr, error) { return nil, mongoerr.Unimplemented(name) }, guarantees...)
}

// SurfaceGuarantees returns expression-family guarantee rows declared by this package. Fixture evidence is
// attached by mongotest to these rows.
func SurfaceGuarantees() []surface.Guarantee { return expressionRegistry().Guarantees() }

func exactMathGuarantees(name string) []surface.Guarantee {
	return []surface.Guarantee{
		parity(name, "int/long/double", surface.CompareLogicalOrdered),
		parity(name, "decimal", surface.CompareByteExact),
	}
}

func transcendentalGuarantees(name string) []surface.Guarantee {
	return []surface.Guarantee{
		parity(name, "int/long/double", surface.CompareBoundedDoubleApprox),
		failLoud(name, "decimal", surface.PlacementEvalTime, "docs/issues/decimal-math-ops.md"),
	}
}

func trigGuarantees(name string) []surface.Guarantee { return transcendentalGuarantees(name) }

func unimplementedGuarantees(name string) []surface.Guarantee {
	switch name {
	case "$sum":
		return []surface.Guarantee{failLoud(name, "accumulator expression spelling", surface.PlacementParseTime, "")}
	case "$function":
		return []surface.Guarantee{failLoud(name, "javascript runtime", surface.PlacementParseTime, "")}
	default:
		return nil
	}
}

func parity(name, region string, cmp surface.Compare) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: surface.FamilyExpr, Name: name},
		Region:      region,
		Expectation: surface.ExpectationParity,
		Compare:     cmp,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   surface.PlacementEvalTime,
		Evidence:    surface.Evidence{Runner: surface.EvidenceExprParity},
	}
}

func failLoud(name, region string, placement surface.Placement, issue string) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: surface.FamilyExpr, Name: name},
		Region:      region,
		Expectation: surface.ExpectationFailLoud,
		Compare:     surface.CompareOracleOKMonckoUnsupported,
		Oracle:      surface.OracleStandaloneOK,
		Placement:   placement,
		Evidence:    surface.Evidence{Runner: surface.EvidenceFailLoud},
		Issue:       issue,
	}
}

func metaParseError(region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Guarantee{
		Atom:        surface.Atom{Family: surface.FamilyExpr, Name: "$meta"},
		Region:      region,
		Expectation: surface.ExpectationError,
		Compare:     surface.CompareErrorCode,
		Oracle:      surface.OracleStandaloneRejects,
		Placement:   surface.PlacementParseTime,
		Evidence:    surface.Evidence{Runner: surface.EvidenceMetaParseError, Cases: []surface.EvidenceCase{evidenceCase}},
	}
}

// unimplementedExprNames is every aggregation-expression operator the r8.0.23 source registers that M.3
// does not yet implement (names without the '$'). Recognized entries loud-fail, distinct from a truly
// unregistered expression name.
var unimplementedExprNames = []string{
	"_internalFindAllValuesAtPath",
	"_internalFleBetween",
	"_internalFleEq",
	"_internalJsEmit",
	"_internalKeyStringValue",
	"_internalSortKey",
	"avg",
	"dateFromString",
	"firstN",
	"function",
	"lastN",
	"max",
	"maxN",
	"median",
	"min",
	"minN",
	"percentile",
	"stdDevPop",
	"stdDevSamp",
	"sum",
}
