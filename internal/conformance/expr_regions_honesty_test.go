package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// --- the generator⊆Domain honesty registries (docs/design/surface.md §3.1, domain-algebra.md §5) ---

// valueLevelRun binds a VALUE-LEVEL (ClassifierToken) region run to its full argument-tuple generator — the
// single SOURCE the conformance differential lowers to a $project spec (rangeArgsSpec) AND the honesty meta-test
// reads directly. Positional / multi-arg validity (e.g. $range's rangeValid) is expressed as the whole tuple.
type valueLevelRun struct {
	family, label, atom, region string
	tupleGen                    func(*rapid.T) []value.Value
}

func valueLevelRuns() []valueLevelRun {
	return []valueLevelRun{
		{family: "range", label: "valid", atom: "$range", region: "valid", tupleGen: genRangeValidTuple},
		{family: "range", label: "invalid", atom: "$range", region: "invalid", tupleGen: genRangeInvalidTuple},
	}
}

// singleOperandRun binds a SINGLE-OPERAND region run to its operand SOURCE — the source regionFieldDoc derives
// the run's corpus from (a doc field) AND the honesty meta-test asserts stays inside the region's Domain. The
// Domain may be a KindSet (math/bitwise — a kind-decidable boundary) OR a ClassifierToken (ts — a value-level
// boundary WITHIN OperandOther, e.g. isTimestamp); regionPred dispatches either uniformly. The region is per-
// operand, so one representative operand confirms the source; a multi-operand doc fills each field from it.
// (Contrast valueLevelRuns: a multi-arg TUPLE whose validity spans positions, lowered to spec constants.)
type singleOperandRun struct {
	family, label, atom, region string
	operand                     func(*rapid.T) value.Value
}

func singleOperandRuns() []singleOperandRun {
	return []singleOperandRun{
		{family: "math", label: "exact int-long-double", atom: "$abs", region: "int/long/double", operand: genMathNum},
		{family: "math", label: "exact decimal", atom: "$abs", region: "decimal", operand: genDecMathNum},
		{family: "math", label: "transcendental int-long-double", atom: "$exp", region: "int/long/double", operand: genMathNum},
		{family: "math", label: "trig int-long-double", atom: "$sin", region: "int/long/double", operand: genTrigNum},
		{family: "math", label: "null", atom: "$abs", region: "null", operand: genMathNullishV},
		{family: "math", label: "non-numeric error", atom: "$abs", region: "non-numeric error", operand: genNonNumeric},
		{family: "bitwise", label: "int/long", atom: "$bitAnd", region: "int/long", operand: genBitIntLong},
		{family: "bitwise", label: "null", atom: "$bitAnd", region: "null", operand: genBitNullishV},
		{family: "bitwise", label: "non-integer error", atom: "$bitAnd", region: "non-integer error", operand: genBitNonInteger},
		{family: "ts", label: "timestamp", atom: "$tsSecond", region: "timestamp", operand: genTimestampV},
		{family: "ts", label: "null", atom: "$tsSecond", region: "null", operand: genTsNullishV},
		{family: "ts", label: "non-timestamp error", atom: "$tsSecond", region: "non-timestamp error", operand: genTsErrorV},
		// $binarySize / $bsonSize: the ts value-level shape — a sizeable operand (string/BinData; or a document)
		// → byteExact length/size, nullish → null, any other non-nullish operand → 51276 / 31393. The success
		// boundary is within OperandOther (a BinData / a document), so a ClassifierToken, not a KindSet.
		{family: "binarySize", label: "binary-sizeable", atom: "$binarySize", region: "binary-sizeable", operand: genBinarySizeableV},
		{family: "binarySize", label: "binary null", atom: "$binarySize", region: "null", operand: genStrNullishV},
		{family: "binarySize", label: "binary error", atom: "$binarySize", region: "non-sizeable error", operand: genNonBinarySizeableV},
		{family: "bsonSize", label: "bson-sizeable", atom: "$bsonSize", region: "bson-sizeable", operand: genBsonDocV},
		{family: "bsonSize", label: "bson null", atom: "$bsonSize", region: "null", operand: genStrNullishV},
		{family: "bsonSize", label: "bson error", atom: "$bsonSize", region: "non-document error", operand: genNonBsonDocV},
		{family: "roundTrunc", label: "int/long/decimal", atom: "$round", region: "int/long/decimal", operand: genRoundExactV},
		{family: "roundTrunc", label: "double", atom: "$round", region: "double", operand: genRoundDoubleV},
		{family: "roundTrunc", label: "null", atom: "$round", region: "null", operand: genRoundNullishV},
		{family: "roundTrunc", label: "non-numeric error", atom: "$round", region: "non-numeric error", operand: genNonNumeric},
		{family: "stringConcat", label: "concat string", atom: "$concat", region: "string", operand: genStringV},
		{family: "stringConcat", label: "concat null", atom: "$concat", region: "null", operand: genStrNullishV},
		{family: "stringConcat", label: "concat error", atom: "$concat", region: "non-string error", operand: genConcatNonStringV},
		{family: "stringConcat", label: "strLen string", atom: "$strLenBytes", region: "string", operand: genStringV},
		{family: "stringConcat", label: "strLen error", atom: "$strLenBytes", region: "non-string error", operand: genStrLenNonStringV},
		// The null-propagating string-strict cluster shares $concat's three-region cover and its operand sources:
		// a string input (genStringV) → byteExact success, a nullish input (genStrNullishV) → null, a non-string
		// non-nullish input (genConcatNonStringV) → eval error. The differing per-op other-args are held valid in
		// the differential (genStrictStringSpec); the input operand alone is the characterized Domain.
		{family: "stringStrict", label: "strict string", atom: "$split", region: "string", operand: genStringV},
		{family: "stringStrict", label: "strict null", atom: "$split", region: "null", operand: genStrNullishV},
		{family: "stringStrict", label: "strict error", atom: "$split", region: "non-string error", operand: genConcatNonStringV},
		// regex: nullish folds INTO the success region (string OR nullish → a defined comparable result, no
		// error); only a non-string non-nullish input rejects (51104). The success source draws string-or-nullish.
		{family: "regex", label: "regex success", atom: "$regexFind", region: "string-or-nullish", operand: genRegexDefinedV},
		{family: "regex", label: "regex error", atom: "$regexFind", region: "non-string error", operand: genConcatNonStringV},
		// arrayOp ($reverseArray/$slice/$indexOfArray): the isString shape with isArray — an array input →
		// byteExact success, nullish → null, a non-array non-nullish input → eval error (34435/28724/40090).
		{family: "arrayOp", label: "array success", atom: "$reverseArray", region: "array", operand: genArrayV},
		{family: "arrayOp", label: "array null", atom: "$reverseArray", region: "null", operand: genStrNullishV},
		{family: "arrayOp", label: "array error", atom: "$reverseArray", region: "non-array error", operand: genNonArrayV},
		// arith, single-operand-with-identity ($a op K). $multiply/$divide/$mod (arithStrict): numeric success,
		// null, other(incl Date) error. $add/$subtract (arithDate): numeric-OR-date success (date±0→date), null,
		// other-non-date error.
		{family: "arith", label: "strict numeric", atom: "$multiply", region: "numeric", operand: genArithNumericV},
		{family: "arith", label: "strict null", atom: "$multiply", region: "null", operand: genStrNullishV},
		{family: "arith", label: "strict error", atom: "$multiply", region: "non-numeric error", operand: genArithStrictErrorV},
		{family: "arith", label: "date numeric-or-date", atom: "$add", region: "numeric-or-date", operand: genArithNumOrDateV},
		{family: "arith", label: "date null", atom: "$add", region: "null", operand: genStrNullishV},
		{family: "arith", label: "date error", atom: "$add", region: "non-numeric error", operand: genArithNonNumNonDateV},
		// arrayLogical, two null-handling groups (the $concat/$strLen asymmetry with isArray). Null-propagating
		// ($arrayElemAt/$first/$last/$concatArrays): array success / null / non-array(non-nullish) error.
		// Null-erroring ($size/$in/$any/$all): array success / non-array-INCLUDING-nullish error, no null region.
		{family: "arrayLogical", label: "arrLog array", atom: "$arrayElemAt", region: "array", operand: genArrayV},
		{family: "arrayLogical", label: "arrLog null", atom: "$arrayElemAt", region: "null", operand: genStrNullishV},
		{family: "arrayLogical", label: "arrLog error", atom: "$arrayElemAt", region: "non-array error", operand: genNonArrayV},
		{family: "arrayLogical", label: "arrLog strict array", atom: "$size", region: "array", operand: genArrayV},
		{family: "arrayLogical", label: "arrLog strict error", atom: "$size", region: "non-array error", operand: genNonArrayInclNullishV},
		// accumNExpr ($minN/$maxN/$firstN/$lastN, n held valid): an array input → logicalOrdered selection, a
		// non-array input (incl nullish) → 5788200.
		{family: "accumNExpr", label: "array", atom: "$minN", region: "array", operand: genAccumNArrayV},
		{family: "accumNExpr", label: "non-array error", atom: "$minN", region: "non-array error", operand: genAccumNNonArrayV},
		// setOp, the $concat/$strLen asymmetry with isArray. Null-propagating ($setUnion/$setIntersection/
		// $setDifference): array / null / non-array(non-nullish) error. Null-erroring ($setEquals/$setIsSubset):
		// array / non-array-INCLUDING-nullish error, no null region.
		{family: "setOp", label: "set array", atom: "$setUnion", region: "array", operand: genArrayV},
		{family: "setOp", label: "set null", atom: "$setUnion", region: "null", operand: genStrNullishV},
		{family: "setOp", label: "set error", atom: "$setUnion", region: "non-array error", operand: genNonArrayV},
		{family: "setOp", label: "set strict array", atom: "$setEquals", region: "array", operand: genArrayV},
		{family: "setOp", label: "set strict error", atom: "$setEquals", region: "non-array error", operand: genNonArrayInclNullishV},
		// mapFilter ($map/$filter): null-propagating array-loop — array → logicalOrdered result, nullish → null,
		// non-array → argument error.
		{family: "mapFilter", label: "mf array", atom: "$map", region: "array", operand: genArrayV},
		{family: "mapFilter", label: "mf null", atom: "$map", region: "null", operand: genStrNullishV},
		{family: "mapFilter", label: "mf error", atom: "$map", region: "non-array error", operand: genNonArrayV},
		// sortArray ($sortArray): null-propagating array-input — array → byteExact sorted result, nullish → null,
		// non-array → eval error. The sortBy spec is held at a valid constant (the agreement run covers its space).
		{family: "sortArray", label: "array success", atom: "$sortArray", region: "array", operand: genArrayV},
		{family: "sortArray", label: "array null", atom: "$sortArray", region: "null", operand: genStrNullishV},
		{family: "sortArray", label: "array error", atom: "$sortArray", region: "non-array error", operand: genNonArrayV},
		// reduce ($reduce): null-propagating array-fold — array → byteExact fold result, nullish → null, non-array
		// → eval error. The initialValue / in are held at the never-erroring rebuild fold (genReduceRegionSpec) so
		// $a's kind alone drives the outcome; the full fold-logic space is the agreement run.
		{family: "reduce", label: "array success", atom: "$reduce", region: "array", operand: genArrayV},
		{family: "reduce", label: "array null", atom: "$reduce", region: "null", operand: genStrNullishV},
		{family: "reduce", label: "array error", atom: "$reduce", region: "non-array error", operand: genNonArrayV},
		// zip ($zip): the parallel-array transpose collapsed to a single input (inputs: [$a]) — array → byteExact
		// transpose, nullish → null, non-array → eval error. The multi-input/length/defaults space is the agreement
		// run; the single input $a alone is the characterized Domain.
		{family: "zip", label: "array success", atom: "$zip", region: "array", operand: genArrayV},
		{family: "zip", label: "array null", atom: "$zip", region: "null", operand: genStrNullishV},
		{family: "zip", label: "array error", atom: "$zip", region: "non-array error", operand: genNonArrayV},
		// dateExtract (the UTC component extractors, $year/…): the ts shape with isDateCoercible — a date-coercible
		// operand (Datetime/Timestamp/ObjectID) → byteExact component, nullish → null, a non-date non-nullish → the
		// 16006 coercion error. The timezone arg is held at the bare-operand UTC default (the agreement run covers it).
		{family: "dateExtract", label: "date success", atom: "$year", region: "date", operand: genDateCoercibleV},
		{family: "dateExtract", label: "date null", atom: "$year", region: "null", operand: genStrNullishV},
		{family: "dateExtract", label: "date error", atom: "$year", region: "non-date error", operand: genNonDateV},
		// dateValue ($dateToParts + the date arithmetic): the same isDateCoercible shape. The date operand $a drives
		// the outcome with every other arg held valid (genDateValueRegionSpec). The success source is bounded to the
		// non-overflowing date window (genDateValueDateV) — date arithmetic overflows on extreme dates (a filed
		// moncko bug); null/error reuse dateExtract's sources (they short-circuit before any arithmetic).
		{family: "dateValue", label: "date success", atom: "$dateToParts", region: "date", operand: genDateValueDateV},
		{family: "dateValue", label: "date null", atom: "$dateToParts", region: "null", operand: genStrNullishV},
		{family: "dateValue", label: "date error", atom: "$dateToParts", region: "non-date error", operand: genNonDateV},
		// dateToString: the same isDateCoercible shape, REUSING the dateExtract full-range sources (this test asserts
		// only ⊆ Domain; the held non-year format's byteExact-safety on the full range is conformance-verified — it
		// extracts only in-range components, no %Y pad / no arithmetic). onNull/timezone omitted so $a drives.
		{family: "dateToString", label: "date success", atom: "$dateToString", region: "date", operand: genDateCoercibleV},
		{family: "dateToString", label: "date null", atom: "$dateToString", region: "null", operand: genStrNullishV},
		{family: "dateToString", label: "date error", atom: "$dateToString", region: "non-date error", operand: genNonDateV},
		// dateFromParts: the part-document constructor collapsed to the single 'year' proxy part (others defaulted),
		// a VALUE-LEVEL split — a validYear (integer in [1,9999]) → byteExact Date, nullish → null, an invalidYear
		// (non-integral / out-of-range) → 40515/40523. The multi-part / iso / tz space is the agreement run.
		{family: "dateFromParts", label: "date success", atom: "$dateFromParts", region: "date", operand: genValidYearV},
		{family: "dateFromParts", label: "date null", atom: "$dateFromParts", region: "null", operand: genStrNullishV},
		{family: "dateFromParts", label: "date error", atom: "$dateFromParts", region: "invalid-year error", operand: genInvalidYearV},
		// substr ($substrBytes/$substr/$substrCP): the COERCING value-level cover — a string-coercible operand
		// (string/number/nullish/in-range-year Date, since nullish → "" and a Date → the UTC ISO string are
		// SUCCESSes — NO null region) → byteExact substring, a non-coercible non-date operand → 16007. A Timestamp
		// (loud-115) and an out-of-range-year Date (18537) are excluded — in neither region.
		{family: "string", label: "string-coercible", atom: "$substrBytes", region: "string-coercible", operand: genStringCoercibleV},
		{family: "string", label: "non-coercible error", atom: "$substrBytes", region: "non-coercible error", operand: genNonStringCoercibleV},
		// string-case ($toLower/$toUpper/$strcasecmp): the SAME coerceToString cover as $substr*, but the success
		// source draws the full coercible set (incl. double/decimal — proven byteExact by the prior lumped corpus,
		// unlike $substr*'s conservatively int-only source). nullish folds into success (→ ""), so no null region.
		{family: "stringCase", label: "string-coercible", atom: "$toLower", region: "string-coercible", operand: genStringCaseCoercibleV},
		{family: "stringCase", label: "non-coercible error", atom: "$toLower", region: "non-coercible error", operand: genNonStringCoercibleV},
		// $setField/$unsetField: the isObject 3-region cover (the object-family closures) — an object input →
		// byteExact set/remove, a nullish input → null, a non-object input → 4161105. ($getField's "any type" run
		// is a vacuous total region — non-object → missing, never errors — so it carries no generator⊆Domain entry,
		// like $type/hashed.)
		{family: "getSetField", label: "setField object", atom: "$setField", region: "object", operand: genObjectV},
		{family: "getSetField", label: "setField null", atom: "$setField", region: "null", operand: genStrNullishV},
		{family: "getSetField", label: "setField error", atom: "$setField", region: "non-object error", operand: genNonObjectV},
		// object operators: the document-input ops disagree on nullish — $mergeObjects folds nullish into success
		// (a lone nullish → {}), $objectToArray returns null. Success is the value-level isObject (compared
		// logicalOrdered). $arrayToObject's success is the value-level validPairArray (mirrors arrayToObjectPair).
		{family: "object", label: "merge obj-or-nullish", atom: "$mergeObjects", region: "object-or-nullish", operand: genObjectOrNullishV},
		{family: "object", label: "merge error", atom: "$mergeObjects", region: "non-object error", operand: genNonObjectV},
		{family: "object", label: "o2a object", atom: "$objectToArray", region: "object", operand: genObjectV},
		{family: "object", label: "o2a null", atom: "$objectToArray", region: "null", operand: genStrNullishV},
		{family: "object", label: "o2a error", atom: "$objectToArray", region: "non-object error", operand: genNonObjectV},
		{family: "arrayToObject", label: "valid pairs", atom: "$arrayToObject", region: "valid-pairs", operand: genValidPairArrayV},
		{family: "arrayToObject", label: "a2o null", atom: "$arrayToObject", region: "null", operand: genStrNullishV},
		{family: "arrayToObject", label: "a2o error", atom: "$arrayToObject", region: "invalid error", operand: genArrayToObjectErrV},
	}
}

// regionForRun resolves a run's spine Region from the family registry (the partition for its representative atom,
// by region name). Panics on a run that names no declared region — a wiring error.
func regionForRun(family, atom, region string) surface.Region {
	for _, fam := range regionFamilies() {
		if fam.name != family {
			continue
		}
		for _, r := range fam.parts[atom].Regions {
			if r.Name == region {
				return r
			}
		}
	}
	panic("conformance: run names no declared region: " + family + "/" + atom + "/" + region)
}

// honestyCase is one region run's contribution to the generator⊆Domain proof: its region and a generator of the
// argument tuple the run feeds the atom — value-level runs supply the full tuple, single-operand runs one operand
// wrapped as a 1-tuple (regionPred checks every element, so one representative confirms the source).
type honestyCase struct {
	label  string
	region surface.Region
	inputs func(*rapid.T) []value.Value
}

func honestyCases() []honestyCase {
	var cs []honestyCase
	for _, v := range valueLevelRuns() {
		cs = append(cs, honestyCase{v.family + "/" + v.label, regionForRun(v.family, v.atom, v.region), v.tupleGen})
	}
	for _, k := range singleOperandRuns() {
		op := k.operand
		cs = append(cs, honestyCase{
			label:  k.family + "/" + k.label,
			region: regionForRun(k.family, k.atom, k.region),
			inputs: func(t *rapid.T) []value.Value { return []value.Value{op(t)} },
		})
	}
	return cs
}

// TestRegionRunGeneratorsHonest enforces §3.1 honesty as a TEST rather than a convention (docs/design/domain-
// algebra.md §5): every argument tuple a region run GENERATES must satisfy that region's Domain predicate
// (regionPred). A generator that drifts from its region's claim — a "valid" $range run emitting a step-0 tuple,
// a math "int/long/double" run emitting a decimal, a ts "timestamp" run emitting a string — fails here. Because
// the differential derives the SAME source this asserts over (regionFieldDoc for single-operand runs,
// rangeArgsSpec for value-level tuple runs), the generator's input and the region's Domain claim cannot diverge —
// the teeth every region run otherwise lacks (convention-linked).
func TestRegionRunGeneratorsHonest(t *testing.T) {
	for _, c := range honestyCases() {
		pred := regionPred(c.region)
		t.Run(c.label, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				in := c.inputs(t)
				if !pred(in) {
					t.Fatalf("%s: generated input %v is NOT in region %q's Domain — the generator drifted from its §3.1 claim",
						c.label, in, c.region.Name)
				}
			})
		})
	}
}

// TestRegionRunSourcesTiedToSpine pins both honesty registries to the spine so they cannot drift: every entry
// keys a real region run (regionRuns) and names a region whose Domain has a NON-VACUOUS form for the honesty
// check — valueLevelRuns → ClassifierToken (a multi-arg tuple's validity is always value-level); singleOperandRuns
// → KindSet or ClassifierToken, but NOT Wildcard (a Wildcard claims the whole space, so generator⊆Domain would be
// vacuous — those families are correctly not registered). A typo'd family/label/region fails here too.
func TestRegionRunSourcesTiedToSpine(t *testing.T) {
	runs := map[[2]string]bool{}
	for r := range regionRuns() {
		runs[[2]string{r.family, r.run.label}] = true
	}
	realRun := func(family, label string) {
		if !runs[[2]string{family, label}] {
			t.Errorf("%s/%s is not a declared region run", family, label)
		}
	}
	for _, v := range valueLevelRuns() {
		realRun(v.family, v.label)
		if _, ok := regionForRun(v.family, v.atom, v.region).Domain.(surface.ClassifierToken); !ok {
			t.Errorf("value-level run %s/%s region %q: want ClassifierToken Domain", v.family, v.label, v.region)
		}
	}
	for _, k := range singleOperandRuns() {
		realRun(k.family, k.label)
		if _, ok := regionForRun(k.family, k.atom, k.region).Domain.(surface.Wildcard); ok {
			t.Errorf("single-operand run %s/%s region %q: Wildcard Domain → vacuous honesty", k.family, k.label, k.region)
		}
	}
}
