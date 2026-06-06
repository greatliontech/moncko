package catalogue

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
)

// Expressions returns the data-only aggregation-expression spine: every recognized expression operator
// and its guarantee rows. internal/expr binds parsers to the implemented subset; the rest are
// recognized-but-unimplemented and dispatch to the loud Unimplemented error (docs/design/surface.md §6).
func Expressions() surface.FamilyCatalogue {
	return surface.NewFamilyCatalogue(surface.FamilyExpr, unknownExpr, unimplementedExpr, exprDecls())
}

func unknownExpr(name string) error {
	return mongoerr.Newf(mongoerr.CodeInvalidPipelineOperator, "Unrecognized expression '%s'", name)
}

func unimplementedExpr(name string) error { return mongoerr.Unimplemented(name) }

func exprAtom(name string, guarantees ...surface.Guarantee) surface.AtomDecl {
	return surface.AtomDecl{Atom: surface.Atom{Name: name}, Guarantees: guarantees}
}

func exprDecls() []surface.AtomDecl {
	decls := []surface.AtomDecl{
		exprAtom("$eq"),
		exprAtom("$ne"),
		exprAtom("$lt"),
		exprAtom("$lte"),
		exprAtom("$gt"),
		exprAtom("$gte"),
		exprAtom("$cmp"),
		exprAtom("$and"),
		exprAtom("$or"),
		exprAtom("$not"),
		exprAtom("$cond"),
		exprAtom("$ifNull"),
		exprAtom("$switch"),
		exprAtom("$let"),
		exprAtom("$literal"),
		exprAtom("$const"),
		exprAtom("$meta",
			metaParseError("project non-string argument", surface.EvidenceCaseMetaNonString),
			metaParseError("project unknown name", surface.EvidenceCaseMetaUnknownName),
			metaParseError("project score feature flag", surface.EvidenceCaseMetaScoreFeatureFlag),
			metaParseError("project scoreDetails feature flag", surface.EvidenceCaseMetaScoreDetailsFeatureFlag),
		),
		exprAtom("$add", parity("$add", "decimal+int/long", surface.CompareByteExact)),
		exprAtom("$multiply", parity("$multiply", "decimal+int/long", surface.CompareByteExact)),
		exprAtom("$subtract", parity("$subtract", "decimal+int/long", surface.CompareByteExact)),
		exprAtom("$divide", parity("$divide", "decimal+int/long", surface.CompareByteExact)),
		exprAtom("$mod", parity("$mod", "decimal+int/long", surface.CompareByteExact)),
		exprAtom("$size"),
		exprAtom("$arrayElemAt"),
		exprAtom("$first"),
		exprAtom("$last"),
		exprAtom("$map"),
		exprAtom("$filter"),
		exprAtom("$reduce"),
		exprAtom("$concatArrays"),
		exprAtom("$in"),
		exprAtom("$setUnion"),
		exprAtom("$setIntersection"),
		exprAtom("$setDifference"),
		exprAtom("$setEquals"),
		exprAtom("$setIsSubset"),
		exprAtom("$reverseArray"),
		exprAtom("$slice"),
		exprAtom("$indexOfArray"),
		exprAtom("$range"),
		exprAtom("$sortArray"),
		exprAtom("$zip"),
		exprAtom("$anyElementTrue"),
		exprAtom("$allElementsTrue"),
		exprAtom("$mergeObjects"),
		exprAtom("$objectToArray"),
		exprAtom("$arrayToObject"),
		exprAtom("$regexMatch"),
		exprAtom("$regexFind"),
		exprAtom("$regexFindAll"),
		exprAtom("$concat"),
		exprAtom("$strLenBytes"),
		exprAtom("$strLenCP"),
		exprAtom("$toLower"),
		exprAtom("$toUpper"),
		exprAtom("$strcasecmp"),
		exprAtom("$substrBytes"),
		exprAtom("$substr"),
		exprAtom("$substrCP"),
		exprAtom("$split"),
		exprAtom("$trim"),
		exprAtom("$ltrim"),
		exprAtom("$rtrim"),
		exprAtom("$indexOfBytes"),
		exprAtom("$indexOfCP"),
		exprAtom("$replaceOne"),
		exprAtom("$replaceAll"),
		exprAtom("$bitAnd"),
		exprAtom("$bitOr"),
		exprAtom("$bitXor"),
		exprAtom("$bitNot"),
		exprAtom("$type"),
		exprAtom("$isArray"),
		exprAtom("$isNumber"),
		exprAtom("$binarySize"),
		exprAtom("$bsonSize"),
		exprAtom("$getField"),
		exprAtom("$setField"),
		exprAtom("$unsetField"),
		exprAtom("$dateToParts"),
		exprAtom("$dateFromParts"),
		exprAtom("$dateAdd"),
		exprAtom("$dateSubtract"),
		exprAtom("$dateDiff"),
		exprAtom("$dateTrunc"),
		exprAtom("$dateToString"),
		exprAtom("$tsSecond"),
		exprAtom("$tsIncrement"),
		exprAtom("$toHashedIndexKey"),
		exprAtom("$rand"),
		exprAtom("$expr"),
		exprAtom("$convert"),
		exprAtom("$toString"),
		exprAtom("$toBool"),
		exprAtom("$toInt"),
		exprAtom("$toLong"),
		exprAtom("$toDouble"),
		exprAtom("$toDecimal"),
		exprAtom("$toDate"),
		exprAtom("$toObjectId"),
		exprAtom("$toUUID"),
		exprAtom("$round"),
		exprAtom("$trunc"),
	}

	for _, op := range dateExtractExprNames {
		decls = append(decls, exprAtom(op))
	}

	decls = append(decls,
		exprAtom("$abs", exactMathGuarantees("$abs")...),
		exprAtom("$ceil", exactMathGuarantees("$ceil")...),
		exprAtom("$floor", exactMathGuarantees("$floor")...),
		exprAtom("$sqrt", exactMathGuarantees("$sqrt")...),
		exprAtom("$exp", transcendentalGuarantees("$exp")...),
		exprAtom("$ln", transcendentalGuarantees("$ln")...),
		exprAtom("$log10", transcendentalGuarantees("$log10")...),
		exprAtom("$log", transcendentalGuarantees("$log")...),
		exprAtom("$pow", transcendentalGuarantees("$pow")...),
		exprAtom("$sin", trigGuarantees("$sin")...),
		exprAtom("$cos", trigGuarantees("$cos")...),
		exprAtom("$tan", trigGuarantees("$tan")...),
		exprAtom("$asin", trigGuarantees("$asin")...),
		exprAtom("$acos", trigGuarantees("$acos")...),
		exprAtom("$atanh", trigGuarantees("$atanh")...),
		exprAtom("$acosh", trigGuarantees("$acosh")...),
		exprAtom("$atan", trigGuarantees("$atan")...),
		exprAtom("$sinh", trigGuarantees("$sinh")...),
		exprAtom("$cosh", trigGuarantees("$cosh")...),
		exprAtom("$tanh", trigGuarantees("$tanh")...),
		exprAtom("$asinh", trigGuarantees("$asinh")...),
		exprAtom("$atan2", trigGuarantees("$atan2")...),
		exprAtom("$degreesToRadians", trigGuarantees("$degreesToRadians")...),
		exprAtom("$radiansToDegrees", trigGuarantees("$radiansToDegrees")...),
	)

	for _, name := range unimplementedExprNames {
		op := "$" + name
		decls = append(decls, exprAtom(op, unimplementedGuarantees(op)...))
	}
	return decls
}

func parity(name, region string, cmp surface.Compare) surface.Guarantee {
	return surface.RowAt(surface.EvidenceExprParity, surface.Atom{Name: name}, region, cmp, surface.PlacementEvalTime)
}

// numericKinds and decimalKinds are the operand kinds the math regions claim (docs/design/surface.md §3.1).
var numericKinds = []surface.OperandKind{surface.OperandInt, surface.OperandLong, surface.OperandDouble}
var decimalKinds = []surface.OperandKind{surface.OperandDecimal}

func exprParityRegion(name string, kinds []surface.OperandKind, cmp surface.Compare) surface.Region {
	return surface.Region{Name: name, Kinds: kinds, Runner: surface.EvidenceExprParity, Compare: cmp, Placement: surface.PlacementEvalTime}
}

// exactMathPartition is the input-space partition for the exact unary math operators ($abs/$ceil/$floor/
// $sqrt): logical-exact on int/long/double (the result may be int or double), byte-exact on decimal
// (docs/design/surface.md §3.1). The non-numeric (error) and null/missing regions are not yet declared —
// they land when the per-region generators widen to those kinds (the §11.5 widening pass).
func exactMathPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long/double", numericKinds, surface.CompareLogicalOrdered),
		exprParityRegion("decimal", decimalKinds, surface.CompareByteExact),
	}}
}

// transcendentalPartition is the partition for the transcendental unary math operators ($exp/$ln/$log10/
// $log/$pow) and trig: bounded-approx (libm low-bit divergence) on int/long/double; decimal stays fail-loud
// because ericlagergren is 1 ULP off mongod's Intel-BID (docs/issues/decimal-math-ops.md).
func transcendentalPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long/double", numericKinds, surface.CompareBoundedDoubleApprox),
		{Name: "decimal", Kinds: decimalKinds, Runner: surface.EvidenceFailLoud,
			Compare: surface.CompareOracleOKMonckoUnsupported, Placement: surface.PlacementEvalTime,
			Issue: "docs/issues/decimal-math-ops.md"},
	}}
}

func exactMathGuarantees(name string) []surface.Guarantee {
	return exactMathPartition().Rows(surface.Atom{Name: name})
}

func transcendentalGuarantees(name string) []surface.Guarantee {
	return transcendentalPartition().Rows(surface.Atom{Name: name})
}

func trigGuarantees(name string) []surface.Guarantee { return transcendentalGuarantees(name) }

func metaParseError(region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Row(surface.EvidenceMetaParseError, surface.Atom{Name: "$meta"}, region, evidenceCase)
}

func unimplementedGuarantees(name string) []surface.Guarantee {
	switch name {
	case "$sum":
		return []surface.Guarantee{failLoudAt(name, "accumulator expression spelling", surface.PlacementParseTime, "")}
	case "$function":
		return []surface.Guarantee{failLoudAt(name, "javascript runtime", surface.PlacementParseTime, "")}
	default:
		return nil
	}
}

// dateExtractExprNames are the date-component extraction operators; each takes a single date operand.
var dateExtractExprNames = []string{
	"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
	"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear",
}

// unimplementedExprNames is every aggregation-expression operator the r8.0.23 source registers that M.3
// does not yet implement (names without the '$'). Declared here so they are recognized-but-unimplemented
// (loud), distinct from a truly unregistered expression name.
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
