package conformance

import (
	"iter"
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// regionRunMeta is the spine-side (hermetic) half of one parity region-run (docs/design/surface.md §3.1,
// §11.5): the declared region a differential proves — identified by the representative atom whose partition
// declares it (atom; exact vs transcendental share a region NAME but differ in compare, so the lookup atom
// disambiguates) + the region name — the subtest label that names the run, and the operator set the run
// provides parity evidence for (ops). The conformance half — the corpus genDoc/genSpec — is regionRunGen,
// joined by (family, label). This is the generic collapse of the ~28 per-family *RegionBindings.
type regionRunMeta struct {
	label  string   // subtest label, unique within the family
	atom   string   // representative atom whose partition declares region
	region string   // spine region name
	ops    []string // the atoms this run provides parity evidence for
}

// regionFamilySpec groups one partition map (one catalogue.*Partitions) with its hermetic coverage generator
// and its region-runs. The coverage gen roams the family's claimed operand domain for the §8 coverage proof;
// the runs are the per-region differential bindings. One spec per distinct partition map.
type regionFamilySpec struct {
	name     string
	parts    map[string]surface.Partition
	coverage func(*rapid.T) value.Value
	runs     []regionRunMeta
}

// regionFamilies is the single registry of every parity region-run across the expr families — the §11.5
// end-state (docs/design/surface.md §11 step 5, §12.3) that replaces the per-family *RegionBindings and the
// per-family consistency/coverage/cover-declared-rows meta-test clones with one spine-driven set. The
// conformance corpus generators are attached by regionRunGens (joined by (family, label), pinned by
// TestRegionRunGenBijection). It GROWS as each family migrates off its per-family TestDiffXRegions driver.
func regionFamilies() []regionFamilySpec {
	return []regionFamilySpec{
		{
			name:     "math",
			parts:    catalogue.ExprPartitions(),
			coverage: genMathOperand,
			runs: []regionRunMeta{
				{label: "exact int-long-double", atom: "$abs", region: "int/long/double", ops: exprExactMathOps},
				{label: "exact decimal", atom: "$abs", region: "decimal", ops: exprExactMathOps},
				{label: "transcendental int-long-double", atom: "$exp", region: "int/long/double", ops: exprTranscendentalOps},
				{label: "trig int-long-double", atom: "$sin", region: "int/long/double", ops: exprTrigOps},
				// The per-outcome null + error regions are identical across the exact/transcendental/trig
				// partitions (a null/missing operand → null result; a non-numeric operand → eval error), so one
				// run each covers every math atom (docs/design/surface.md §3.1, region-outcome-split).
				{label: "null", atom: "$abs", region: "null", ops: exprAllMathOps},
				{label: "non-numeric error", atom: "$abs", region: "non-numeric error", ops: exprAllMathOps},
			},
		},
		{
			// The arithmetic operators, two op-groups (the single-operand-with-identity characterization: $a op K
			// with a fixed identity, so $a's kind/value drives the outcome). $multiply/$divide/$mod (arithStrict):
			// numeric → byteExact, nullish → null, other (incl Date) → error. $add/$subtract (arithDate): numeric
			// OR Date → byteExact (date±0→date), nullish → null, other-non-date → error. The multi-operand
			// promotion / zero-divisor / date space is the agreement runs (TestDiffArithmeticRapid,
			// TestDiffArithDecimalAgreement), regions ⊥ agreement.
			name:     "arith",
			parts:    catalogue.ArithPartitions(),
			coverage: genArithCoverageV,
			runs: []regionRunMeta{
				{label: "strict numeric", atom: "$multiply", region: "numeric", ops: arithStrictExprOps},
				{label: "strict null", atom: "$multiply", region: "null", ops: arithStrictExprOps},
				{label: "strict error", atom: "$multiply", region: "non-numeric error", ops: arithStrictExprOps},
				{label: "date numeric-or-date", atom: "$add", region: "numeric-or-date", ops: arithDateExprOps},
				{label: "date null", atom: "$add", region: "null", ops: arithDateExprOps},
				{label: "date error", atom: "$add", region: "non-numeric error", ops: arithDateExprOps},
			},
		},
		{
			name:     "typeOp",
			parts:    catalogue.TypeOpPartitions(),
			coverage: genAnyTypeOperand,
			runs: []regionRunMeta{
				{label: "any type", atom: "$type", region: "any type", ops: typeOpExprOps},
			},
		},
		{
			// $binarySize: split out of the vacuous "any type" region into one honest three-region cover — a
			// string/BinData operand → byteExact length, nullish → null, any other non-nullish operand → the 51276
			// error. The success boundary is value-level (a BinData is OperandOther), so a ClassifierToken. The op
			// is unary/bare (no arg-shape space), so there is NO agreement run.
			name:     "binarySize",
			parts:    catalogue.BinarySizePartitions(),
			coverage: genBinarySizeOperand,
			runs: []regionRunMeta{
				{label: "binary-sizeable", atom: "$binarySize", region: "binary-sizeable", ops: binarySizeExprOps},
				{label: "binary null", atom: "$binarySize", region: "null", ops: binarySizeExprOps},
				{label: "binary error", atom: "$binarySize", region: "non-sizeable error", ops: binarySizeExprOps},
			},
		},
		{
			// $bsonSize: split out of the vacuous "any type" region into one honest three-region cover — a document
			// operand → byteExact serialized size, nullish → null, any other non-nullish operand (incl. an array) →
			// the 31393 error. The success boundary is value-level (a document is OperandOther), so a ClassifierToken.
			// Unary/bare, so NO agreement run.
			name:     "bsonSize",
			parts:    catalogue.BsonSizePartitions(),
			coverage: genBsonSizeOperand,
			runs: []regionRunMeta{
				{label: "bson-sizeable", atom: "$bsonSize", region: "bson-sizeable", ops: bsonSizeExprOps},
				{label: "bson null", atom: "$bsonSize", region: "null", ops: bsonSizeExprOps},
				{label: "bson error", atom: "$bsonSize", region: "non-document error", ops: bsonSizeExprOps},
			},
		},
		{
			name:     "bitwise",
			parts:    catalogue.BitwisePartitions(),
			coverage: genBitwiseOperand,
			runs: []regionRunMeta{
				{label: "int/long", atom: "$bitAnd", region: "int/long", ops: bitwiseExprOps},
				// The per-outcome null + error regions are identical across every bitwise atom (a nullish
				// operand → null; a non-int/long operand → eval error), so one run each covers all four
				// (region-outcome-split, mirroring the math null/error runs).
				{label: "null", atom: "$bitAnd", region: "null", ops: bitwiseExprOps},
				{label: "non-integer error", atom: "$bitAnd", region: "non-integer error", ops: bitwiseExprOps},
			},
		},
		{
			// The array-input operators ($reverseArray/$slice/$indexOfArray): one honest three-region cover (an
			// array input → byteExact success, nullish → null, non-array → eval error), the isString shape with
			// isArray. The positional index/count/search args are held valid; their error space is a separate
			// agreement run (TestDiffArrayOpAgreement, regions ⊥ agreement).
			name:     "arrayOp",
			parts:    catalogue.ArrayOpPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "array success", atom: "$reverseArray", region: "array", ops: arrayOpExprOps},
				{label: "array null", atom: "$reverseArray", region: "null", ops: arrayOpExprOps},
				{label: "array error", atom: "$reverseArray", region: "non-array error", ops: arrayOpExprOps},
			},
		},
		{
			// $reduce: an array-input fold with a byteExact result — one honest three-region cover (an array
			// input → byteExact success, nullish → null, non-array → eval error), the isArray shape. The
			// initialValue / in (fold logic) are held at a never-erroring rebuild fold; their full space (folds
			// that error on a type clash, varied accumulators, constant inputs) is a separate agreement run
			// (TestDiffReduceAgreement, regions ⊥ agreement).
			name:     "reduce",
			parts:    catalogue.ReducePartitions(),
			coverage: genReduceOperand,
			runs: []regionRunMeta{
				{label: "array success", atom: "$reduce", region: "array", ops: reduceExprOps},
				{label: "array null", atom: "$reduce", region: "null", ops: reduceExprOps},
				{label: "array error", atom: "$reduce", region: "non-array error", ops: reduceExprOps},
			},
		},
		{
			// $map/$filter: null-propagating array-loop — array → logicalOrdered success (held identity
			// transform), nullish → null, non-array → argument error. The element transform ('in'/'cond') and
			// arg-shape parse space is a regions-⊥-agreement run (TestDiffMapFilterAgreement).
			name:     "mapFilter",
			parts:    catalogue.MapFilterPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "mf array", atom: "$map", region: "array", ops: mapFilterExprOps},
				{label: "mf null", atom: "$map", region: "null", ops: mapFilterExprOps},
				{label: "mf error", atom: "$map", region: "non-array error", ops: mapFilterExprOps},
			},
		},
		{
			name:     "stringConcat",
			parts:    catalogue.StringConcatPartitions(),
			coverage: genStringConcatOperand,
			runs: []regionRunMeta{
				{label: "concat string", atom: "$concat", region: "string", ops: []string{"$concat"}},
				{label: "concat null", atom: "$concat", region: "null", ops: []string{"$concat"}},
				{label: "concat error", atom: "$concat", region: "non-string error", ops: []string{"$concat"}},
				{label: "strLen string", atom: "$strLenBytes", region: "string", ops: []string{"$strLenBytes", "$strLenCP"}},
				{label: "strLen error", atom: "$strLenBytes", region: "non-string error", ops: []string{"$strLenBytes", "$strLenCP"}},
			},
		},
		{
			// The coercing string-case operators ($toLower/$toUpper/$strcasecmp): the shared coerceToString cover
			// (a string-coercible operand → byteExact result, a non-coercible non-date operand → 16007; NO null
			// region, since a nullish operand coerces to "" — a success), the same shape $substr* uses. The success
			// source draws the FULL coercible set (incl. double/decimal — the prior lumped corpus proved their
			// coercion byteExact). $strcasecmp's second operand / comparison space is the agreement run
			// (TestDiffStringCaseAgreement, regions ⊥ agreement).
			name:     "stringCase",
			parts:    catalogue.StringCasePartitions(),
			coverage: genStringCaseOperand,
			runs: []regionRunMeta{
				{label: "string-coercible", atom: "$toLower", region: "string-coercible", ops: stringCaseExprOps},
				{label: "non-coercible error", atom: "$toLower", region: "non-coercible error", ops: stringCaseExprOps},
			},
		},
		{
			// The UTC date-component extractors ($year/…): one honest three-region cover (a date-coercible operand
			// → byteExact component, nullish → null, a non-date → the 16006 coercion error), the ts shape with
			// isDateCoercible. The timezone arg is held at the bare-operand UTC default; its arg-shape / parse-error
			// space is a separate agreement run (TestDiffDateExtractAgreement, regions ⊥ agreement).
			name:     "dateExtract",
			parts:    catalogue.DateExtractPartitions(),
			coverage: genDateExtractOperand,
			runs: []regionRunMeta{
				{label: "date success", atom: "$year", region: "date", ops: dateExtractExprOps},
				{label: "date null", atom: "$year", region: "null", ops: dateExtractExprOps},
				{label: "date error", atom: "$year", region: "non-date error", ops: dateExtractExprOps},
			},
		},
		{
			name:     "range",
			parts:    catalogue.RangePartitions(),
			coverage: genRangeOperand,
			// $range is irreducibly value-level (docs/design/domain-algebra.md §0): two complementary
			// ClassifierToken regions, "valid" (byteExact success) and "invalid" (its negation, eval error by
			// code). The mixed/runtime-determined space is a separate agreement run (TestDiffRangeMixedAgreement,
			// regions ⊥ agreement), not a region.
			runs: []regionRunMeta{
				{label: "valid", atom: "$range", region: "valid", ops: rangeExprOps},
				{label: "invalid", atom: "$range", region: "invalid", ops: rangeExprOps},
			},
		},
		{
			name:     "roundTrunc",
			parts:    catalogue.RoundTruncPartitions(),
			coverage: genRoundTruncOperand,
			runs: []regionRunMeta{
				{label: "int/long/decimal", atom: "$round", region: "int/long/decimal", ops: roundTruncExprOps},
				{label: "double", atom: "$round", region: "double", ops: roundTruncExprOps},
				{label: "null", atom: "$round", region: "null", ops: roundTruncExprOps},
				{label: "non-numeric error", atom: "$round", region: "non-numeric error", ops: roundTruncExprOps},
			},
		},
		{
			// The set expressions, two null-handling groups (the $concat/$strLen asymmetry with isArray).
			// Null-propagating ($setUnion/$setIntersection/$setDifference): array → byteExact success, nullish →
			// null, non-array → error. Null-erroring ($setEquals/$setIsSubset): array → success, ANY non-array
			// INCLUDING nullish → error. The variadic space is a regions-⊥-agreement run (TestDiffSetOpAgreement).
			name:     "setOp",
			parts:    catalogue.SetOpPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "set array", atom: "$setUnion", region: "array", ops: setOpNullPropExprOps},
				{label: "set null", atom: "$setUnion", region: "null", ops: setOpNullPropExprOps},
				{label: "set error", atom: "$setUnion", region: "non-array error", ops: setOpNullPropExprOps},
				{label: "set strict array", atom: "$setEquals", region: "array", ops: setOpStrictExprOps},
				{label: "set strict error", atom: "$setEquals", region: "non-array error", ops: setOpStrictExprOps},
			},
		},
		{
			// The regex operators ($regexFind/$regexFindAll/$regexMatch): one honest two-region cover. A string
			// OR nullish input is a SUCCESS (a match result, or the defined no-match null/[]/false); only a
			// non-string non-nullish input rejects (51104). The pattern / options / arg-shape space is a separate
			// agreement run (TestDiffRegexFindAgreement / TestDiffRegexMatchAgreement, regions ⊥ agreement).
			name:     "regex",
			parts:    catalogue.RegexPartitions(),
			coverage: genStringConcatOperand,
			runs: []regionRunMeta{
				{label: "regex success", atom: "$regexFind", region: "string-or-nullish", ops: regexExprOps},
				{label: "regex error", atom: "$regexFind", region: "non-string error", ops: regexExprOps},
			},
		},
		{
			// The document-input object operators ($mergeObjects/$objectToArray) — per-atom honest covers (they
			// DISAGREE on nullish: $mergeObjects skips it → {} success / no null region; $objectToArray → null).
			// Success is the value-level isObject ClassifierToken compared logicalOrdered (server-constructed field
			// order). The multi-arg merge / object-literal / $$REMOVE space is a regions-⊥-agreement run
			// (TestDiffObjectAgreement).
			name:     "object",
			parts:    catalogue.ObjectPartitions(),
			coverage: genObjectInputV,
			runs: []regionRunMeta{
				{label: "merge obj-or-nullish", atom: "$mergeObjects", region: "object-or-nullish", ops: mergeObjectsOps},
				{label: "merge error", atom: "$mergeObjects", region: "non-object error", ops: mergeObjectsOps},
				{label: "o2a object", atom: "$objectToArray", region: "object", ops: objectToArrayOps},
				{label: "o2a null", atom: "$objectToArray", region: "null", ops: objectToArrayOps},
				{label: "o2a error", atom: "$objectToArray", region: "non-object error", ops: objectToArrayOps},
			},
		},
		{
			// $arrayToObject: an ARRAY of well-formed pairs → the reconstructed document (logicalOrdered), nullish →
			// null, a non-array OR an array of malformed pairs → an eval error. The success is value-level (which
			// pairs are well-formed — a validPairArray ClassifierToken mirroring arrayToObjectPair, the $range
			// precedent). The full malformation sweep is the agreement run (TestDiffObjectAgreement).
			name:     "arrayToObject",
			parts:    catalogue.ArrayToObjectPartitions(),
			coverage: genArrayToObjectCovV,
			runs: []regionRunMeta{
				{label: "valid pairs", atom: "$arrayToObject", region: "valid-pairs", ops: arrayToObjectOps},
				{label: "a2o null", atom: "$arrayToObject", region: "null", ops: arrayToObjectOps},
				{label: "a2o error", atom: "$arrayToObject", region: "invalid error", ops: arrayToObjectOps},
			},
		},
		{
			// The field-access operators: per-atom honest covers (the $concat/$strLen asymmetry, with isObject).
			// $getField is TOTAL on its input (non-object → missing, never errors) → a vacuous "any type" region;
			// $setField/$unsetField REJECT a non-object input (4161105) → the isObject success / null / non-object
			// error cover. The field-arg / value space is a regions-⊥-agreement run (TestDiffGetSetFieldAgreement).
			// The coverage gen is genObjectInputV (document/nullish/non-object) — chosen to drive the $setField
			// split; the $getField "any type" region absorbs every sampled operand, and its long/decimal inputs
			// (all → missing, like any non-object) ride the agreement run's full-kind genValue(0) corpus.
			name:     "getSetField",
			parts:    catalogue.GetSetFieldPartitions(),
			coverage: genObjectInputV,
			runs: []regionRunMeta{
				{label: "getField any type", atom: "$getField", region: "any type", ops: []string{"$getField"}},
				{label: "setField object", atom: "$setField", region: "object", ops: []string{"$setField", "$unsetField"}},
				{label: "setField null", atom: "$setField", region: "null", ops: []string{"$setField", "$unsetField"}},
				{label: "setField error", atom: "$setField", region: "non-object error", ops: []string{"$setField", "$unsetField"}},
			},
		},
		{
			// The coercing substring operators ($substrBytes/$substr/$substrCP): one honest VALUE-LEVEL two-region
			// cover (coerceStringPartition, shared with the string-case ops) — a string-coercible operand (a string /
			// number / nullish / in-range-year Date, since nullish → "" and a Date → the UTC ISO string are SUCCESSes,
			// NO null region) → the byteExact substring, a non-coercible non-date operand → the 16007 error. A Timestamp
			// (loud-115) and an out-of-range-year Date (18537) are excluded — in neither region. The index/length args
			// are held valid; their arg-shape / range / UTF-8-split error space is a separate agreement run
			// (TestDiffSubstrAgreement).
			name:     "string",
			parts:    catalogue.StringByteExactPartitions(),
			coverage: genSubstrOperand,
			runs: []regionRunMeta{
				{label: "string-coercible", atom: "$substrBytes", region: "string-coercible", ops: substrExprOps},
				{label: "non-coercible error", atom: "$substrBytes", region: "non-coercible error", ops: substrExprOps},
			},
		},
		{
			// The null-propagating string-strict cluster ($split/$trim*/$replace*/$indexOf*): one honest
			// per-outcome cover (stringNullPropPartition) drives all eight ops — a string INPUT → byteExact
			// success, nullish → null, non-string → eval error — with the other args held at valid constants.
			// The positional / arg-shape space is a separate agreement run (TestDiffStringClusterAgreement,
			// regions ⊥ agreement), not a region.
			name:     "stringStrict",
			parts:    catalogue.StringNullPropPartitions(),
			coverage: genStringConcatOperand,
			runs: []regionRunMeta{
				{label: "strict string", atom: "$split", region: "string", ops: stringNullPropExprOps},
				{label: "strict null", atom: "$split", region: "null", ops: stringNullPropExprOps},
				{label: "strict error", atom: "$split", region: "non-string error", ops: stringNullPropExprOps},
			},
		},
		{
			// The array-INPUT logical operators, two null-handling groups (the $concat/$strLen asymmetry with
			// isArray). Null-propagating ($arrayElemAt/$first/$last/$concatArrays): array → logicalOrdered success,
			// nullish → null, non-array → error. Null-erroring ($size/$in/$any/$all): array → success, ANY
			// non-array INCLUDING nullish → error (no null region). The positional / variadic / arity space is a
			// regions-⊥-agreement run (TestDiffArrayLogicalAgreement).
			name:     "arrayLogical",
			parts:    catalogue.ArrayLogicalPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "arrLog array", atom: "$arrayElemAt", region: "array", ops: arrayLogicalNullPropExprOps},
				{label: "arrLog null", atom: "$arrayElemAt", region: "null", ops: arrayLogicalNullPropExprOps},
				{label: "arrLog error", atom: "$arrayElemAt", region: "non-array error", ops: arrayLogicalNullPropExprOps},
				{label: "arrLog strict array", atom: "$size", region: "array", ops: arrayLogicalStrictExprOps},
				{label: "arrLog strict error", atom: "$size", region: "non-array error", ops: arrayLogicalStrictExprOps},
			},
		},
		{
			// $sortArray: an array-input operator with a byteExact (sorted) result — one honest three-region
			// cover (an array input → byteExact success, nullish → null, non-array → eval error), the isArray
			// shape. The sortBy spec (direction / by-field path / parse errors) is held at a valid constant; its
			// variation/error space is a separate agreement run (TestDiffSortArrayAgreement, regions ⊥ agreement).
			name:     "sortArray",
			parts:    catalogue.SortArrayPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "array success", atom: "$sortArray", region: "array", ops: []string{"$sortArray"}},
				{label: "array null", atom: "$sortArray", region: "null", ops: []string{"$sortArray"}},
				{label: "array error", atom: "$sortArray", region: "non-array error", ops: []string{"$sortArray"}},
			},
		},
		{
			// $zip: the parallel-array transpose, collapsed to a SINGLE input (inputs: [$a]) so $a's kind alone
			// drives one honest three-region cover (an array input → byteExact transpose, nullish → null, non-array
			// → eval error), the isArray shape. The multi-input / length / useLongestLength / defaults machinery is
			// a separate agreement run (TestDiffZipAgreement, regions ⊥ agreement).
			name:     "zip",
			parts:    catalogue.ZipPartitions(),
			coverage: genArrayOpOperand,
			runs: []regionRunMeta{
				{label: "array success", atom: "$zip", region: "array", ops: []string{"$zip"}},
				{label: "array null", atom: "$zip", region: "null", ops: []string{"$zip"}},
				{label: "array error", atom: "$zip", region: "non-array error", ops: []string{"$zip"}},
			},
		},
		{
			name:     "ts",
			parts:    catalogue.TsPartitions(),
			coverage: genTsOperand,
			runs: []regionRunMeta{
				{label: "timestamp", atom: "$tsSecond", region: "timestamp", ops: tsExprOps},
				{label: "null", atom: "$tsSecond", region: "null", ops: tsExprOps},
				{label: "non-timestamp error", atom: "$tsSecond", region: "non-timestamp error", ops: tsExprOps},
			},
		},
		{
			name:     "comparisonBoolean",
			parts:    catalogue.ComparisonBooleanPartitions(),
			coverage: genAnyTypeOperand,
			runs: []regionRunMeta{
				{label: "comparison", atom: "$eq", region: "any type", ops: []string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp"}},
				{label: "boolean", atom: "$and", region: "any type", ops: []string{"$and", "$or", "$not"}},
			},
		},
		{
			// The single-date-operand date operators ($dateToParts + the date arithmetic): one honest three-region
			// cover (a date-coercible operand → byteExact result, nullish → null, a non-date → the per-op coercion
			// error), the isDateCoercible shape shared with dateExtract. Every other argument (unit/amount/endDate/
			// timezone/binSize/iso8601/startOfWeek) is held valid so the date operand alone drives the outcome; their
			// arg-shape / parse-error space is separate agreement runs (TestDiffDateToParts/DateMathAgreement).
			name:     "dateValue",
			parts:    catalogue.DateValuePartitions(),
			coverage: genDateExtractOperand,
			runs: []regionRunMeta{
				{label: "date success", atom: "$dateToParts", region: "date", ops: dateValueExprOps},
				{label: "date null", atom: "$dateToParts", region: "null", ops: dateValueExprOps},
				{label: "date error", atom: "$dateToParts", region: "non-date error", ops: dateValueExprOps},
			},
		},
		{
			// $dateFromParts: a part-document constructor collapsed to a SINGLE proxy part (the 'year', others
			// defaulted) so the year's VALUE-LEVEL Domain drives one honest three-region cover — a validYear (an
			// integer in [1,9999]) → byteExact Date, nullish → null, an invalidYear (non-integral / out-of-range) →
			// the 40515/40523 error. The multi-part / iso-form / timezone / mixing space is a separate agreement run
			// (TestDiffDateFromPartsAgreement, regions ⊥ agreement — the $zip case).
			name:     "dateFromParts",
			parts:    catalogue.DateFromPartsPartitions(),
			coverage: genDateFromPartsOperand,
			runs: []regionRunMeta{
				{label: "date success", atom: "$dateFromParts", region: "date", ops: dateFromPartsExprOps},
				{label: "date null", atom: "$dateFromParts", region: "null", ops: dateFromPartsExprOps},
				{label: "date error", atom: "$dateFromParts", region: "invalid-year error", ops: dateFromPartsExprOps},
			},
		},
		{
			// $dateToString: one honest three-region cover (a date-coercible operand → byteExact rendered string,
			// nullish → null, a non-date → 16006), the isDateCoercible shape. The 'format' is held at a non-year
			// format and 'onNull'/'timezone' omitted so the date operand alone drives the outcome; the format (incl.
			// %Y / 18537) / onNull / timezone space is a separate agreement run (TestDiffDateToStringAgreement).
			name:     "dateToString",
			parts:    catalogue.DateToStringPartitions(),
			coverage: genDateExtractOperand,
			runs: []regionRunMeta{
				{label: "date success", atom: "$dateToString", region: "date", ops: []string{"$dateToString"}},
				{label: "date null", atom: "$dateToString", region: "null", ops: []string{"$dateToString"}},
				{label: "date error", atom: "$dateToString", region: "non-date error", ops: []string{"$dateToString"}},
			},
		},
		// convert/$toUUID are coupled families (differential-core.md §6 class ii): the corpus value and the
		// expr that consumes it are drawn together, so their conformance half is a bespoke Trial closure
		// (convertTrial/convertBinTrial) rather than the independent genDoc/genSpec. Their single spine region is
		// the surface.md §12.7 regions-⊥-agreement COLLAPSE (the (input×target×onError) outcome is value-within-
		// cell, not kind-splittable, and not total — see catalogue.convertAtoms): the consistency/coverage/cover-
		// rows meta-tests run but are VACUOUS over the all-kinds domain (one region claims everything), and there
		// is no generator⊆Domain honesty entry — the coupled differential + outcome-aware compareResults is the
		// real enforcement, which is why the deleted per-family TestConvert* clones are subsumed (chunk 2.3).
		{
			name:     "convert",
			parts:    catalogue.ConvertPartitions(),
			coverage: genAnyTypeOperand,
			runs: []regionRunMeta{
				{label: "convertible", atom: "$convert", region: "convertible",
					ops: []string{"$convert", "$toString", "$toBool", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toDate", "$toObjectId"}},
			},
		},
		{
			name:     "convertUUID",
			parts:    catalogue.ConvertUUIDPartitions(),
			coverage: genConvertUUIDOperand,
			runs: []regionRunMeta{
				{label: "convertible", atom: "$toUUID", region: "convertible", ops: []string{"$toUUID"}},
			},
		},
		// $toHashedIndexKey is a multi-arm family (differential-core.md §6 class ii): per check it runs a
		// dual-engine differential (SBE $project + classic find-$expr) over one corpus, driven by the generic
		// TestDiffRegions via hashedTrial (chunk 2.4). Spine half is a plain byteExact "any type" region.
		{
			name:     "hashed",
			parts:    catalogue.HashedPartitions(),
			coverage: genAnyTypeOperand,
			runs: []regionRunMeta{
				{label: "any type", atom: "$toHashedIndexKey", region: "any type", ops: []string{"$toHashedIndexKey"}},
			},
		},
		{
			// $sum/$avg/$min/$max/$stdDevPop/$stdDevSamp as aggregation expressions (ExpressionFromAccumulator):
			// the kernel skips non-numeric/nullish input and returns a number or null, NEVER an error — a single
			// byteExact "any value" total region. The multi-argument / arg-shape space is a regions-⊥-agreement
			// run (TestDiffAccumExprAgreement). The coverage gen is genAnyTypeOperand (the Domain is every kind).
			name:     "accumExpr",
			parts:    catalogue.AccumExprPartitions(),
			coverage: genAnyTypeOperand,
			runs: []regionRunMeta{
				{label: "any value", atom: "$sum", region: "any value", ops: accumExprOps},
			},
		},
		{
			// $minN/$maxN/$firstN/$lastN (ExpressionFromAccumulatorN): with 'n' held valid, an array input → the
			// selected array (logicalOrdered — non-contractual tie bytes/order), a non-array input (incl nullish)
			// → 5788200. The n-validation / spec-shape space is TestDiffAccumNExprAgreement.
			name:     "accumNExpr",
			parts:    catalogue.AccumNExprPartitions(),
			coverage: genAccumNCoverageV,
			runs: []regionRunMeta{
				{label: "array", atom: "$minN", region: "array", ops: accumNExprOps},
				{label: "non-array error", atom: "$minN", region: "non-array error", ops: accumNExprOps},
			},
		},
	}
}

// regionRun is the flattened (family, run) view of one region-run — the unit the spine meta-tests iterate, so
// the family→run nesting lives in ONE place (regionRuns) instead of being re-rolled per consumer.
type regionRun struct {
	family string
	run    regionRunMeta
}

// regionRuns yields every region-run across all families, flattening the family→run nesting (a Go iterator,
// matching value.Document.All). The evidence/bounded-path/cover-rows meta-tests and the run↔gen bijection range
// it; the differential driver keeps its own nested t.Run loop because the per-family subtest grouping is
// load-bearing (it is the evidence label path regionRunEvidenceLabel reconstructs).
func regionRuns() iter.Seq[regionRun] {
	return func(yield func(regionRun) bool) {
		for _, fam := range regionFamilies() {
			for _, run := range fam.runs {
				if !yield(regionRun{fam.name, run}) {
					return
				}
			}
		}
	}
}

// regionRunEvidenceLabel is the provenance label for a region-run's parity rows: the generic driver's subtest
// path. addAllRegionEvidence and TestDiffRegions agree on this format.
func regionRunEvidenceLabel(family, label string) string {
	return "TestDiffRegions/" + family + "/" + label
}

// addAllRegionEvidence binds every parity row each region-run covers to that run's differential evidence label
// (the generic TestDiffRegions subtest), for surfaceEvidence(). The §11.5 inversion: the region/compare are the
// spine's; the evidence label is the run's.
func addAllRegionEvidence(m map[string][]string) {
	for r := range regionRuns() {
		label := regionRunEvidenceLabel(r.family, r.run.label)
		for _, op := range r.run.ops {
			key := evidenceKey(surface.FamilyExpr, op, r.run.region)
			m[key] = append(m[key], label)
		}
	}
}

// allRegionBoundedPaths supplies the bounded-double approximation result path ("r", the universal $project
// result field) for every region-run whose declared row compare is boundedDoubleApprox — read from the spine,
// not hand-declared. The math transcendental/trig regions and the roundTrunc "double" region are boundedDoubleApprox.
func allRegionBoundedPaths() map[string][]string {
	rows := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		rows[row.Key()] = row
	}
	m := map[string][]string{}
	for r := range regionRuns() {
		for _, op := range r.run.ops {
			key := evidenceKey(surface.FamilyExpr, op, r.run.region)
			if rows[key].Compare == surface.CompareBoundedDoubleApprox {
				m[key] = []string{"r"}
			}
		}
	}
	return m
}

// TestRegionPartitionsConsistent pins that every registered family's partition is strength-consistent
// (docs/design/surface.md §3.1, §8): no input is claimed by two strength-incomparable regions. Confirmed
// dynamically over per-region predicates (the family's coverage generator supplies the inputs). The generic
// collapse of the per-family TestXPartitionConsistency clones.
func TestRegionPartitionsConsistent(t *testing.T) {
	for _, fam := range regionFamilies() {
		t.Run(fam.name, func(t *testing.T) {
			checkPartitionConsistency(t, fam.parts, fam.coverage)
		})
	}
}

// TestRegionPartitionsCover is the §8 coverage proof over every registered family: the family's coverage
// generator roams its claimed operand domain and every sampled operand's kind is claimed by some region of the
// atom's partition — no gaps. The generic collapse of the per-family TestXPartitionCoverage clones.
func TestRegionPartitionsCover(t *testing.T) {
	for _, fam := range regionFamilies() {
		t.Run(fam.name, func(t *testing.T) {
			checkPartitionCoverage(t, fam.parts, fam.coverage)
		})
	}
}

// isRegionRunner reports whether a runner is driven by a region-run in regionFamilies — the per-outcome region
// runners: exprParity (success + null-result) and exprEvalError (error). Other runners (failLoud for the
// decimal-deferred math regions, the payload runners) are covered by their own evidence paths, not region runs.
func isRegionRunner(r surface.EvidenceRunner) bool {
	return r == surface.EvidenceExprParity || r == surface.EvidenceExprEvalError
}

// TestRegionsCoverDeclaredRegionRows pins the §11.5 inversion both ways across every registered family: every
// (op, region) a run names is a declared region row (an exprParity success/null or an exprEvalError), covered
// by exactly one run; and every declared region row whose atom is owned by some registered family's partition
// is covered by some run. A region row no run drives — or a run naming a non-existent/non-region row, or two
// runs claiming one row — fails here. The generic collapse of the per-family *RegionsCoverDeclared* clones.
func TestRegionsCoverDeclaredRegionRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for r := range regionRuns() {
		by := r.family + "/" + r.run.label
		for _, op := range r.run.ops {
			key := evidenceKey(surface.FamilyExpr, op, r.run.region)
			row, ok := declared[key]
			if !ok || !isRegionRunner(row.Evidence.Runner) {
				t.Fatalf("%s: run names undeclared/non-region row %q", by, key)
			}
			if prev := covered[key]; prev != "" {
				t.Fatalf("row %s driven by both %q and %q", describeSurface(row), prev, by)
			}
			covered[key] = by
		}
	}
	owned := map[string]bool{}
	for _, fam := range regionFamilies() {
		for name := range fam.parts {
			owned[name] = true
		}
	}
	for _, row := range allSurfaceGuarantees() {
		if !isRegionRunner(row.Evidence.Runner) || !owned[row.Atom.Name] {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: region row driven by no region run", describeSurface(row))
		}
	}
}
