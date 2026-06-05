package expr

import (
	"errors"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestInternalExpressionsAreRecognizedUnimplemented(t *testing.T) {
	for _, name := range []string{
		"$_internalFleEq",
		"$_internalFleBetween",
		"$_internalFindAllValuesAtPath",
		"$_internalKeyStringValue",
		"$_internalJsEmit",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(rawExpr(t, name))
			assertExprCode(t, err, mongoerr.CodeCommandNotSupported)
		})
	}
}

func TestUnknownExpressionRemainsInvalidPipelineOperator(t *testing.T) {
	_, err := Parse(rawExpr(t, "$nosuchExpr"))
	assertExprCode(t, err, mongoerr.CodeInvalidPipelineOperator)
}

func TestSourceDerivedExpressionRegistryCatalogue(t *testing.T) {
	for _, name := range sourceExpressionNames {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(rawExpr(t, "$"+name))
			var ce *mongoerr.CommandError
			if errors.As(err, &ce) && ce.Code == mongoerr.CodeInvalidPipelineOperator {
				t.Fatalf("source-registered expression parsed as unknown: %v", err)
			}
		})
	}
}

func rawExpr(t *testing.T, op string) bson.RawValue {
	t.Helper()
	raw, err := bson.Marshal(bson.D{{Key: "expr", Value: bson.D{{Key: op, Value: 1}}}})
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw).Lookup("expr")
}

func assertExprCode(t *testing.T, err error, code mongoerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %d", code)
	}
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongoerr.CommandError, got %T: %v", err, err)
	}
	if ce.Code != code {
		t.Fatalf("code = %d, want %d; err=%v", ce.Code, code, err)
	}
}

var sourceExpressionNames = []string{
	// Source-derived from MongoDB 8.0.23 REGISTER_*EXPRESSION macros, excluding test-only registrations.
	"abs",
	"acos",
	"acosh",
	"add",
	"allElementsTrue",
	"and",
	"anyElementTrue",
	"arrayElemAt",
	"arrayToObject",
	"asin",
	"asinh",
	"atan",
	"atan2",
	"atanh",
	"avg",
	"binarySize",
	"bitAnd",
	"bitNot",
	"bitOr",
	"bitXor",
	"bsonSize",
	"ceil",
	"cmp",
	"concat",
	"concatArrays",
	"cond",
	"const",
	"convert",
	"cos",
	"cosh",
	"dateAdd",
	"dateDiff",
	"dateFromParts",
	"dateFromString",
	"dateSubtract",
	"dateToParts",
	"dateToString",
	"dateTrunc",
	"dayOfMonth",
	"dayOfWeek",
	"dayOfYear",
	"degreesToRadians",
	"divide",
	"eq",
	"exp",
	"expr",
	"filter",
	"first",
	"firstN",
	"floor",
	"function",
	"getField",
	"gt",
	"gte",
	"hour",
	"ifNull",
	"in",
	"indexOfArray",
	"indexOfBytes",
	"indexOfCP",
	"isArray",
	"isNumber",
	"isoDayOfWeek",
	"isoWeek",
	"isoWeekYear",
	"last",
	"lastN",
	"let",
	"literal",
	"ln",
	"log",
	"log10",
	"lt",
	"lte",
	"ltrim",
	"map",
	"max",
	"maxN",
	"meta",
	"median",
	"mergeObjects",
	"millisecond",
	"min",
	"minN",
	"minute",
	"mod",
	"month",
	"multiply",
	"ne",
	"not",
	"objectToArray",
	"or",
	"percentile",
	"pow",
	"rand",
	"range",
	"radiansToDegrees",
	"reduce",
	"regexFind",
	"regexFindAll",
	"regexMatch",
	"replaceAll",
	"replaceOne",
	"reverseArray",
	"round",
	"rtrim",
	"second",
	"setDifference",
	"setEquals",
	"setField",
	"setIntersection",
	"setIsSubset",
	"setUnion",
	"sin",
	"sinh",
	"size",
	"slice",
	"sortArray",
	"split",
	"sqrt",
	"stdDevPop",
	"stdDevSamp",
	"strcasecmp",
	"strLenBytes",
	"strLenCP",
	"substr",
	"substrBytes",
	"substrCP",
	"subtract",
	"sum",
	"switch",
	"tan",
	"tanh",
	"toBool",
	"toDate",
	"toDecimal",
	"toDouble",
	"toHashedIndexKey",
	"toInt",
	"toLong",
	"toLower",
	"toObjectId",
	"toString",
	"toUpper",
	"toUUID",
	"trim",
	"trunc",
	"tsIncrement",
	"tsSecond",
	"type",
	"unsetField",
	"week",
	"year",
	"zip",
	"_internalFindAllValuesAtPath",
	"_internalFleBetween",
	"_internalFleEq",
	"_internalJsEmit",
	"_internalKeyStringValue",
	"_internalSortKey",
}
