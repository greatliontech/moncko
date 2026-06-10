// Package mongoerr is moncko's single catalogue of MongoDB error codes and the command-error reply
// shape (architecture §6). The full set of named codes mirrors mongo's error_codes.yml in codes.go;
// callers never write a bare integer literal. Constructors are added here as commands need them.
package mongoerr

import (
	"fmt"
	"strconv"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Code is a MongoDB error code — the numeric `code` field of a failed command reply. The complete
// named set of ErrorCodes is in codes.go (generated from error_codes.yml); the uassert "Location"
// codes (high integers not in that enum) are named below as they are used — never a bare literal.
type Code int32

// Location codes — uassert location codes, not part of the ErrorCodes enum. mongod reports their
// codeName as "Location<N>" (handled by Name). Named here as used (the named-error-codes convention).
const (
	CodeExprWrongFieldCount Code = 15983 // an expression spec must contain exactly one field
	CodeExprArity           Code = 16020 // an expression operator's fixed-arity mismatch
	CodeExprUndefinedVar    Code = 17276 // use of an undefined variable
	CodeMetaNonString       Code = 17307 // $meta only supports string arguments
	CodeMetaUnknown         Code = 17308 // unsupported $meta field name

	CodeExpectedObject Code = 10065 // "invalid parameter: expected an object (<field>)"

	// $cond object form (expression.cpp:ExpressionCond::parse).
	CodeCondMissingIf   Code = 17080 // Missing 'if' parameter to $cond
	CodeCondMissingThen Code = 17081 // Missing 'then' parameter to $cond
	CodeCondMissingElse Code = 17082 // Missing 'else' parameter to $cond
	CodeCondUnknownArg  Code = 17083 // Unrecognized parameter to $cond

	// $let (expression.cpp:ExpressionLet::parse).
	CodeLetNotObject   Code = 16874 // $let only supports an object as its argument
	CodeLetUnknownArg  Code = 16875 // Unrecognized parameter to $let
	CodeLetMissingVars Code = 16876 // Missing 'vars' parameter to $let
	CodeLetMissingIn   Code = 16877 // Missing 'in' parameter to $let

	// $ifNull (expression.cpp:ExpressionIfNull::validateChildren).
	CodeIfNullTooFewArgs Code = 1257300 // $ifNull needs at least two arguments

	// $rand (expression.cpp:ExpressionRandom::parse). A non-object/array argument trips the generic
	// CodeExpectedObject (10065, BSONElement::embeddedObjectUserCheck); a non-empty object/array is 3040501.
	CodeRandArgs Code = 3040501 // $rand does not currently accept arguments

	// arithmetic ($mod — expression.cpp:ExpressionMod::apply; $divide uses CodeBadValue, and
	// $add/$subtract/$multiply/$divide non-numeric use CodeTypeMismatch).
	CodeModByZero        Code = 16610   // can't $mod by zero (int/long/double operands)
	CodeModNonNumeric    Code = 16611   // $mod only supports numeric types
	CodeDateOnlyOne      Code = 16612   // only one date allowed in an $add expression
	CodeModByZeroDecimal Code = 5733415 // can't $mod by zero (a NumberDecimal operand is present)

	// aggregation pipeline (pipeline.md; document_source*.cpp).
	CodeStageOneField     Code = 16435 // a pipeline stage spec must contain exactly one field
	CodeLiteStageOneField Code = 40323 // lite parser: a pipeline stage spec must contain exactly one field
	CodeUnknownStage      Code = 40324 // unrecognized pipeline stage name (aggregate lite-parser path)
	CodeSkipNegative      Code = 15956 // argument to $skip cannot be negative
	CodeLimitNotPositive  Code = 15958 // the $limit must be positive
	CodeSortStageEmpty    Code = 15976 // $sort stage must have at least one sort key
	CodeCountFieldType    Code = 40156 // $count field must be a non-empty string
	CodeCountFieldDollar  Code = 40158 // $count field cannot be $-prefixed
	CodeCountFieldNul     Code = 40159 // $count field cannot contain a NUL
	CodeCountFieldDot     Code = 40160 // $count field cannot contain '.'

	// $addFields/$set (+ the shared projection-spec validator — add_fields_projection_executor.cpp,
	// document_source_add_fields.cpp).
	CodeProjectSpecNotObject Code = 40272 // a $addFields/$set/$project spec must be an object
	CodeProjectPathConflict  Code = 40176 // specification contains two conflicting paths (e.g. 'a' and 'a.b')
	CodeProjectExprOneField  Code = 40181 // an expression specification must contain exactly one field
	CodeProjectDottedSubObj  Code = 40183 // cannot use a dotted field name in a sub-object
	CodeFieldPathEmptyPath   Code = 40352 // FieldPath cannot be constructed with empty string
	CodeFieldPathEndDot      Code = 40353 // FieldPath must not end with a '.'
	CodeFieldPathEmpty       Code = 15998 // FieldPath field names may not be empty strings
	CodeFieldPathDollar      Code = 16410 // FieldPath field names may not start with '$'
	CodeFieldPathNul         Code = 16411 // FieldPath field names may not contain '\0'
	CodeFieldPathDot         Code = 16412 // FieldPath field names may not contain '.'

	// $project / $unset (projection_parser.cpp + document_source_project.cpp).
	CodeProjectNotObject     Code = 15969 // $project specification must be an object
	CodeProjectEmpty         Code = 51272 // projection specification must have at least one field
	CodeProjectEmptySubObj   Code = 51270 // invalid empty sub-projection
	CodeProjectCollision     Code = 31250 // path collision at a projection's final component
	CodeProjectCollisionTail Code = 31249 // path collision at an intermediate component (a leaf where a child is needed)
	CodeProjectExprInExcl    Code = 31252 // cannot use an expression other than $meta in an exclusion projection
	CodeProjectInclInExcl    Code = 31253 // cannot do inclusion on a field in an exclusion projection
	CodeProjectExclInIncl    Code = 31254 // cannot do exclusion on a field in an inclusion projection
	CodeProjectLiteralInExcl Code = 31310 // cannot use a literal expression in an exclusion projection
	CodeUnsetType            Code = 31002 // $unset specification must be a string or an array
	CodeUnsetEmpty           Code = 31119 // $unset specification must have at least one field
	CodeUnsetNonString       Code = 31120 // $unset array must contain only string values

	// Update write path (oplog-diff builder — document_diff_serialization.cpp).
	CodeUpdateDuplicateField Code = 7693400 // an update would write a (sub)document with duplicate field names

	// $group + accumulators (document_source_group_base.cpp, accumulation_statement.cpp).
	CodeGroupNotObject        Code = 15947   // a group's fields must be specified in an object
	CodeGroupIdOnce           Code = 15948   // a group's _id may only be specified once
	CodeGroupUnknownAcc       Code = 15952   // unknown group operator
	CodeGroupNoId             Code = 15955   // a group specification must include an _id
	CodeGroupIdInclusion      Code = 17390   // $group does not support inclusion-style expressions
	CodeAccNotObject          Code = 40234   // the field must be an accumulator object
	CodeAccFieldDot           Code = 40235   // the field name cannot contain '.'
	CodeAccFieldOperator      Code = 40236   // the field name cannot be an operator name
	CodeAccUnary              Code = 40237   // the accumulator is a unary operator (argument cannot be an array)
	CodeAccOneField           Code = 40238   // the field must specify exactly one accumulator
	CodeMergeObjectsNonObject Code = 5911200 // $mergeObjects requires object inputs (the SBE $group path mongo 8.0.23 takes; the classic path is 40400)

	// N-accumulators $minN/$maxN/$firstN/$lastN. The parse-time codes are the classic ones
	// (accumulator_multi.cpp parseArgs/parse*N); the 'n' VALUE check is deferred to the SBE $group path
	// mongo 8.0.23 uses (sbe_stage_builder_accumulator.cpp), which collapses non-numeric/fractional/
	// non-positive n to a single 7548606 for a constant n (the classic 5787902/5787903/5787908 are the
	// non-SBE path, which 8.0 does not take for these accumulators).
	CodeNAccMinMaxSpec    Code = 5787900 // $minN/$maxN specification must be an object
	CodeNAccUnknownArg    Code = 5787901 // unknown argument for an 'n' operator (only input/n allowed)
	CodeNAccMissingN      Code = 5787906 // missing value for 'n'
	CodeNAccMissingInput  Code = 5787907 // missing value for 'input'
	CodeNAccFirstLastSpec Code = 5787801 // $firstN/$lastN specification must be an object
	CodeNAccBadN          Code = 7548606 // 'n' must be coercible to a positive 64-bit integer (SBE, constant n)
	// The CLASSIC 'n' VALUE codes (accumulator_multi.cpp AccumulatorN::validateN), used by the
	// $setWindowFields N / top-bottom window functions (window functions run the classic engine, not the
	// SBE $group path that collapses these to 7548606).
	CodeNAccNNotNumeric   Code = 5787902 // value for 'n' must be of integral type (non-numeric)
	CodeNAccNNotIntegral  Code = 5787903 // value for 'n' must be of integral type (fractional)
	CodeNAccNNotPositive  Code = 5787908 // 'n' must be greater than 0
	CodeNAccInputNotArray Code = 5788200 // ExpressionFromAccumulatorN input must be an array (the expression form)

	// $top/$bottom/$topN/$bottomN (accumulator_multi.cpp accumulatorNParseArgs, needSortBy=true). The
	// single variants ($top/$bottom) take an implicit n=1 and reject an explicit 'n' field (it lands in
	// the unknown-argument branch, 5788002). 'n' VALUE validation shares the N-accumulator SBE path
	// (CodeNAccBadN). The sortBy object is parsed as a SortPattern (sort_pattern.cpp), 15974/15975.
	CodeTopBottomSpec        Code = 5788001 // specification must be an object
	CodeTopBottomUnknownArg  Code = 5788002 // unknown argument to $top/$bottom/$topN/$bottomN
	CodeTopBottomMissingN    Code = 5788003 // missing value for 'n' (N variants)
	CodeTopBottomMissingOut  Code = 5788004 // missing value for 'output'
	CodeTopBottomMissingSort Code = 5788005 // missing value for 'sortBy'
	CodeSortKeyNotNumber     Code = 15974   // illegal key in sort specification (direction not a number)
	CodeSortKeyBadDirection  Code = 15975   // sort key ordering must be 1 (ascending) or -1 (descending)
	CodeSortKeyDuplicate     Code = 7472500 // sort key must not contain duplicate keys

	// $percentile/$median (accumulator_percentile.cpp + accumulator_percentile.idl, strict). 8.0.23
	// accepts only method "approximate" (BadValue otherwise); the spec is a strict IDL struct, so a
	// missing required field is CodeIDLFailedToParse (40414) and an unknown field CodeIDLUnknownField
	// (40415). The 'p' array is validated after the IDL parse.
	CodePercentilePNotConst   Code = 7750300 // $percentile 'p' must be an array of constant values
	CodePercentilePNotArray   Code = 7750301 // $percentile 'p' must be a non-empty array
	CodePercentilePNotNumeric Code = 7750302 // a $percentile 'p' element must be a number
	CodePercentilePRange      Code = 7750303 // a $percentile 'p' element must be in [0.0, 1.0]

	// $facet (document_source_facet.cpp).
	CodeFacetSpecNonEmpty     Code = 40169 // the $facet specification must be a non-empty object
	CodeFacetArgNotArray      Code = 40170 // arguments to $facet must be arrays
	CodeFacetArgElemNotObject Code = 40171 // elements of arrays in a $facet spec must be objects
	CodeFacetStageNotAllowed  Code = 40600 // a stage is not allowed to be used within a $facet stage

	// $bucket (document_source_bucket.cpp). $bucket desugars to a $group over a $switch on the
	// boundaries plus a $sort; the no-default no-matching-boundary case rides $group's 7158303.
	CodeBucketBoundaryNotConst Code = 40191 // a 'boundaries' value must be a constant
	CodeBucketTooFewBoundaries Code = 40192 // 'boundaries' must have at least 2 values
	CodeBucketBoundaryTypes    Code = 40193 // all 'boundaries' values must share a canonical type
	CodeBucketBoundariesUnsort Code = 40194 // 'boundaries' must be sorted ascending (and unique)
	CodeBucketDefaultNotConst  Code = 40195 // 'default' must be a constant expression
	CodeBucketOutputNotObject  Code = 40196 // 'output' must be an object
	CodeBucketUnknownArg       Code = 40197 // unrecognized option to $bucket
	CodeBucketMissingRequired  Code = 40198 // $bucket requires 'groupBy' and 'boundaries'
	CodeBucketDefaultInRange   Code = 40199 // 'default' must be outside the boundary range
	CodeBucketBoundariesType   Code = 40200 // 'boundaries' must be an array
	CodeBucketSpecObject       Code = 40201 // the $bucket argument must be an object
	CodeBucketGroupByType      Code = 40202 // 'groupBy' must be a $-prefixed path or an expression

	// $bucketAuto (document_source_bucket_auto.cpp + granularity_rounder*.cpp). The stage sorts by
	// groupBy, splits data-dependent buckets, and optionally rounds boundaries with a named granularity.
	CodeBucketAutoGroupByType     Code = 40239 // 'groupBy' must be a $-prefixed path or an expression
	CodeBucketAutoSpecObject      Code = 40240 // the $bucketAuto argument must be an object
	CodeBucketAutoBucketsNum      Code = 40241 // 'buckets' must be a numeric value
	CodeBucketAutoBucketsInt      Code = 40242 // 'buckets' must be a 32-bit integer
	CodeBucketAutoBucketsPos      Code = 40243 // 'buckets' must be greater than 0
	CodeBucketAutoOutputObj       Code = 40244 // 'output' must be an object
	CodeBucketAutoUnknownArg      Code = 40245 // unrecognized option to $bucketAuto
	CodeBucketAutoMissing         Code = 40246 // $bucketAuto requires 'groupBy' and 'buckets'
	CodeBucketAutoBadGranularity  Code = 40257 // unknown granularity name
	CodeBucketAutoGranNonNumeric  Code = 40258 // granularity requires numeric groupBy keys
	CodeBucketAutoGranNaN         Code = 40259 // granularity rejects NaN groupBy keys
	CodeBucketAutoGranNegative    Code = 40260 // granularity requires non-negative groupBy keys
	CodeBucketAutoGranularityType Code = 40261 // 'granularity' must be a string

	// $graphLookup (document_source_graph_lookup.cpp). A per-input-document breadth-first transitive
	// closure over the foreign collection. The spec-not-object / missing-or-non-string 'from' / invalid
	// startWith ride CodeFailedToParse (9) and the expr parse codes.
	CodeGraphLookupMaxDepthNum     Code = 40100 // maxDepth must be numeric
	CodeGraphLookupMaxDepthNeg     Code = 40101 // maxDepth requires a nonnegative argument
	CodeGraphLookupMaxDepthInt     Code = 40102 // maxDepth could not be represented as a long long
	CodeGraphLookupFieldString     Code = 40103 // connectFromField/connectToField/as/depthField must be a string
	CodeGraphLookupUnknownArg      Code = 40104 // unknown argument to $graphLookup
	CodeGraphLookupMissingRequired Code = 40105 // requires from/as/startWith/connectFromField/connectToField
	CodeGraphLookupRestrictObject  Code = 40185 // restrictSearchWithMatch must be an object
	CodeGraphLookupForeignNoID     Code = 40271 // a foreign document is missing _id (needed for de-duplication)

	// $sortByCount (document_source_sort_by_count.cpp) — desugars to {$group:{_id:<arg>,count:{$sum:1}}}
	// then {$sort:{count:-1}}.
	CodeSortByCountBadObject Code = 40147 // object arg whose first field is not $-prefixed
	CodeSortByCountBadString Code = 40148 // string arg not a $-prefixed path
	CodeSortByCountBadType   Code = 40149 // arg neither a string nor an object

	// $sample (document_source_sample.cpp).
	CodeSampleSpecObject  Code = 28745 // the $sample stage specification must be an object
	CodeSampleSizeNum     Code = 28746 // size argument to $sample must be a number
	CodeSampleSizeNeg     Code = 28747 // size argument to $sample must not be negative
	CodeSampleUnknownArg  Code = 28748 // unrecognized option to $sample
	CodeSampleSizeMissing Code = 28749 // $sample stage must specify a size

	// $redact (document_source_redact.cpp / redact_processor.cpp). The expression must return one of the
	// system variables $$DESCEND/$$PRUNE/$$KEEP (the string sentinels descend/prune/keep).
	CodeRedactBadReturn Code = 17053 // $redact's expression returned a value other than $$KEEP/$$DESCEND/$$PRUNE

	// $documents / collectionless source stages. A first-only source elsewhere than the first stage is
	// 40602; a non-array $documents argument rides $unwind's strict 5858203.
	CodeStageFirstOnly  Code = 40602   // stage is only valid as the first stage in a pipeline
	CodeDocumentsNonArr Code = 5858203 // $documents argument must evaluate to an array

	// $out / $merge write stages (document_source_out.cpp / document_source_merge*.cpp). Both are
	// PositionRequirement::kLast (40601 elsewhere) and disallowed in $lookup (51047) / $unionWith (31441)
	// / $facet (40600) sub-pipelines. $out object-form db/coll are an IDL struct (40414/40415).
	CodeStageLastOnly        Code = 40601   // a stage is only valid as the final stage in a pipeline
	CodeLookupStageNotAllow  Code = 51047   // a stage is not allowed within a $lookup's sub-pipeline
	CodeUnionStageNotAllow   Code = 31441   // a stage is not allowed within a $unionWith pipeline
	CodeOutSpecType          Code = 16990   // $out only supports a string or object argument
	CodeMergeIntoType        Code = 51178   // $merge 'into' must be a string or an object
	CodeMergeIntoEmpty       Code = 5786800 // $merge 'into' string cannot be empty
	CodeMergeIntoCollEmpty   Code = 5786801 // $merge 'into' object must specify a non-empty 'coll'
	CodeMergeOnType          Code = 51186   // $merge 'on' must be a string or array of strings
	CodeMergeOnElem          Code = 51134   // $merge 'on' array elements must be strings
	CodeMergeOnEmpty         Code = 51187   // $merge 'on' must include at least one field
	CodeMergeOnDuplicate     Code = 31465   // $merge 'on' has a duplicate field
	CodeMergeWhenMatchedType Code = 51191   // $merge 'whenMatched' must be a string or an array
	CodeMergeModeCombo       Code = 51181   // unsupported whenMatched/whenNotMatched combination (parse path)
	CodeMergeLetReservedNew  Code = 51273   // 'let' may not redefine 'new' other than $$ROOT
	CodeMergeLetNonPipeline  Code = 51199   // 'let' requires a pipeline whenMatched mode
	CodeMergeOnNoIndex       Code = 51183   // $merge 'on' fields must have a supporting unique index
	CodeMergeOnFieldBad      Code = 51132   // an 'on' field is missing/null/undefined/array in an output doc
	CodeMergeOnFieldArray    Code = 51185   // an 'on' field is an array in an output doc
	// $merge whenNotMatched:fail with no match is CodeMergeStageNoMatchingDocument (13113); whenMatched:fail
	// with a match surfaces as CodeDuplicateKey (11000) — both in codes.go.

	// $unwind (document_source_unwind.cpp).
	CodeUnwindSpecType    Code = 15981 // $unwind spec must be a string or an object
	CodeUnwindPathType    Code = 28808 // $unwind 'path' must be a string
	CodeUnwindPreserveBad Code = 28809 // $unwind 'preserveNullAndEmptyArrays' must be a boolean
	CodeUnwindIndexBad    Code = 28810 // $unwind 'includeArrayIndex' must be a non-empty string
	CodeUnwindUnknownOpt  Code = 28811 // unknown option to $unwind stage
	CodeUnwindNoPath      Code = 28812 // no path specified to $unwind stage
	CodeUnwindPathPrefix  Code = 28818 // $unwind path must be prefixed with '$'
	CodeUnwindIndexDollar Code = 28822 // $unwind includeArrayIndex must not be prefixed with '$'

	// $replaceRoot / $replaceWith (document_source_replace_root.cpp). The IDL missing/unknown-field
	// codes are CodeIDLFailedToParse (40414) / CodeIDLUnknownField (40415) in codes.go.
	CodeReplaceRootNonObject Code = 40228 // newRoot expression must evaluate to an object
	CodeReplaceRootSpecType  Code = 40229 // $replaceRoot specification must be an object

	// array-accessor expressions ($size/$arrayElemAt/$first/$last — expression.cpp). These classic
	// codes are reported by BOTH the classic interpreter ($expr) AND the SBE aggregate path (verified
	// by probe — unlike $switch, the array accessors share their codes across engines).
	CodeSizeNonArray        Code = 17124 // the argument to $size must be an array
	CodeArrayElemAtNonArray Code = 28689 // $arrayElemAt/$first/$last array argument must be an array
	CodeArrayElemAtIdxType  Code = 28690 // $arrayElemAt second argument must be numeric
	CodeArrayElemAtIdxInt   Code = 28691 // $arrayElemAt second argument must be a 32-bit integer

	// array/set-membership expressions ($concatArrays/$in/$anyElementTrue/$allElementsTrue —
	// expression.cpp). Classic codes verified identical on the SBE aggregate path (probe).
	CodeConcatArraysNonArray Code = 28664 // $concatArrays only supports arrays
	CodeInSecondArgNonArray  Code = 40081 // $in requires an array as a second argument
	CodeAnyElementNonArray   Code = 17041 // $anyElementTrue's argument must be an array
	CodeAllElementsNonArray  Code = 17040 // $allElementsTrue's argument must be an array

	// set expressions ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset —
	// expression.cpp). Classic codes verified identical on the SBE aggregate path (probe). $setEquals
	// reports 5887502 when a CONSTANT operand is non-array (caught in optimize()) vs the runtime 17044.
	CodeSetUnionNonArray        Code = 17043   // $setUnion operand not an array
	CodeSetIntersectionNonArray Code = 17047   // $setIntersection operand not an array
	CodeSetDifferenceArg1       Code = 17048   // $setDifference first operand not an array
	CodeSetDifferenceArg2       Code = 17049   // $setDifference second operand not an array
	CodeSetEqualsArity          Code = 17045   // $setEquals needs at least two arguments
	CodeSetEqualsNonArray       Code = 17044   // $setEquals operand not an array (runtime)
	CodeSetEqualsConstNonArray  Code = 5887502 // $setEquals constant operand not an array (optimize)
	CodeSetIsSubsetArg1         Code = 17046   // $setIsSubset first operand not an array (runtime)
	CodeSetIsSubsetArg2         Code = 17042   // $setIsSubset second operand not an array (runtime)
	CodeSetIsSubsetConstRhs     Code = 17311   // $setIsSubset constant second operand not an array (optimize)
	CodeSetIsSubsetCachedLhs    Code = 17310   // $setIsSubset first operand not an array, RHS-cached mode

	// array manipulation/search expressions ($reverseArray/$slice/$indexOfArray — expression.cpp).
	// Classic codes verified identical on the SBE aggregate path (probe). $indexOfArray reports 50809
	// when a CONSTANT array operand is non-array (caught in optimize()) vs the runtime 40090.
	CodeReverseArrayNonArray    Code = 34435 // $reverseArray argument not an array
	CodeSliceNonArray           Code = 28724 // $slice first argument not an array
	CodeSliceArg2NonNumeric     Code = 28725 // $slice second argument not numeric
	CodeSliceArg2NonInt         Code = 28726 // $slice second argument not a 32-bit integer
	CodeSliceArg3NonNumeric     Code = 28727 // $slice third argument not numeric
	CodeSliceArg3NonInt         Code = 28728 // $slice third argument not a 32-bit integer
	CodeSliceArg3NonPositive    Code = 28729 // $slice third argument must be positive
	CodeIndexOfArrayNonArray    Code = 40090 // $indexOfArray first argument not an array (runtime)
	CodeIndexOfArrayConstNonArr Code = 50809 // $indexOfArray constant first argument not an array (optimize)
	CodeIndexOfNonIntegralIndex Code = 40096 // $indexOf* start/end index not integral
	CodeIndexOfNegativeIndex    Code = 40097 // $indexOf* start/end index negative
	CodeIndexOfBytesInputType   Code = 40091 // $indexOfBytes first argument is not a string
	CodeIndexOfBytesTokenType   Code = 40092 // $indexOfBytes second argument is not a string
	CodeIndexOfCPInputType      Code = 40093 // $indexOfCP first argument is not a string
	CodeIndexOfCPTokenType      Code = 40094 // $indexOfCP second argument is not a string
	CodeIndexOfCPBadUTF8        Code = 40095 // $indexOfCP found bad UTF-8 in the input

	// $replaceOne / $replaceAll (ExpressionReplaceBase). Object form {input, find, replacement}; each must
	// be a string or nullish; any nullish → null. Does NOT constant-fold (errors per-document).
	CodeReplaceNotObject          Code = 51751 // argument is not an object
	CodeReplaceUnknownArg         Code = 51750 // unknown argument (only input/find/replacement)
	CodeReplaceMissingInput       Code = 51749 // missing 'input'
	CodeReplaceMissingFind        Code = 51748 // missing 'find'
	CodeReplaceMissingReplacement Code = 51747 // missing 'replacement'
	CodeReplaceInputType          Code = 51746 // 'input' is not a string or nullish
	CodeReplaceFindType           Code = 51745 // 'find' is not a string or nullish
	CodeReplaceReplacementType    Code = 51744 // 'replacement' is not a string or nullish

	// type-inspection / size operators (expression.cpp).
	CodeBinarySizeType Code = 51276 // $binarySize argument is not a string or BinData
	CodeBsonSizeType   Code = 31393 // $bsonSize argument is not a document

	// date component extractors (DateExpressionAcceptingTimeZone, expression.h). Shared across
	// $year/$month/$dayOfMonth/$hour/$minute/$second/$millisecond/$dayOfWeek/$dayOfYear/$week/
	// $isoDayOfWeek/$isoWeek/$isoWeekYear. The date arg coerces from Date/Timestamp/ObjectID
	// (Value::coerceToDate); a nullish date short-circuits to null before the coercion check.
	CodeConvertToDate     Code = 16006 // value cannot be coerced to a Date (non-date, non-nullish)
	CodeDateUnknownOption Code = 40535 // unrecognized option in the {date, timezone} object form
	CodeDateArrayArity    Code = 40536 // array form was given more than one element
	CodeDateMissingDate   Code = 40539 // {date, timezone} object form omitted 'date'
	CodeTimeZoneType      Code = 40533 // the timezone argument did not evaluate to a string
	CodeBadTimeZone       Code = 40485 // unrecognized time zone identifier (TimeZoneDatabase::getTimeZone)
	CodeDateTZType        Code = 40517 // timezone must evaluate to a string ($dateToParts/$dateFromParts/$dateFromString)

	// $dateToParts (expression.cpp:ExpressionDateToParts).
	CodeDateToPartsNotObj  Code = 40524 // argument is not an object
	CodeDateToPartsUnknown Code = 40520 // unrecognized argument
	CodeDateToPartsNoDate  Code = 40522 // missing 'date'
	CodeDateToPartsIso8601 Code = 40521 // 'iso8601' did not evaluate to a bool

	// $dateFromParts (expression.cpp:ExpressionDateFromParts).
	CodeDateFromPartsNotObj  Code = 40519 // argument is not an object
	CodeDateFromPartsUnknown Code = 40518 // unrecognized argument
	CodeDateFromPartsNoYear  Code = 40516 // requires 'year' or 'isoWeekYear'
	CodeDateFromPartsMixNat  Code = 40489 // mixing natural dates with ISO dates (year + iso field)
	CodeDateFromPartsMixIso  Code = 40525 // mixing ISO dates with natural dates (isoWeekYear + year/month/day)
	CodeDatePartNotInt       Code = 40515 // a date-part field did not evaluate to an integer
	CodeDatePartRange        Code = 31034 // a bounded date-part field is outside [-32768, 32767]
	CodeDateFromPartsYear    Code = 40523 // 'year' is outside [1, 9999]
	CodeDateFromPartsIsoYear Code = 31095 // 'isoWeekYear' is outside [1, 9999]

	// date arithmetic — shared unit / startOfWeek parsing (expression.cpp parseTimeUnit/parseDayOfWeek).
	CodeTimeUnitType    Code = 5439013 // 'unit' did not evaluate to a string
	CodeStartOfWeekType Code = 5439015 // 'startOfWeek' did not evaluate to a string
	CodeStartOfWeekVal  Code = 5439016 // 'startOfWeek' is not a recognized day of the week
	// (an unrecognized 'unit' string is CodeFailedToParse, "unknown time unit value")

	// $dateAdd / $dateSubtract (ExpressionDateArithmetics).
	CodeDateArithNotObj    Code = 5166400 // argument is not an object
	CodeDateArithUnknown   Code = 5166401 // unrecognized argument
	CodeDateArithMissing   Code = 5166402 // requires startDate, unit, and amount
	CodeDateArithStartType Code = 5166403 // startDate not coercible to a date
	CodeDateArithAmount    Code = 5166405 // 'amount' is not an integer
	CodeDateAddAmountRange Code = 5976500 // 'amount' is outside the acceptable range for the unit
	CodeDateSubtractMin    Code = 6045000 // $dateSubtract 'amount' is LLONG_MIN (cannot be negated)
	CodeDateAddOverflow    Code = 5166406 // dateAdd result overflows the representable date range (sse*1000)
	// (the millisecond-unit dateAdd add overflow is mongod DurationOverflow / CodeDurationOverflow=159, codes.go)

	// $dateDiff (ExpressionDateDiff).
	CodeDateDiffNotObj   Code = 5166301 // argument is not an object
	CodeDateDiffUnknown  Code = 5166302 // unrecognized argument
	CodeDateDiffNoStart  Code = 5166303 // missing 'startDate'
	CodeDateDiffNoEnd    Code = 5166304 // missing 'endDate'
	CodeDateDiffNoUnit   Code = 5166305 // missing 'unit'
	CodeDateDiffDateType Code = 5166307 // startDate/endDate not coercible to a date
	CodeDateDiffOverflow Code = 5166308 // dateDiff (millisecond unit) overflows int64 (endMillis - startMillis)

	// $dateTrunc (ExpressionDateTrunc).
	CodeDateTruncNotObj   Code = 5439007 // argument is not an object
	CodeDateTruncUnknown  Code = 5439008 // unrecognized argument
	CodeDateTruncNoDate   Code = 5439009 // missing 'date'
	CodeDateTruncNoUnit   Code = 5439010 // missing 'unit'
	CodeDateTruncDateType Code = 5439012 // 'date' not coercible to a date
	CodeDateTruncBinType  Code = 5439017 // 'binSize' is not a 64-bit integer
	CodeDateTruncBinPos   Code = 5439018 // 'binSize' is not greater than 0
	CodeDateTruncBinRange Code = 5439006 // 'binSize' exceeds the supported maximum (day-or-larger units)
	// $dateTrunc fixed-unit overflow guards (date_time_support.cpp truncateDateMillis / binSizeInMillis), each a
	// distinct mongod code for the same "dateTrunc overflowed" outcome; the differential pins the exact code. (The
	// calendar-unit path's 5439004 dist-subtraction guard is unreachable given the binSize≤1e11 cap and the
	// bounded distance — see truncateDate — so it is not mirrored; calendar overflow surfaces via dateAdd's 5166406.)
	CodeDateTruncOverflowShift   Code = 5439000 // fixed-unit: date - referencePoint overflows
	CodeDateTruncOverflowResult  Code = 5439001 // fixed-unit: date - distanceToBinLowerBound(shifted, binMs) overflows
	CodeDateTruncOverflowBinSize Code = 5439002 // fixed-unit: binSize * millisPerUnit overflows (binSizeInMillis)

	// $dateToString (ExpressionDateToString) + the strftime format layer (date_time_support.cpp).
	CodeDateToStringNotObj     Code = 18629 // argument is not an object
	CodeDateToStringUnknown    Code = 18534 // unrecognized argument
	CodeDateToStringNoDate     Code = 18628 // missing 'date'
	CodeDateToStringFormatType Code = 18533 // 'format' did not evaluate to a string
	CodeDateFormatUnmatched    Code = 18535 // unmatched '%' at the end of a format string
	CodeDateFormatInvalid      Code = 18536 // invalid format character after '%'
	CodeDateToStringRange      Code = 18537 // a date component is outside the printable range [0, 9999]

	// $tsSecond / $tsIncrement (ExpressionTsSecond / ExpressionTsIncrement): argument is not a timestamp.
	CodeTsSecondType    Code = 5687301
	CodeTsIncrementType Code = 5687302

	// $convert + $to* (ExpressionConvert). Parse-time 'to'/argument errors reuse CodeFailedToParse (9)
	// and an invalid type-name alias reuses CodeBadValue (2). ConversionFailure (241, codes.go) is the
	// runtime cast error caught by onError. The 'format' BinData argument has its own Location codes.
	CodeConvertFormatType    Code = 4341114 // 'format' is not a string
	CodeConvertFormatInvalid Code = 4341125 // 'format' is not a recognized BinData format
	CodeConvertFormatMissing Code = 4341115 // 'format' is required for a BinData conversion
	CodeConvertSubtypeNotInt Code = 4341106 // numeric 'subtype' is not an integer
	CodeConvertSubtypeRange  Code = 4341107 // numeric 'subtype' is not a valid BinData type
	CodeConvertSubtypeType   Code = 4341108 // 'subtype' is not a number
	CodeConvertAliasArity    Code = 50723   // a $to* shorthand requires exactly one argument

	// $getField (ExpressionGetField). 'field' may be dynamic (string checked at runtime).
	CodeGetFieldUnknownArg   Code = 3041701 // unknown argument to $getField
	CodeGetFieldMissingField Code = 3041702 // $getField requires 'field'
	CodeGetFieldMissingInput Code = 3041703 // $getField requires 'input'
	CodeGetFieldFieldType    Code = 3041704 // $getField 'field' did not evaluate to a string

	// $setField / $unsetField (ExpressionSetField). 'field' must be a constant string at parse.
	CodeSetFieldNotObject     Code = 4161100 // argument is not an object
	CodeSetFieldUnknownArg    Code = 4161101 // unknown argument
	CodeSetFieldMissingField  Code = 4161102 // requires 'field'
	CodeSetFieldMissingValue  Code = 4161103 // requires 'value'
	CodeSetFieldInputType     Code = 4161105 // 'input' did not evaluate to an object (runtime)
	CodeSetFieldFieldNonConst Code = 4161106 // 'field' is not a constant
	CodeSetFieldFieldType     Code = 4161107 // 'field' is not a string constant
	CodeSetFieldFieldPath     Code = 4161108 // 'field' is a field-path reference (use $literal)
	CodeSetFieldMissingInput  Code = 4161109 // requires 'input'
	CodeSetFieldFieldNul      Code = 9534700 // 'field' contains an embedded null byte

	// $range (expression.cpp:ExpressionRange::evaluate). Classic codes; the over-large-result guard is
	// ErrorCodes::ExceededMemoryLimit. Output elements are NumberInt (int32).
	CodeRangeStartNonNumeric Code = 34443 // $range start not numeric
	CodeRangeStartNonInt     Code = 34444 // $range start not a 32-bit integer
	CodeRangeEndNonNumeric   Code = 34445 // $range end not numeric
	CodeRangeEndNonInt       Code = 34446 // $range end not a 32-bit integer
	CodeRangeStepNonNumeric  Code = 34447 // $range step not numeric
	CodeRangeStepNonInt      Code = 34448 // $range step not a 32-bit integer
	CodeRangeStepZero        Code = 34449 // $range step must be non-zero
	// (CodeExceededMemoryLimit, 146, is in codes.go — used for the $range over-large-result guard.)

	// object expressions ($mergeObjects/$objectToArray/$arrayToObject — expression.cpp +
	// accumulator_merge_objects.cpp). All classic codes; verified identical on the SBE aggregate path
	// (probe). The $mergeObjects EXPRESSION form uses the classic 40400 (the SBE 5911200 above is only
	// the $group accumulator path).
	CodeMergeObjectsExprNonObj Code = 40400 // $mergeObjects (expression) requires object inputs
	CodeObjectToArrayNonDoc    Code = 40390 // $objectToArray requires a document input

	CodeArrayToObjectNonArray     Code = 40386   // $arrayToObject requires an array input
	CodeArrayToObjectBadFormat    Code = 40398   // unrecognised input element type (neither array nor object)
	CodeArrayToObjectInconsistArr Code = 40396   // array format detected, an element is not an array
	CodeArrayToObjectArrSize      Code = 40397   // array-format element must be a size-2 array
	CodeArrayToObjectArrKeyType   Code = 40395   // array-format key must be a string
	CodeArrayToObjectArrKeyNul    Code = 4940400 // array-format key cannot contain an embedded null
	CodeArrayToObjectInconsistObj Code = 40391   // object format detected, an element is not an object
	CodeArrayToObjectObjKeyCount  Code = 40392   // object-format element must have exactly keys 'k' and 'v'
	CodeArrayToObjectObjMissingKV Code = 40393   // object-format element missing 'k' or 'v'
	CodeArrayToObjectObjKeyType   Code = 40394   // object-format 'k' value must be a string
	CodeArrayToObjectObjKeyNul    Code = 4940401 // object-format key cannot contain an embedded null

	// $regexMatch (expression.cpp ExpressionRegex/ExpressionRegexMatch + pcre_util::flagsToOptions).
	// Classic codes, verified identical on the SBE aggregate path (probe). The pattern/flags engine is
	// RE2 (internal/mongoregex), shared with the $regex matcher; PCRE-only constructs are opted-partial.
	CodeRegexNotObject    Code = 51103 // $regexMatch expects an object of named arguments
	CodeRegexInputType    Code = 51104 // 'input' must be a string (or nullish)
	CodeRegexRegexType    Code = 51105 // 'regex' must be a string or regex (or nullish)
	CodeRegexOptionsType  Code = 51106 // 'options' must be a string (or nullish)
	CodeRegexOptionsBoth  Code = 51107 // options specified in both 'regex' literal and 'options'
	CodeRegexBadFlag      Code = 51108 // an invalid flag in the regex options
	CodeRegexPatternNul   Code = 51109 // the regular expression cannot contain an embedded null byte
	CodeRegexOptionsNul   Code = 51110 // the regex options cannot contain an embedded null byte
	CodeRegexInvalid      Code = 51111 // invalid regular expression
	CodeRegexMissingInput Code = 31022 // $regexMatch requires 'input'
	CodeRegexMissingRegex Code = 31023 // $regexMatch requires 'regex'
	CodeRegexUnknownArg   Code = 31024 // $regexMatch found an unknown argument

	// $map / $filter (expression.cpp:ExpressionMap::parse / ExpressionFilter::parse + evaluate). Both
	// force the classic engine (sbeCompatibility=notCompatible), so these classic codes hold in the
	// aggregate path too; an invalid 'as' name rides validateVarName's CodeFailedToParse (9).
	CodeMapNotObject     Code = 16878 // $map only supports an object as its argument
	CodeMapUnknownArg    Code = 16879 // unrecognized parameter to $map
	CodeMapMissingInput  Code = 16880 // missing 'input' parameter to $map
	CodeMapMissingIn     Code = 16882 // missing 'in' parameter to $map
	CodeMapInputNotArray Code = 16883 // input to $map must be an array

	CodeFilterNotObject     Code = 28646  // $filter only supports an object as its argument
	CodeFilterUnknownArg    Code = 28647  // unrecognized parameter to $filter
	CodeFilterMissingInput  Code = 28648  // missing 'input' parameter to $filter
	CodeFilterMissingCond   Code = 28650  // missing 'cond' parameter to $filter
	CodeFilterInputNotArray Code = 28651  // input to $filter must be an array
	CodeFilterLimitNotInt   Code = 327391 // $filter limit must be a 32-bit integral value
	CodeFilterLimitNotPos   Code = 327392 // $filter limit must be greater than 0

	// $reduce ({input, initialValue, in} — expression.cpp). 'in' is parsed with $$this and $$value in
	// scope. $reduce forces the classic engine (sbeCompatibility=notCompatible), so these codes hold.
	CodeReduceNotObject     Code = 40075 // $reduce requires an object as an argument
	CodeReduceUnknownArg    Code = 40076 // unrecognized parameter to $reduce
	CodeReduceMissingInput  Code = 40077 // missing 'input' parameter to $reduce
	CodeReduceMissingInit   Code = 40078 // missing 'initialValue' parameter to $reduce
	CodeReduceMissingIn     Code = 40079 // missing 'in' parameter to $reduce
	CodeReduceInputNotArray Code = 40080 // 'input' to $reduce must be an array

	// $sortArray ({input, sortBy} — expression.cpp). sortBy is 1/-1 (whole-element) or {field:±1}.
	// Codes verified identical across SBE/classic (probe).
	CodeSortArrayNotObject     Code = 2942500 // $sortArray requires an object argument
	CodeSortArrayUnknownArg    Code = 2942501 // unknown argument to $sortArray
	CodeSortArrayMissingInput  Code = 2942502 // $sortArray requires 'input'
	CodeSortArrayMissingSortBy Code = 2942503 // $sortArray requires 'sortBy'
	CodeSortArrayInputNotArray Code = 2942504 // $sortArray 'input' is not an array (runtime)
	CodeSortArrayBadSortByObj  Code = 2942505 // $sortArray sortBy object invalid (field not ±1 / empty field)
	CodeSortArrayBadSortByNum  Code = 2942506 // $sortArray sortBy number not 1 or -1
	CodeSortArrayBadSortByType Code = 2942507 // $sortArray sortBy not an object or ±1

	// $zip ({inputs, useLongestLength?, defaults?} — expression.cpp). Codes verified identical across
	// SBE/classic (probe).
	CodeZipNotObject           Code = 34460 // $zip argument not an object
	CodeZipInputsNotArray      Code = 34461 // $zip 'inputs' not an array of expressions
	CodeZipDefaultsNotArray    Code = 34462 // $zip 'defaults' not an array of expressions
	CodeZipUseLongestNotBool   Code = 34463 // $zip 'useLongestLength' not a bool
	CodeZipUnknownArg          Code = 34464 // unknown argument to $zip
	CodeZipNoInputs            Code = 34465 // $zip requires at least one input array
	CodeZipDefaultsNoLongest   Code = 34466 // $zip defaults require useLongestLength: true
	CodeZipDefaultsLenMismatch Code = 34467 // $zip defaults and inputs must have the same length
	CodeZipInputNonArray       Code = 34468 // $zip found a non-array input (runtime)

	// math expressions ($abs/$ceil/$floor/$sqrt/$exp/$ln/$log10/$log/$pow + trig — expression.cpp,
	// expression_trigonometric.h). Classic codes, verified identical on the SBE aggregate path (probe).
	// Decimal arguments are loud-unimplemented where the decimal128 transcendental/quantize functions
	// mongod uses have no Go/driver equivalent.
	CodeMathNonNumeric  Code = 28765 // a single-numeric-arg op given a non-numeric type
	CodeAbsLongMin      Code = 28680 // can't take $abs of long long min
	CodeSqrtNegative    Code = 28714 // $sqrt's argument must be >= 0
	CodeLnNonPositive   Code = 28766 // $ln's argument must be a positive number
	CodeLog10NonPos     Code = 28761 // $log10's argument must be a positive number
	CodeLogArgNonNum    Code = 28756 // $log's argument must be numeric
	CodeLogBaseNonNum   Code = 28757 // $log's base must be numeric
	CodeLogArgNonPos    Code = 28758 // $log's argument must be a positive number
	CodeLogBaseInvalid  Code = 28759 // $log's base must be a positive number not equal to 1
	CodePowBaseNonNum   Code = 28762 // $pow's base must be numeric
	CodePowExpNonNum    Code = 28763 // $pow's exponent must be numeric
	CodePowZeroNegExp   Code = 28764 // $pow cannot take a base of 0 and a negative exponent
	CodeTrigOutOfBounds Code = 50989 // a bounded trig op's argument is out of its domain
	CodeTwoNumericArg1  Code = 51044 // a two-numeric-arg op's first argument is non-numeric
	CodeTwoNumericArg2  Code = 51045 // a two-numeric-arg op's second argument is non-numeric

	// $round / $trunc (expression.cpp evaluateRoundOrTrunc; arity is ExpressionRangedArity 1..2).
	CodeRangedArity       Code = 28667 // an op's argument count is outside its [min,max] range
	CodeRoundLongOverflow Code = 51080 // int/long $round/$trunc result overflows (Decimal128 kInvalid)
	CodeRoundNonNumeric   Code = 51081 // $round/$trunc value must be numeric
	CodeRoundPrecNonInt   Code = 51082 // $round/$trunc precision must be a 32-bit integral value
	CodeRoundPrecRange    Code = 51083 // $round/$trunc precision must be in [-20, 100]
	CodeCoerceToLong      Code = 16004 // can't coerce a non-numeric to long (a numeric precision is required)

	// string expressions (expression.cpp). Classic codes, verified identical on the SBE aggregate path
	// (probe). $concat is string-strict (nullish arg → null; non-string → 16702); $strLenBytes/$strLenCP
	// require a string argument (a nullish value is not exempt — it errors).
	CodeConcatNonString      Code = 16702 // $concat given a non-string, non-nullish argument
	CodeStrLenBytesType      Code = 34473 // $strLenBytes argument is not a string
	CodeStrLenCPType         Code = 34471 // $strLenCP argument is not a string
	CodeCoerceToStringType   Code = 16007 // Value::coerceToString — a type with no string coercion ($toLower/$toUpper/$strcasecmp/$substr*)
	CodeCoerceOutOfRangeLong Code = 31109 // Value::coerceToLong — a double out of [int64] range (assertValueInRangeLong)

	// $substrBytes / $substr (ExpressionSubstrBytes — $substr is a deprecated alias). Byte offsets;
	// coerceToLong index/length; negative length → rest of string.
	CodeSubstrBytesStartType Code = 16034 // starting index is not numeric
	CodeSubstrBytesLenType   Code = 16035 // length is not numeric
	CodeSubstrBytesStartNeg  Code = 50752 // starting index is negative
	CodeSubstrBytesStartCont Code = 28656 // starting index is a UTF-8 continuation byte
	CodeSubstrBytesEndCont   Code = 28657 // ending index is in the middle of a UTF-8 character

	// $substrCP (ExpressionSubstrCP). Code-point offsets; index/length must be int32-integral; negative
	// length errors (not rest-of-string).
	CodeSubstrCPStartType     Code = 34450 // starting index is not numeric
	CodeSubstrCPStartIntegral Code = 34451 // starting index is not a 32-bit integral value
	CodeSubstrCPLenType       Code = 34452 // length is not numeric
	CodeSubstrCPLenIntegral   Code = 34453 // length is not a 32-bit integral value
	CodeSubstrCPLenNeg        Code = 34454 // length is negative
	CodeSubstrCPStartNeg      Code = 34455 // starting index is negative
	CodeSubstrCPBadUTF8       Code = 34456 // malformed UTF-8 met while walking code points (34456-34459)

	// $split (ExpressionSplit). Byte-wise split on a non-empty separator; nullish args → null.
	CodeSplitInputType Code = 40085 // $split first argument is not a string
	CodeSplitSepType   Code = 40086 // $split separator is not a string
	CodeSplitEmptySep  Code = 40087 // $split separator is empty

	// $trim / $ltrim / $rtrim (ExpressionTrim, str_trim_utils). Object form {input, chars?}.
	CodeTrimNotObject    Code = 50696   // argument is not an object
	CodeTrimUnknownArg   Code = 50694   // unknown argument (only input/chars)
	CodeTrimMissingInput Code = 50695   // missing 'input'
	CodeTrimInputType    Code = 50699   // 'input' is not a string
	CodeTrimCharsType    Code = 50700   // 'chars' is not a string
	CodeTrimInvalidUTF8  Code = 5156305 // 'chars' contains invalid UTF-8

	// $setWindowFields (document_source_set_window_fields.cpp + window_function/window_bounds.cpp). The
	// stage spec is a strict IDL struct (partitionBy/sortBy/output) — an unknown field is
	// CodeIDLUnknownField (40415), a missing 'output' is CodeIDLFailedToParse (40414), a non-object
	// sortBy/output is CodeTypeMismatch (14); a partitionBy that evaluates to an array is also
	// TypeMismatch (partition_key_comparator.h). The per-output window-function parse errors (unknown
	// window function, two functions, unknown argument, bad 'window' object) reuse CodeFailedToParse (9).
	CodeWindowOutputConflict    Code = 6307900 // 'output' specification contains two conflicting paths
	CodeWindowBoundsNotInOrder  Code = 5339900 // lower window bound must not exceed the upper bound
	CodeWindowDocBoundsNeedSort Code = 5339901 // document-based bounds require a sortBy
	CodeWindowRangeNeedsSort    Code = 5339902 // range-based bounds require a single-field sortBy
	CodeWindowRangeNeedsAsc     Code = 8947401 // range-based bounds require an ascending sortBy
	// Range-based window runtime sortBy-type checks (partition_iterator.cpp getEndpointsRangeBased): a
	// 'unit' range needs a Date sortBy; a unitless range needs a numeric one.
	CodeWindowRangeUnitNeedsDate Code = 5429513 // range 'unit' window expects the sortBy field to be a Date
	CodeWindowRangeNumNeedsUnit  Code = 5429413 // a Date sortBy in a range window requires a 'unit'
	CodeWindowRangeNeedsNumber   Code = 5429414 // a unitless range window expects the sortBy field to be numeric
	// $rank/$denseRank/$documentNumber (accumulator_rank.cpp + window_function_expression.h
	// ExpressionFromRankAccumulator::parse): they take no arguments and require a single-element sortBy.
	CodeWindowRankNoArgs     Code = 5371601 // rank-style window functions take no other arguments
	CodeWindowRankSortBy     Code = 5371602 // a rank-style function requires a single-element sortBy
	CodeWindowRankEmptyValue Code = 5371603 // a rank-style function must be specified with '{}' as the value
	// $linearFill (window_function_expression.h ExpressionLinearFill::parse + window_function_exec_linear_fill.cpp).
	// A non-numeric fill / non-numeric-non-date sortBy / numeric-vs-date sortBy-type conflict is
	// CodeTypeMismatch (14).
	CodeWindowLinearFillSortBy      Code = 605001  // $linearFill requires a single-element top-level sortBy
	CodeWindowLinearFillRepeatedKey Code = 6050106 // no repeated values in the sortBy field within a partition
	// $integral/$derivative (window_function_exec_derivative.cpp / window_function_integral.cpp +
	// ExpressionWithUnit). A non-string / unknown 'unit', the missing 'input', wrong field shapes, and a
	// $derivative without explicit window bounds are CodeFailedToParse (9).
	CodeWindowUnitTooLarge      Code = 5490710 // $integral/$derivative 'unit' must be 'week' or smaller
	CodeDerivativeUnitNeedsDate Code = 5624900 // $derivative with 'unit' expects the sortBy field to be a Date
	CodeDerivativeDateNeedsUnit Code = 5624901 // $derivative where the sortBy is a Date requires a 'unit'
	CodeDerivativeNeedsNumeric  Code = 5624902 // $derivative (no 'unit') expects the sortBy field to be numeric
	CodeDerivativeInputNullish  Code = 5624903 // $derivative input must not be null or missing
	CodeIntegralInvalidValue    Code = 5423900 // $integral input must be [sortBy(numeric|date), input(numeric)]
	CodeIntegralUnitNeedsDate   Code = 5423901 // $integral with 'unit' expects the sortBy field to be a Date
	CodeIntegralNeedsNumeric    Code = 5423902 // $integral (no 'unit') expects the sortBy field to be numeric

	// $fill (document_source_fill.cpp). $fill is parse-time SUGAR that desugars to a $setWindowFields (for
	// 'method' output fields: locf→$locf, linear→$linearFill) followed by an $addFields (for 'value' output
	// fields: {$ifNull: ["$f", <value>]}). These Location codes are $fill's own uasserts; a non-object stage
	// spec is CodeFailedToParse (9), and the FillSpec/FillOutputSpec strict IDL errors are CodeTypeMismatch
	// (14, a wrong-typed field, incl. a partitionBy neither object nor string), CodeIDLUnknownField (40415),
	// and a missing required 'output' CodeIDLFailedToParse (40414).
	CodeFillOutputSpecObject Code = 6050200 // each fill output specification must be an object
	CodeFillBothMethodValue  Code = 6050201 // an output spec has both 'method' and 'value'
	CodeFillBadMethod        Code = 6050202 // 'method' must be 'locf' or 'linear'
	CodeFillOutputEmpty      Code = 6050203 // 'output' must contain an object with at least one element
	CodeFillBothPartition    Code = 6050204 // at most one of 'partitionBy' / 'partitionByFields'

	// $densify (document_source_densify.cpp + RangeStatement::parse). $densify desugars to a $sort plus a
	// generative $_internalDensify. The DensifySpec/RangeSpec strict IDL errors reuse CodeTypeMismatch (14,
	// a wrong-typed field / non-numeric step), CodeIDLUnknownField (40415), and a missing required
	// field/step/bounds CodeIDLFailedToParse (40414); a non-object stage spec is CodeFailedToParse (9), and
	// an invalid 'unit' string is CodeFailedToParse ("unknown time unit value"). These Location codes are
	// $densify's own uasserts.
	CodeDensifyStepPositive     Code = 5733401 // step must be a strictly positive numeric value
	CodeDensifyStepDateWhole    Code = 6586400 // step must be a whole number when densifying a date range
	CodeDensifyBoundsTwoElems   Code = 5733403 // a bounding array must have exactly two elements
	CodeDensifyBoundsAscending  Code = 5733402 // a bounding array must be ascending (two dates or two numbers)
	CodeDensifyNumericNoUnit    Code = 5733409 // numeric bounds may not have a unit parameter
	CodeDensifyBoundsBothNum    Code = 5733406 // a bounding array must contain both numeric (array[1] not numeric)
	CodeDensifySameType         Code = 5876900 // upper bound, lower bound, and step must all have the same type
	CodeDensifyBoundsBothDate   Code = 5733405 // a bounding array must contain both dates (array[1] not a date)
	CodeDensifyDateNeedsUnit    Code = 5733410 // a bounding array of dates must specify a unit
	CodeDensifyBoundsType       Code = 5946800 // explicit bounds must be numeric or dates
	CodeDensifyBoundsString     Code = 5946802 // bounds string must be 'full' or 'partition'
	CodeDensifyBoundsShape      Code = 5733404 // bounds must be 'full'/'partition' or an ascending two-element array
	CodeDensifyPartitionBounds  Code = 5733408 // 'partition' bounds require a non-empty partitionByFields
	CodeDensifyFieldInPartition Code = 8993000 // partitionByFields cannot include the densified field
	CodeDensifyFieldType        Code = 5733201 // densify field must be numeric or a date (runtime)
	CodeDensifyUnitMismatch     Code = 6053600 // densify value type does not match the step unit (runtime)
	CodeDensifyTooManyDocs      Code = 5897900 // generated documents exceeded internalQueryMaxAllowedDensifyDocs

	// $switch (expression.cpp:ExpressionSwitch::parse / optimize / evaluate).
	CodeSwitchNotObject       Code = 40060   // $switch requires an object as an argument
	CodeSwitchBranchesNotArr  Code = 40061   // $switch expected an array for 'branches'
	CodeSwitchBranchNotObject Code = 40062   // $switch expected each branch to be an object
	CodeSwitchBranchUnknownA  Code = 40063   // $switch found an unknown argument to a branch
	CodeSwitchBranchNoCase    Code = 40064   // $switch requires each branch have a 'case' expression
	CodeSwitchBranchNoThen    Code = 40065   // $switch requires each branch have a 'then' expression
	CodeSwitchNoMatchNoDflt   Code = 40066   // no matching branch and no default (classic interpreter, eval time)
	CodeSwitchNoMatchSBE      Code = 7158303 // no matching branch and no default (SBE expression path, eval time)
	CodeSwitchUnknownArg      Code = 40067   // $switch found an unknown argument
	CodeSwitchAllFalseNoDflt  Code = 40069   // all cases evaluate to false without a default (optimize time)
)

// Name returns the mongod codeName for c (the `codeName` field of an error reply). ErrorCodes return
// their enum name; a Location code (not in the enum) returns "Location<N>", as mongod does.
func (c Code) Name() string {
	if n, ok := codeNames[c]; ok {
		return n
	}
	return "Location" + strconv.Itoa(int(c))
}

// CommandError is a coded command failure. Handlers return it on failure; the dispatcher renders it
// to the {ok:0, errmsg, code, codeName} reply mongod sends. codeName is derived from Code, so the
// two can never drift.
type CommandError struct {
	Code    Code
	Message string
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("%s (%d): %s", e.Code.Name(), int32(e.Code), e.Message)
}

// Reply renders the error as the command reply document mongod returns for a failed command. `ok` is
// the double 0.0 mongod emits.
func (e *CommandError) Reply() bson.D {
	return bson.D{
		{Key: "ok", Value: float64(0)},
		{Key: "errmsg", Value: e.Message},
		{Key: "code", Value: int32(e.Code)},
		{Key: "codeName", Value: e.Code.Name()},
	}
}

// New builds a coded command error.
func New(code Code, msg string) *CommandError { return &CommandError{Code: code, Message: msg} }

// Newf builds a coded command error with a formatted message.
func Newf(code Code, format string, a ...any) *CommandError {
	return &CommandError{Code: code, Message: fmt.Sprintf(format, a...)}
}

// CommandNotFound is the loud error for a command absent from the dispatch table (the trichotomy's
// unimplemented-loud — never a silent {ok:1}).
func CommandNotFound(name string) *CommandError {
	return Newf(CodeCommandNotFound, "no such command: '%s'", name)
}

// CommandNotSupported is the loud error for a command moncko recognizes (a real MongoDB command)
// but does not implement — distinct from CommandNotFound, which is for commands that do not exist.
// It is never a wrong result and is never shipped as parity; it marks the unimplemented-loud state.
func CommandNotSupported(name string) *CommandError {
	return Newf(CodeCommandNotSupported, "moncko: command '%s' is recognized but not yet implemented", name)
}

// Unimplemented is the loud error for a recognized feature/option moncko does not yet handle (e.g.
// a query filter before the matcher lands) — the unimplemented-loud state, never a wrong result.
func Unimplemented(feature string) *CommandError {
	return Newf(CodeCommandNotSupported, "moncko: %s is not yet implemented", feature)
}

// DuplicateKey is the E11000 error for inserting a document whose _id already exists in the
// collection (the message text is non-contractual; the code is what parity pins).
func DuplicateKey(ns string) *CommandError {
	return Newf(CodeDuplicateKey, "E11000 duplicate key error collection: %s index: _id_", ns)
}

// CursorNotFound is returned by getMore for a cursor id that is unknown or already exhausted.
func CursorNotFound(id int64) *CommandError {
	return Newf(CodeCursorNotFound, "cursor id %d not found", id)
}

// Internal wraps an unexpected failure (e.g. a reply that fails to marshal).
func Internal(msg string) *CommandError { return New(CodeInternalError, msg) }
