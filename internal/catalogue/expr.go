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
		exprAtom("$meta",
			metaParseError("project non-string argument", surface.EvidenceCaseMetaNonString),
			metaParseError("project unknown name", surface.EvidenceCaseMetaUnknownName),
			metaParseError("project score feature flag", surface.EvidenceCaseMetaScoreFeatureFlag),
			metaParseError("project scoreDetails feature flag", surface.EvidenceCaseMetaScoreDetailsFeatureFlag),
		),
	}

	for _, op := range dateExtractExprNames {
		decls = append(decls, exprAtom(op, DateExtractPartitions()[op].Rows(surface.Atom{Name: op})...))
	}

	for _, name := range mathAtomOrder {
		// $pow/$log/$atan2 are fixed-arity-2; a wrong count is a 16020 parse-error row alongside their region
		// partition (region-outcome-split: the structural axis). Other math atoms pass through unchanged.
		decls = append(decls, exprAtom(name, exprRowsWithArity(name, ExprPartitions()[name].Rows(surface.Atom{Name: name}))...))
	}

	for _, name := range arithAtomOrder {
		decls = append(decls, exprAtom(name, ArithPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range typeOpAtoms {
		decls = append(decls, exprAtom(name, TypeOpPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range binarySizeAtoms {
		decls = append(decls, exprAtom(name, BinarySizePartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range bsonSizeAtoms {
		decls = append(decls, exprAtom(name, BsonSizePartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range bitwiseAtoms {
		// $bitNot is fixed-arity-1; a wrong count is a 16020 parse-error row (the variadic $bitAnd/$bitOr/$bitXor
		// have no fixed arity, so pass through unchanged).
		decls = append(decls, exprAtom(name, exprRowsWithArity(name, BitwisePartitions()[name].Rows(surface.Atom{Name: name}))...))
	}

	for _, name := range arrayOpAtoms {
		decls = append(decls, exprAtom(name, ArrayOpPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range stringConcatAtoms {
		decls = append(decls, exprAtom(name, StringConcatPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range stringCaseAtoms {
		decls = append(decls, exprAtom(name, StringCasePartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range reduceAtoms {
		decls = append(decls, exprAtom(name, ReducePartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range mapFilterAtoms {
		decls = append(decls, exprAtom(name, MapFilterPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range rangeAtoms {
		// $range is ranged-arity [2,3]; a wrong count is a 28667 parse-error row alongside its valid/invalid
		// value-level regions (region-outcome-split: the structural axis).
		decls = append(decls, exprAtom(name, exprRowsWithArity(name, RangePartitions()[name].Rows(surface.Atom{Name: name}))...))
	}

	for _, name := range sortArrayAtoms {
		decls = append(decls, exprAtom(name, SortArrayPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range zipAtoms {
		decls = append(decls, exprAtom(name, ZipPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range setOpAtoms {
		decls = append(decls, exprAtom(name, SetOpPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range roundTruncAtoms {
		// $round/$trunc are ranged-arity [1,2]; a 3+-arg form is a 28667 parse-error row alongside the "numeric"
		// operand-kind region (region-outcome-split: the structural axis).
		decls = append(decls, exprAtom(name, exprRowsWithArity(name, RoundTruncPartitions()[name].Rows(surface.Atom{Name: name}))...))
	}
	for _, name := range stringByteExactAtoms {
		decls = append(decls, exprAtom(name, StringByteExactPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range stringNullPropAtoms {
		decls = append(decls, exprAtom(name, StringNullPropPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range regexAtoms {
		decls = append(decls, exprAtom(name, RegexPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range getSetFieldAtoms {
		decls = append(decls, exprAtom(name, GetSetFieldPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range arrayLogicalAtoms {
		decls = append(decls, exprAtom(name, ArrayLogicalPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range objectAtoms {
		decls = append(decls, exprAtom(name, ObjectPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range arrayToObjectAtoms {
		decls = append(decls, exprAtom(name, ArrayToObjectPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range dateValueAtoms {
		decls = append(decls, exprAtom(name, DateValuePartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range dateFromPartsAtoms {
		decls = append(decls, exprAtom(name, DateFromPartsPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range dateToStringAtoms {
		decls = append(decls, exprAtom(name, DateToStringPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range tsAtoms {
		decls = append(decls, exprAtom(name, TsPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range hashedAtoms {
		decls = append(decls, exprAtom(name, HashedPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range convertAtoms {
		decls = append(decls, exprAtom(name, ConvertPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range convertUUIDAtoms {
		decls = append(decls, exprAtom(name, ConvertUUIDPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range comparisonBooleanAtoms {
		decls = append(decls, exprAtom(name, ComparisonBooleanPartitions()[name].Rows(surface.Atom{Name: name})...))
	}
	for _, name := range exprTreeAtoms {
		decls = append(decls, exprAtom(name, surface.Row(surface.EvidenceExprTree, surface.Atom{Name: name}, "expression tree")))
	}
	decls = append(decls, exprAtom("$rand", surface.Row(surface.EvidenceExprRand, surface.Atom{Name: "$rand"}, "argument")))

	for _, name := range accumExprAtoms {
		decls = append(decls, exprAtom(name, AccumExprPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range accumNExprAtoms {
		decls = append(decls, exprAtom(name, AccumNExprPartitions()[name].Rows(surface.Atom{Name: name})...))
	}

	for _, name := range unimplementedExprNames {
		op := "$" + name
		decls = append(decls, exprAtom(op, unimplementedGuarantees(op)...))
	}
	return decls
}

var decimalKinds = []surface.OperandKind{surface.OperandDecimal}

// intLongDoubleKinds are the three non-decimal numeric kinds — a math success region's HONEST claim once the
// null and error outcomes are split into their own regions (docs/design/surface.md §3.1: Kinds are exactly
// the inputs on which the strength holds).
var intLongDoubleKinds = []surface.OperandKind{surface.OperandInt, surface.OperandLong, surface.OperandDouble}

// nullishKinds / nonNumericKinds are the input sets of the per-outcome "null" and "non-numeric error" regions
// a §3.1-honest math partition splits off its success region: a null/missing operand yields a null result
// (byte-exact parity), a non-numeric operand raises an eval-time error (compared by error code).
var nullishKinds = []surface.OperandKind{surface.OperandNullish}
var nonNumericKinds = []surface.OperandKind{surface.OperandOther}

func exprParityRegion(name string, kinds []surface.OperandKind, cmp surface.Compare) surface.Region {
	return surface.Region{Name: name, Domain: surface.KindSet(kinds), Runner: surface.EvidenceExprParity, Compare: cmp, Placement: surface.PlacementEvalTime}
}

// nullResultRegion is the per-outcome "null" region (docs/design/surface.md §3.1): on a null/missing operand
// the atom returns null, compared byte-exact (both backends produce the same null) — an exprParity region over
// the nullish kind, split out of the success region so the success region claims only the kinds it succeeds on.
func nullResultRegion() surface.Region {
	return exprParityRegion("null", nullishKinds, surface.CompareByteExact)
}

// exprEvalErrorRegion is the per-outcome error region (docs/design/surface.md §3.1): on the claimed kinds the
// atom raises an eval-time error and both backends are compared by error code. Strength-distinct from a parity
// region (errorCode is not a parity compare), so it must be kind-disjoint from the success regions — which is
// exactly the §3.1-honest shape Partition.Consistent enforces.
func exprEvalErrorRegion(name string, kinds []surface.OperandKind) surface.Region {
	return surface.Region{Name: name, Domain: surface.KindSet(kinds), Runner: surface.EvidenceExprEvalError,
		Compare: surface.CompareErrorCode, Placement: surface.PlacementEvalTime}
}

// exprClassifierParityRegion / exprClassifierErrorRegion build a VALUE-LEVEL (ClassifierToken) success / error
// region — the §3.1-honest form when a success holds on a specific BSON type WITHIN OperandOther (a Timestamp,
// a string, a date) that operandKind cannot single out. The token names a closure bound test-side
// (conformance classifierPred); the success/error split is disjoint by construction (error = ¬success ∧ ¬nullish).
func exprClassifierParityRegion(name, token string, cmp surface.Compare) surface.Region {
	return surface.Region{Name: name, Domain: surface.ClassifierToken(token), Runner: surface.EvidenceExprParity,
		Compare: cmp, Placement: surface.PlacementEvalTime}
}

func exprClassifierErrorRegion(name, token string) surface.Region {
	return surface.Region{Name: name, Domain: surface.ClassifierToken(token), Runner: surface.EvidenceExprEvalError,
		Compare: surface.CompareErrorCode, Placement: surface.PlacementEvalTime}
}

// exactMathPartition is the input-space partition for the exact unary math operators ($abs/$ceil/$floor/
// $sqrt), a §3.1-honest per-outcome cover: logical-exact on int/long/double (the result may be int or double),
// byte-exact on decimal, a null result on null/missing, and an eval-time error on a non-numeric operand. Each
// region's Kinds are exactly the inputs on which its strength holds (docs/design/surface.md §3.1).
func exactMathPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long/double", intLongDoubleKinds, surface.CompareLogicalOrdered),
		exprParityRegion("decimal", decimalKinds, surface.CompareByteExact),
		nullResultRegion(),
		exprEvalErrorRegion("non-numeric error", nonNumericKinds),
	}}
}

// transcendentalPartition is the partition for the transcendental unary math operators ($exp/$ln/$log10/
// $log/$pow) and trig: bounded-approx (libm low-bit divergence) on int/long/double; decimal stays fail-loud
// because ericlagergren is 1 ULP off mongod's Intel-BID (docs/issues/decimal-math-ops.md); a null result on
// null/missing; an eval-time error on a non-numeric operand (the §3.1 per-outcome split, same as exact).
func transcendentalPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long/double", intLongDoubleKinds, surface.CompareBoundedDoubleApprox),
		{Name: "decimal", Domain: surface.KindSet(decimalKinds), Runner: surface.EvidenceFailLoud,
			Compare: surface.CompareOracleOKMonckoUnsupported, Placement: surface.PlacementEvalTime,
			Issue: "docs/issues/decimal-math-ops.md"},
		nullResultRegion(),
		exprEvalErrorRegion("non-numeric error", nonNumericKinds),
	}}
}

// The unary math atoms, grouped by partition shape and kept in catalogue declaration order.
var exactMathAtoms = []string{"$abs", "$ceil", "$floor", "$sqrt"}
var transcendentalAtoms = []string{"$exp", "$ln", "$log10", "$log", "$pow"}
var trigAtoms = []string{
	"$sin", "$cos", "$tan", "$asin", "$acos", "$atanh", "$acosh", "$atan",
	"$sinh", "$cosh", "$tanh", "$asinh", "$atan2", "$degreesToRadians", "$radiansToDegrees",
}

var mathAtomOrder = append(append(append([]string{}, exactMathAtoms...), transcendentalAtoms...), trigAtoms...)

// ExprPartitions maps each math expression atom to its input-space partition — the single spine source from
// which exprDecls derives the math guarantee rows and which internal/conformance reads to drive the per-region
// differential and the partition meta-tests (docs/design/surface.md §3.1, §11.5). Trig shares the
// transcendental partition (libm-approx on int/long/double, decimal fail-loud).
func ExprPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(mathAtomOrder))
	for _, n := range exactMathAtoms {
		m[n] = exactMathPartition()
	}
	for _, n := range transcendentalAtoms {
		m[n] = transcendentalPartition()
	}
	for _, n := range trigAtoms {
		m[n] = transcendentalPartition()
	}
	return m
}

// arithStrictAtoms are the arithmetic operators that REJECT a Date operand ($multiply/$divide/$mod →
// TypeMismatch). Their §3.1-honest per-outcome cover (arithStrictPartition) is characterized single-operand
// (`$a op <identity>`, identity 1 for $multiply/$divide, a non-zero constant for $mod): a byteExact numeric $a →
// byteExact, a nullish $a → null, any other kind (string/bool/array/DATE) → an eval error. The multi-operand
// promotion space (double⊕decimal, zero divisors) and the non-finite-double edge are the agreement runs.
var arithStrictAtoms = []string{"$multiply", "$divide", "$mod"}

// arithStrictPartition: byteExact-numeric success | null | non-numeric error ({other}, which INCLUDES Date —
// these ops reject it). The success is a ClassifierToken `arithByteNumeric` (int/long/decimal or a FINITE double:
// a non-finite double yields a non-contractual NaN through $mod, so it is agreement-only — the value-level edge
// a plain KindSet would §3.1-DISHONESTLY over-claim; decimal NaN/±Inf encode canonically and stay byteExact).
func arithStrictPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("numeric", "arithByteNumeric", surface.CompareByteExact),
		nullResultRegion(),
		exprEvalErrorRegion("non-numeric error", nonNumericKinds),
	}}
}

// arithDateAtoms are the arithmetic operators that ACCEPT a Date operand ($add/$subtract → date±ms→date,
// Date−Date→ms). Their cover (arithDatePartition) moves Date INTO success: single-operand `$a±0` makes a numeric
// $a itself (byteExact) and a Date $a `date±0=date` (byteExact). So success is value-level (numeric ∨ date — a
// ClassifierToken, since a Date is OperandOther, indistinguishable by kind from a string), and the error region
// claims only the non-numeric NON-date others (string/bool/array). The multi-operand date space (two dates,
// number−date, overflow) is the agreement run.
var arithDateAtoms = []string{"$add", "$subtract"}

func arithDatePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("numeric-or-date", "arithByteNumericOrDate", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-numeric error", "arithNonNumericNonDate"),
	}}
}

// arithAtomOrder keeps the five arithmetic atoms in catalogue declaration order across the two partition shapes.
var arithAtomOrder = []string{"$add", "$subtract", "$multiply", "$divide", "$mod"}

// ArithPartitions maps each arithmetic atom to its per-outcome partition — $multiply/$divide/$mod reject Date
// (arithStrictPartition), $add/$subtract accept it (arithDatePartition); the spine source exprDecls derives the
// arithmetic rows from and internal/conformance reads to drive TestDiffRegions and the partition meta-tests
// (docs/design/surface.md §3.1, §11.5). The multi-operand promotion / zero-divisor / date space is the agreement
// runs (TestDiffArithmeticRapid + TestDiffArithDecimalAgreement), regions ⊥ agreement (domain-algebra.md §6).
func ArithPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(arithAtomOrder))
	for _, n := range arithStrictAtoms {
		m[n] = arithStrictPartition()
	}
	for _, n := range arithDateAtoms {
		m[n] = arithDatePartition()
	}
	return m
}

// anyTypeKinds is the full operand-kind set — the type-inspection operators ($type/$isArray/$isNumber) are
// byte-exact over an operand of ANY BSON type (the success result is a fixed type-name string or a bool, and a
// missing operand yields a defined result), so the single byteExact region's success claim spans every kind.
// ($binarySize/$bsonSize are NOT here — they REJECT the kinds they cannot size, so they carry honest
// success/null/error covers of their own; see binarySizePartition / bsonSizePartition.)
var anyTypeKinds = []surface.OperandKind{
	surface.OperandInt, surface.OperandLong, surface.OperandDouble,
	surface.OperandDecimal, surface.OperandNullish, surface.OperandOther,
}

// typeOpAtoms are the type-inspection operators — each a single full-kind byteExact region (genuinely total:
// they classify an operand of any type without rejecting), kept in catalogue declaration order.
var typeOpAtoms = []string{"$type", "$isArray", "$isNumber"}

// typeOpPartition is the input-space partition for the type-inspection operators: one full-kind ("any type")
// byteExact region (docs/design/surface.md §3.1) — the step-1 single-region shape for an operator that is
// byte-exact-total over its whole input domain.
func typeOpPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("any type", anyTypeKinds, surface.CompareByteExact),
	}}
}

// TypeOpPartitions maps each type-inspection atom to its input-space partition — the spine source from which
// exprDecls derives the rows and which internal/conformance reads to drive the per-region differential
// (TestDiffRegions) and the partition meta-tests (docs/design/surface.md §3.1, §11.5).
func TypeOpPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(typeOpAtoms))
	for _, n := range typeOpAtoms {
		m[n] = typeOpPartition()
	}
	return m
}

// accumExprAtoms are the VARIADIC accumulators mongod also exposes as aggregation expressions
// (ExpressionFromAccumulator, expression.h): $sum/$avg/$min/$max/$stdDevPop/$stdDevSamp. The expression form folds
// the shared internal/accumulator kernel over the elements of a single array operand, a single scalar operand, or
// the argument list (the $group form's process/getValue, reused). The {n, input} accumulators $minN/$maxN/$firstN/
// $lastN are bound separately (accumNExprAtoms, ExpressionFromAccumulatorN); only $median/$percentile (t-digest)
// remain loud-unimplemented as expressions.
var accumExprAtoms = []string{"$sum", "$avg", "$min", "$max", "$stdDevPop", "$stdDevSamp"}

// accumExprPartition is the input-space partition for an accumulator expression — a single byteExact "any value"
// total region (the genuinely-total single-region shape, like $type/$getField). Derisked from internal/expr/
// accumulator_expr.go + internal/accumulator: the kernel SKIPS non-numeric/nullish input (never errors) and
// getValue returns a number or null, so for ANY operand the expression yields a byteExact-comparable success (a
// number, or null when there is no numeric datum), NEVER an error and with NO distinct null-propagation outcome —
// null folds into success (the regex precedent). $min/$max return the operand value verbatim (byteExact, not a
// server-reconstructed document). The multi-argument / arg-shape space is a regions-⊥-agreement run
// (TestDiffAccumExprAgreement).
func accumExprPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("any value", anyTypeKinds, surface.CompareByteExact),
	}}
}

// AccumExprPartitions maps each accumulator-expression atom to its single total partition — the spine source
// exprDecls derives rows from and internal/conformance reads to drive TestDiffRegions (docs/design/surface.md §3.1).
func AccumExprPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(accumExprAtoms))
	for _, n := range accumExprAtoms {
		m[n] = accumExprPartition()
	}
	return m
}

// accumNExprAtoms are the {n, input} accumulators mongod exposes as ExpressionFromAccumulatorN: $minN/$maxN
// (the n smallest/largest) and $firstN/$lastN (the first/last n in input order). The expression form requires
// 'input' to evaluate to an ARRAY (5788200 otherwise) and 'n' to a positive integer; it folds the shared
// internal/accumulator N-kernel over the array elements.
var accumNExprAtoms = []string{"$minN", "$maxN", "$firstN", "$lastN"}

// accumNExprPartition is the §3.1-honest per-outcome cover for an N-accumulator expression — derisked from
// internal/expr/accumulator_expr.go accumNExpr.Eval: with 'n' held valid, an ARRAY 'input' yields the selected
// array (logicalOrdered — a value-tie's kept instance and its position are non-contractual, so the $group/
// $setWindowFields N-differential and this one compare value-and-order, not bytes), while a NON-array 'input'
// (a number/string/document/bool — AND a nullish, which is NOT a null outcome here) raises 5788200. So it is a
// value-level isArray two-region cover (no null region). The 'n' validation space (5787902/5787903/5787908) and
// the {n, input} spec-shape errors are a regions-⊥-agreement run (TestDiffAccumNExprAgreement).
func accumNExprPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("array", "isArray", surface.CompareLogicalOrdered),
		exprClassifierErrorRegion("non-array error", "nonArrayStrict"),
	}}
}

// AccumNExprPartitions maps each N-accumulator-expression atom to its per-outcome partition (§3.1).
func AccumNExprPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(accumNExprAtoms))
	for _, n := range accumNExprAtoms {
		m[n] = accumNExprPartition()
	}
	return m
}

// binarySizeAtoms is $binarySize — a §3.1-honest per-outcome cover (region-outcome-split): byteExact on a
// string OR BinData operand (an Int32 byte/data length), a null result on null/missing, and an eval-time error
// (51276) on any other non-nullish operand. Derisked from the prod impl (internal/expr/typeops.go binarySizeOf,
// mirroring mongod ExpressionBinarySize::evaluate). The success boundary (string ∨ BinData) is VALUE-LEVEL
// within OperandOther/OperandString — operandKind cannot single out a BinData — so it is a ClassifierToken
// (binarySizeable), not a KindSet.
var binarySizeAtoms = []string{"$binarySize"}

func binarySizePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("binary-sizeable", "binarySizeable", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-sizeable error", "binarySizeError"),
	}}
}

// BinarySizePartitions maps $binarySize to its §3.1-honest per-outcome partition (binary-sizeable / null /
// non-sizeable error; §3.1, §11.5).
func BinarySizePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(binarySizeAtoms))
	for _, n := range binarySizeAtoms {
		m[n] = binarySizePartition()
	}
	return m
}

// bsonSizeAtoms is $bsonSize — a §3.1-honest per-outcome cover (region-outcome-split): byteExact on a document
// operand (an Int32 serialized-BSON size), a null result on null/missing, and an eval-time error (31393) on any
// other non-nullish operand (incl. an array, which is NOT a document). Derisked from the prod impl
// (internal/expr/typeops.go bsonSizeOf, mirroring mongod ExpressionBsonSize::evaluate). The success boundary (a
// *Document within OperandOther — an array/string/BinData are all "other" too) is VALUE-LEVEL, so it is a
// ClassifierToken (bsonSizeable), not a KindSet. byteExact is sound for a read-through document: mongod's
// $bsonSize is arg.getDocument().toBson().objsize(), and toBson re-appends each field's ORIGINAL element bytes
// verbatim (Document::toBson), so the size equals the bytes moncko serialized and inserted — agreeing even where
// a byte-compare of a payload (a NaN double / a Decimal128 NaN) would diverge, since those are fixed-width.
var bsonSizeAtoms = []string{"$bsonSize"}

func bsonSizePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("bson-sizeable", "bsonSizeable", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-document error", "bsonSizeError"),
	}}
}

// BsonSizePartitions maps $bsonSize to its §3.1-honest per-outcome partition (bson-sizeable / null /
// non-document error; §3.1, §11.5).
func BsonSizePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(bsonSizeAtoms))
	for _, n := range bsonSizeAtoms {
		m[n] = bsonSizePartition()
	}
	return m
}

// bitwiseAtoms are the integer bitwise operators, each a §3.1-honest per-outcome cover (region-outcome-split):
// byteExact on int/long (the only operable kinds — the result is a byte-exact int or long), a null result on
// null/missing, and an eval-time error on a non-int/long operand — a double rejects (TypeMismatch 14), and a
// non-numeric rejects (TypeMismatch 14 for the variadic ops; 28765 for $bitNot's numeric() check). Decimal is
// deliberately unclaimed (the differential corpus emits none); $bitNot's arity error is the structural axis
// (a later exprParseError row), not a region.
var bitwiseAtoms = []string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}

// intLongKinds are the two integer kinds — a bitwise success region's honest claim (the only kinds a bitwise
// op operates on; double/decimal/non-numeric all error, nullish yields null).
var intLongKinds = []surface.OperandKind{surface.OperandInt, surface.OperandLong}

// bitwiseNonIntegerKinds are the kinds a bitwise op rejects with an eval-time error — a double (numeric but
// non-integer) or a non-numeric "other". Decimal is excluded (the corpus emits none). The error region asserts
// error-code parity (bothFail), not a fixed code, so it spans both the variadic ops' uniform TypeMismatch and
// $bitNot's split 14/28765 (the code is data-dependent on op+kind; both backends agree per input).
var bitwiseNonIntegerKinds = []surface.OperandKind{surface.OperandDouble, surface.OperandOther}

// bitwisePartition is the §3.1-honest input-space partition for the bitwise operators: byteExact on int/long,
// a null result on null/missing, an eval-time error on a non-int/long operand.
func bitwisePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long", intLongKinds, surface.CompareByteExact),
		nullResultRegion(),
		exprEvalErrorRegion("non-integer error", bitwiseNonIntegerKinds),
	}}
}

// BitwisePartitions maps each bitwise atom to its input-space partition — the spine source from which
// exprDecls derives the rows and which internal/conformance reads to drive TestDiffRegions and the
// partition meta-tests (docs/design/surface.md §3.1, §11.5).
func BitwisePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(bitwiseAtoms))
	for _, n := range bitwiseAtoms {
		m[n] = bitwisePartition()
	}
	return m
}

// arrayOpAtoms are the array-input operators with a byteExact result: $reverseArray (reversed array),
// $slice (sub-array), $indexOfArray (the int index or -1) — each a §3.1-honest per-outcome cover
// (arrayOpPartition). Derisked from the prod impl (internal/expr/array.go): a string-strict-shaped split — an
// array INPUT produces the byteExact result, a nullish input short-circuits to null, a non-array non-nullish
// input rejects (per-op code 34435/28724/40090). The positional index/count/search args are held at valid
// constants in the region runs; their error space is a regions-⊥-agreement run (domain-algebra.md §6).
var arrayOpAtoms = []string{"$reverseArray", "$slice", "$indexOfArray"}

// arrayOpPartition is the per-outcome cover for the array-input operators: byteExact on an array operand (an
// array is within OperandOther — like a string — so the success/error boundary is value-level, a ClassifierToken
// isArray / nonArray, not a KindSet), a null result on a nullish operand, and an eval error (34435/28724/40090)
// on a non-array non-nullish operand. The three regions are disjoint by construction.
func arrayOpPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("array", "isArray", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-array error", "nonArray"),
	}}
}

// ArrayOpPartitions maps each byteExact array atom to its input-space partition — the spine source from which
// exprDecls derives the rows and which internal/conformance reads to drive TestDiffRegions and the
// partition meta-tests (docs/design/surface.md §3.1, §11.5).
func ArrayOpPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(arrayOpAtoms))
	for _, n := range arrayOpAtoms {
		m[n] = arrayOpPartition()
	}
	return m
}

// stringConcatAtoms are the string-REQUIRED operators ($concat/$strLenBytes/$strLenCP) — §3.1-honest per-outcome
// covers with a VALUE-LEVEL string success (a string vs a bool/array is within OperandOther, so a ClassifierToken
// isString, not a KindSet). They DIFFER on nullish: $concat returns null (left-to-right short-circuit), $strLen
// ERRORS (34473/34471) — so they carry DIFFERENT partitions (stringNullPropPartition vs strLenPartition).
var stringConcatAtoms = []string{"$concat", "$strLenBytes", "$strLenCP"}

// stringNullPropPartition is the per-outcome cover shared by the null-PROPAGATING string-strict operators —
// $concat AND the byteExact cluster $split/$trim/$ltrim/$rtrim/$replaceOne/$replaceAll/$indexOfBytes/$indexOfCP:
// byteExact on a string operand (each op's success result — a string, an array, an int — is byte-identical), a
// null result on a nullish operand (the input short-circuits to null), and an eval error on a non-string
// non-nullish operand (a per-op code — 16702/40085/50699/40091/51746/… — code-parity is checked dynamically, not
// declared). The three regions are disjoint by construction (isString | nullish | ¬string∧¬nullish). Each op's
// ORTHOGONAL positional / arg-shape space (a non-string separator/token/find, an out-of-range index, a missing
// arg) is an agreement run (regions ⊥ agreement, domain-algebra.md §6), not a region — the input operand alone is
// the characterized Domain, the other args held at valid constants.
func stringNullPropPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("string", "isString", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-string error", "concatNonString"),
	}}
}

// strLenPartition is $strLenBytes/$strLenCP's per-outcome cover: byteExact on a string operand (→ an int length),
// and an eval error (34473/34471) on ANY non-string operand — INCLUDING nullish ($strLen errors on null/missing,
// unlike $concat). So there is NO null region; the error region (strLenNonString = ¬isString) claims every
// non-string. Unary — no order-dependence, no agreement run.
func strLenPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("string", "isString", surface.CompareByteExact),
		exprClassifierErrorRegion("non-string error", "strLenNonString"),
	}}
}

// StringConcatPartitions maps each string-required atom to its per-outcome partition — $concat null-propagates
// (stringNullPropPartition), $strLen* error on nullish (strLenPartition) (docs/design/surface.md §3.1, §11.5).
func StringConcatPartitions() map[string]surface.Partition {
	return map[string]surface.Partition{
		"$concat":      stringNullPropPartition(),
		"$strLenBytes": strLenPartition(),
		"$strLenCP":    strLenPartition(),
	}
}

// stringCaseAtoms are the coercing string-case operators: $toLower/$toUpper (coerce a number/decimal to its
// string form, null/missing → "", then ASCII-fold case) and $strcasecmp (coerce both operands, compare →
// -1/0/1). All three COERCE their (first) operand via coerceToString — derisked from internal/expr/string.go
// caseExpr.Eval / strcasecmpExpr.Eval — so they share the §3.1-honest coerceStringPartition (string-coercible
// success / non-coercible 16007 error, NO null region), the same cover $substr* uses. The $strcasecmp
// second-operand / comparison-value space is a regions-⊥-agreement run (TestDiffStringCaseAgreement).
var stringCaseAtoms = []string{"$toLower", "$toUpper", "$strcasecmp"}

// StringCasePartitions maps each string-case atom to the shared coerceToString cover — the spine source from
// which exprDecls derives the rows and which internal/conformance reads to drive TestDiffRegions and the
// partition meta-tests (docs/design/surface.md §3.1, §11.5).
func StringCasePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(stringCaseAtoms))
	for _, n := range stringCaseAtoms {
		m[n] = coerceStringPartition()
	}
	return m
}

// dateExtractPartition is the per-outcome cover for the UTC date-component extractors — the ts shape with
// isDateCoercible. Derisked from the prod impl (internal/expr/date.go): a date-coercible operand (Datetime/
// Timestamp/ObjectID, all OperandOther → a value-level ClassifierToken, not a KindSet) → the byteExact component;
// a nullish operand short-circuits to null (before coercion); a non-date non-nullish operand (an int/double or a
// non-date "other") → the CodeConvertToDate (16006) coercion error. The three regions are disjoint by
// construction (isDateCoercible | nullish | ¬date∧¬nullish). The timezone argument is held at the bare-operand
// UTC default in the region runs; its arg-shape / parse-error space (40535/40539/40536) is a regions-⊥-agreement
// run (TestDiffDateExtractAgreement).
func dateExtractPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("date", "isDateCoercible", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-date error", "nonDateCoercible"),
	}}
}

// DateExtractPartitions maps each date-component extractor to its input-space partition — the spine source
// from which exprDecls derives the rows and which internal/conformance reads to drive TestDiffRegions
// and the partition meta-tests (docs/design/surface.md §3.1, §11.5).
func DateExtractPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(dateExtractExprNames))
	for _, n := range dateExtractExprNames {
		m[n] = dateExtractPartition()
	}
	return m
}

// reduceAtoms is the $reduce fold operator — an array-input operator with a byteExact (folded) result, a
// §3.1-honest per-outcome cover (arrayOpPartition). Derisked from the prod impl (internal/expr/mapfilter.go):
// an array INPUT → the byteExact fold result, a nullish input short-circuits to null (isNullish→Null, before
// initialValue/in are evaluated), a non-array non-nullish input rejects (CodeReduceInputNotArray). The
// initialValue / in (fold logic) are held at a never-erroring rebuild fold in the region runs so the INPUT
// operand alone drives the outcome; their full space (folds that error on a type clash, varied accumulators,
// constant inputs) is a regions-⊥-agreement run (TestDiffReduceAgreement).
var reduceAtoms = []string{"$reduce"}

// ReducePartitions maps $reduce to its honest per-outcome partition (arrayOpPartition: byteExact array / null /
// non-array error) — the spine source from which exprDecls derives the rows and which internal/conformance reads
// to drive TestDiffRegions and the partition meta-tests (docs/design/surface.md §3.1, §11.5).
func ReducePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(reduceAtoms))
	for _, n := range reduceAtoms {
		m[n] = arrayOpPartition()
	}
	return m
}

// mapFilterAtoms are the array-loop operators ($map transforms each element, $filter keeps the matching ones) —
// §3.1-honest per-outcome covers. Derisked from the prod impl (internal/expr/mapfilter.go): both NULL-PROPAGATE
// (an array input → the logicalOrdered result, a nullish input → null, a non-array → an argument error), so they
// share the arrayLogicalNullPropPartition (the logicalOrdered isArray / null / non-array shape). The element
// transform ('in'/'cond') and the arg-shape parse errors are a regions-⊥-agreement run (domain-algebra.md §6).
var mapFilterAtoms = []string{"$map", "$filter"}

// MapFilterPartitions maps each $map/$filter atom to the shared logicalOrdered array null-propagating partition
// (arrayLogicalNullPropPartition; §3.1, §11.5).
func MapFilterPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(mapFilterAtoms))
	for _, n := range mapFilterAtoms {
		m[n] = arrayLogicalNullPropPartition()
	}
	return m
}

// rangeAtoms is $range — an irreducibly VALUE-LEVEL atom (docs/design/domain-algebra.md §0,
// region-outcome-split): there is no clean success KIND. step=0 errors an all-int tuple; a non-integral or
// out-of-int32 double/long errors; a nullish or non-numeric arg errors (NOT a null result — derisked against
// the oracle: nullish → 34443/34445, not null); an over-large result errors (ExceededMemoryLimit). So its
// partition is two complementary VALUE-LEVEL ClassifierToken regions — "valid" (byteExact on the success
// tuples) and "invalid" (its negation, an eval-time error compared by code). The closures (rangeValid /
// rangeInvalid in internal/conformance) mirror rangeExpr.Eval (internal/expr/array.go); disjoint by
// construction, so the dynamic consistency/coverage proofs hold trivially while the value-level guarantee is
// DECLARED. The mixed / runtime-determined multi-operand space (field-path args of unknown runtime kind,
// over-large ±2e9) is covered by an agreement differential, not a region (regions ⊥ agreement, §6).
var rangeAtoms = []string{"$range"}

func rangePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		{Name: "valid", Domain: surface.ClassifierToken("rangeValid"),
			Runner: surface.EvidenceExprParity, Compare: surface.CompareByteExact, Placement: surface.PlacementEvalTime},
		{Name: "invalid", Domain: surface.ClassifierToken("rangeInvalid"),
			Runner: surface.EvidenceExprEvalError, Compare: surface.CompareErrorCode, Placement: surface.PlacementEvalTime},
	}}
}

// RangePartitions maps $range to its input-space partition (docs/design/surface.md §3.1, §11.5).
func RangePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(rangeAtoms))
	for _, n := range rangeAtoms {
		m[n] = rangePartition()
	}
	return m
}

// sortArrayAtoms ($sortArray) is an array-input operator with a byteExact (sorted) result — a §3.1-honest
// per-outcome cover (arrayOpPartition). Derisked from the prod impl (internal/expr/sortarray.go): an array
// INPUT → the byteExact sorted result, a nullish input short-circuits to null (isNullish→Null), a non-array
// non-nullish input rejects (CodeSortArrayInputNotArray). byteExact is sound because mongod's std::sort is a
// stable insertion sort for ≤16 elements, so for the small arrays the success source emits (genArrayV, ≤4
// elements) value-equal-but-byte-distinct entries (e.g. 1 vs NumberLong(1)) keep their input order on both
// backends. The sortBy spec (direction / by-field path / parse errors) is held at a valid constant in the
// region runs; its variation/error space is a regions-⊥-agreement run (TestDiffSortArrayAgreement).
var sortArrayAtoms = []string{"$sortArray"}

// zipAtoms ($zip) is the parallel-array transpose — a §3.1-honest per-outcome cover (arrayOpPartition). Derisked
// from the prod impl (internal/expr/zip.go): the region collapses $zip to a SINGLE input (inputs: [$a]), so $a's
// kind alone drives the outcome — an array INPUT → the byteExact transpose [[a0],[a1],…], a nullish input → null
// (the first nullish input short-circuits), a non-array non-nullish input → eval error (CodeZipInputNonArray,
// 34468). The genuinely $zip-specific machinery (multiple inputs, min/max length, useLongestLength, defaults, and
// the order-dependent null-vs-error precedence across the inputs list) is the orthogonal joint space → a
// regions-⊥-agreement run (TestDiffZipAgreement), not a region.
var zipAtoms = []string{"$zip"}

// SortArrayPartitions maps $sortArray, ZipPartitions maps $zip, each to its honest per-outcome partition
// (arrayOpPartition: byteExact array / null / non-array error) (docs/design/surface.md §3.1, §11.5).
func SortArrayPartitions() map[string]surface.Partition {
	return map[string]surface.Partition{"$sortArray": arrayOpPartition()}
}
func ZipPartitions() map[string]surface.Partition {
	return map[string]surface.Partition{"$zip": arrayOpPartition()}
}

// setOpAtoms are the set expressions — §3.1-honest per-outcome covers with the $concat/$strLen asymmetry (isArray).
// Derisked from the prod impl (internal/expr/set.go): they DISAGREE on a nullish operand, splitting by group —
//   - NULL-PROPAGATING ($setUnion/$setIntersection/$setDifference): an array operand → the byteExact
//     sorted/deduped result, a nullish operand → null, a non-array non-nullish → eval error (arrayOpPartition).
//   - NULL-ERRORING ($setEquals/$setIsSubset): an array → the byteExact bool, ANY non-array INCLUDING nullish →
//     eval error (setStrictPartition; no null region, the $strLen shape).
//
// The multi-operand/variadic space is a regions-⊥-agreement run (domain-algebra.md §6).
var setOpAtoms = []string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}
var setOpNullPropAtoms = []string{"$setUnion", "$setIntersection", "$setDifference"}
var setOpStrictAtoms = []string{"$setEquals", "$setIsSubset"}

// setStrictPartition: byteExact array success | non-array error claiming EVERY non-array INCLUDING nullish
// (nonArrayStrict). The $strLen shape with isArray, byteExact ($setEquals/$setIsSubset → a bool).
func setStrictPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("array", "isArray", surface.CompareByteExact),
		exprClassifierErrorRegion("non-array error", "nonArrayStrict"),
	}}
}

// SetOpPartitions maps each set expression to its per-outcome partition by null-handling group — the
// $setUnion/$setIntersection/$setDifference trio null-propagate (the shared arrayOpPartition), $setEquals/
// $setIsSubset error on nullish (setStrictPartition) (§3.1, §11.5).
func SetOpPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(setOpAtoms))
	for _, n := range setOpNullPropAtoms {
		m[n] = arrayOpPartition()
	}
	for _, n := range setOpStrictAtoms {
		m[n] = setStrictPartition()
	}
	return m
}

// roundTruncAtoms ($round/$trunc) round/truncate a number with an optional precision — a §3.1-honest per-outcome
// cover over the VALUE operand (region-outcome-split): int/long/decimal succeed EXACTLY (logicalOrdered — decimal
// is byte-exact within the curated precision range), a DOUBLE succeeds bounded-approx (its quantize rides the
// ericlagergren decimal backend, ~1 ULP off mongod's Intel-BID at non-trivial precision — the ericlagergren↔
// Intel-BID backend gap, docs/issues/decimal-math-ops.md), a nullish value yields null, and a non-numeric value
// rejects (51081). The precision-arg
// errors (51082/51083/16004) are positional (Pos-1) and covered by an agreement run (regions ⊥ agreement, not a
// region); the arity error (28667) is the structural-axis exprParseError row declared alongside (exprDecls).
var roundTruncAtoms = []string{"$round", "$trunc"}

// roundExactKinds / roundDoubleKinds split the numeric value operand by result fidelity: int/long/decimal are
// exact, double is bounded-approx (the ericlagergren backend ULP, docs/issues/decimal-math-ops.md).
var roundExactKinds = []surface.OperandKind{surface.OperandInt, surface.OperandLong, surface.OperandDecimal}
var roundDoubleKinds = []surface.OperandKind{surface.OperandDouble}

func roundTruncPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("int/long/decimal", roundExactKinds, surface.CompareLogicalOrdered),
		exprParityRegion("double", roundDoubleKinds, surface.CompareBoundedDoubleApprox),
		nullResultRegion(),
		exprEvalErrorRegion("non-numeric error", nonNumericKinds),
	}}
}

// RoundTruncPartitions maps each rounding atom to its §3.1-honest per-outcome partition (§3.1, §11.5).
func RoundTruncPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(roundTruncAtoms))
	for _, n := range roundTruncAtoms {
		m[n] = roundTruncPartition()
	}
	return m
}

// stringByteExactAtoms are the COERCING substring operators ($substrBytes/$substr/$substrCP) — a §3.1-honest
// VALUE-LEVEL two-region cover (coerceStringPartition), NO null region. Derisked from the prod impl (internal/expr/
// string.go coerceToString): the input is COERCED to a string, so a string / number / NULLISH / in-range-year Date
// operand all succeed (a number → its decimal form, null/missing → "" — a SUCCESS, not null; a Date → the UTC ISO
// string), while a bool/array/object/etc. rejects (16007). The boundary is value-level (a ClassifierToken
// stringCoercible, not a KindSet — a Date is OperandOther yet success-or-18537 by its year). Excluded from the
// corpus, in neither region: a Timestamp (mongod's ctime/local-tz toStringPretty is deferred; moncko loud-fails
// 115) and an out-of-range-year Date (formatDate's 18537 range error — proven byteExact in $dateToString/$convert,
// propagated by the same generic coerceToString-error path the 16007 region exercises). The success generator
// exercises the FULL coercible set — string / int / long / double (%g, incl. NaN/Inf) / decimal (canonical
// Decimal128) / nullish / Date (UTC ISO) — the coercion proven byteExact (the string-case ops share this cover and
// exercise the same set @1000; $substr*'s held index 0 / length 1000 captures the whole coerced string). The
// index/length arg-shape / range / UTF-8-split error space is a regions-⊥-agreement run (TestDiffSubstrAgreement).
var stringByteExactAtoms = []string{"$substrBytes", "$substr", "$substrCP"}

// coerceStringPartition is the §3.1-honest per-outcome cover SHARED by every coerceToString operator — the
// coercing substring ops ($substrBytes/$substr/$substrCP) AND the string-case ops ($toLower/$toUpper/$strcasecmp):
// byteExact on a string-coercible operand (a string / number / nullish / in-range-year Date → the coerced-string
// result) and an eval error (16007) on a non-coercible, non-date operand. There is NO null region — a nullish
// operand coerces to "" (a success). The two regions are disjoint by construction (stringCoercible | non-coercible-
// non-date). In neither region (excluded from every coerceToString corpus): a Timestamp (loud-unimplemented 115 —
// mongod's ctime/local-tz toStringPretty is deferred) and an out-of-range-year Date (18537, formatDate's range
// error — proven byteExact in $dateToString/$convert, propagated by the same generic coerceToString-error path the
// 16007 region exercises). The success strength is byteExact for all six ops — the result is the coerced string
// (substring / ASCII-folded) or, for $strcasecmp, the -1/0/1 comparison int.
func coerceStringPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("string-coercible", "stringCoercible", surface.CompareByteExact),
		exprClassifierErrorRegion("non-coercible error", "nonStringCoercible"),
	}}
}

// StringByteExactPartitions maps each coercing substring atom to its honest per-outcome partition (§3.1, §11.5).
func StringByteExactPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(stringByteExactAtoms))
	for _, n := range stringByteExactAtoms {
		m[n] = coerceStringPartition()
	}
	return m
}

// stringNullPropAtoms are the null-PROPAGATING string-strict operators ($split/$trim*/$replace*/$indexOf*) —
// each a §3.1-honest per-outcome cover (stringNullPropPartition): a string INPUT produces the byteExact result,
// a nullish input short-circuits to null, a non-string non-nullish input rejects (per-op code). The other
// arguments (separator/chars/token/find/replacement, optional indices) are held at valid constants in the region
// runs; their positional / arg-shape error space is a regions-⊥-agreement run (domain-algebra.md §6).
var stringNullPropAtoms = []string{
	"$split", "$trim", "$ltrim", "$rtrim",
	"$indexOfBytes", "$indexOfCP", "$replaceOne", "$replaceAll",
}

// StringNullPropPartitions maps each null-propagating string-strict atom to the shared three-region partition
// (string success / null / non-string error) — the §3.1-honest split of the former lumped region (§3.1, §11.5).
func StringNullPropPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(stringNullPropAtoms))
	for _, n := range stringNullPropAtoms {
		m[n] = stringNullPropPartition()
	}
	return m
}

// regexAtoms are the regular-expression operators ($regexFind/$regexFindAll/$regexMatch) — each a §3.1-honest
// per-outcome cover (regexPartition). Derisked from the prod impl (internal/expr/regex.go, validateRegexInput
// 51104): a string OR nullish input is a SUCCESS — a string produces the match result ($regexFind/$regexFindAll
// → a match document / array; $regexMatch → a bool), and a NULLISH input the defined "no-match" result
// (null / [] / false respectively, NOT null-propagation and NOT an error). A non-string non-nullish input is the
// only rejection (51104). So nullish folds INTO the success region: the success strength (logicalOrdered — the
// match-document field order is server-constructed) genuinely holds on every string-or-nullish input (both
// backends agree), with no error riding free. The argument-shape / pattern / options parse errors (51103/
// 31022-31024, 51105-51111) are a regions-⊥-agreement run (domain-algebra.md §6), not a region.
var regexAtoms = []string{"$regexFind", "$regexFindAll", "$regexMatch"}

// regexPartition is the input-space partition for the regex operators: a logicalOrdered "string-or-nullish"
// success region (ClassifierToken stringOrNullish — a string match result OR a nullish no-match result, both
// comparable) and an eval error (51104) on a non-string non-nullish input (the shared concatNonString token =
// ¬string ∧ ¬nullish). Disjoint by construction (stringOrNullish | concatNonString partition the operand space).
func regexPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("string-or-nullish", "stringOrNullish", surface.CompareLogicalOrdered),
		exprClassifierErrorRegion("non-string error", "concatNonString"),
	}}
}

// RegexPartitions maps each regex atom to its two-region partition (§3.1, §11.5).
func RegexPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(regexAtoms))
	for _, n := range regexAtoms {
		m[n] = regexPartition()
	}
	return m
}

// getSetFieldAtoms are the field-access operators ($getField reads a literal-named field, $setField
// sets/appends/removes one, $unsetField removes one) — the §3.1-honest split (region-outcome-split): they
// DISAGREE on a non-object input (the $concat/$strLen asymmetry, with isObject), so they carry SEPARATE
// partitions. $getField is TOTAL on its input (a non-object → missing, never an error → getFieldTotalPartition,
// a vacuous "any type" region); $setField/$unsetField REJECT a non-object input (4161105 → setFieldPartition,
// the isObject success / null / non-object error cover). The field-arg / value space is a regions-⊥-agreement
// run (TestDiffGetSetFieldAgreement).
var getSetFieldAtoms = []string{"$getField", "$setField", "$unsetField"}

// getFieldTotalPartition is $getField's input-space partition — a single byteExact "any type" region. Derisked
// from the prod impl (internal/expr/field.go getFieldExpr.Eval): $getField is TOTAL on its input — a document
// yields the field value (or missing), a nullish input → null, a NON-object input → missing, all defined
// byteExact results, NEVER an error. So it stays a vacuous total region (like $type/$isArray/hashed), genuinely
// honest over every kind. The field-arg validation (a non-string field → 3041704) is a positional axis — held
// valid in the region run, its space rides the agreement run.
func getFieldTotalPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("any type", anyTypeKinds, surface.CompareByteExact),
	}}
}

// setFieldPartition is the §3.1-honest per-outcome cover for $setField/$unsetField (region-outcome-split). Unlike
// $getField, they REJECT a non-object input — derisked from internal/expr/field.go setFieldExpr.Eval: an object
// input → byteExact set/remove (field order preserved, in-place/append), a nullish input → null, a non-object
// non-nullish input → the 4161105 error (CodeSetFieldInputType, = mongod uassert(4161105)). The success boundary
// is value-level (a document is OperandOther), so the isObject ClassifierToken, reusing the object-family
// closures. The field-arg / value space (3041704/4161106-4161108, $$REMOVE) is the agreement run.
func setFieldPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("object", "isObject", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-object error", "nonObjectError"),
	}}
}

// GetSetFieldPartitions maps each field-access atom to its partition — $getField the total "any type" region,
// $setField/$unsetField the isObject per-outcome cover (§3.1, §11.5).
func GetSetFieldPartitions() map[string]surface.Partition {
	return map[string]surface.Partition{
		"$getField":   getFieldTotalPartition(),
		"$setField":   setFieldPartition(),
		"$unsetField": setFieldPartition(),
	}
}

// arrayLogicalAtoms are the array-INPUT operators (a value-level isArray success WITHIN OperandOther, compared
// logicalOrdered — an accessed/contained element may be a document, so root field order is relaxed). Derisked
// from the prod impl (internal/expr/array.go): they DISAGREE on a nullish input (the $concat/$strLen asymmetry,
// with isArray) — so they carry TWO partitions:
//   - NULL-PROPAGATING ($arrayElemAt/$first/$last/$concatArrays): array → result, nullish → null, non-array →
//     error (arrayLogicalNullPropPartition).
//   - NULL-ERRORING ($size/$in/$anyElementTrue/$allElementsTrue): array → result, ANY non-array INCLUDING
//     nullish → error (arrayLogicalStrictPartition; $size→17124, $in→40081, $any/$all→17040/17041).
//
// The positional / variadic / arity space ($arrayElemAt index, $in search value, $concatArrays variadic, the
// 16020 arity rows) is a regions-⊥-agreement run (domain-algebra.md §6).
var arrayLogicalAtoms = []string{
	"$size", "$arrayElemAt", "$first", "$last",
	"$concatArrays", "$in", "$anyElementTrue", "$allElementsTrue",
}
var arrayLogicalNullPropAtoms = []string{"$arrayElemAt", "$first", "$last", "$concatArrays"}
var arrayLogicalStrictAtoms = []string{"$size", "$in", "$anyElementTrue", "$allElementsTrue"}

// arrayLogicalNullPropPartition: logicalOrdered array success | null | non-array error ({¬array ∧ ¬nullish}).
func arrayLogicalNullPropPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("array", "isArray", surface.CompareLogicalOrdered),
		nullResultRegion(),
		exprClassifierErrorRegion("non-array error", "nonArray"),
	}}
}

// arrayLogicalStrictPartition: logicalOrdered array success | non-array error claiming EVERY non-array INCLUDING
// nullish (nonArrayStrict = ¬isArray). No null region — these ops error on a nullish input. The $strLen shape.
func arrayLogicalStrictPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("array", "isArray", surface.CompareLogicalOrdered),
		exprClassifierErrorRegion("non-array error", "nonArrayStrict"),
	}}
}

// ArrayLogicalPartitions maps each array-input logical operator to its per-outcome partition by null-handling
// group ($arrayElemAt/$first/$last/$concatArrays null-propagate; $size/$in/$any/$all error on nullish) (§3.1, §11.5).
func ArrayLogicalPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(arrayLogicalAtoms))
	for _, n := range arrayLogicalNullPropAtoms {
		m[n] = arrayLogicalNullPropPartition()
	}
	for _, n := range arrayLogicalStrictAtoms {
		m[n] = arrayLogicalStrictPartition()
	}
	return m
}

// objectAtoms are the document-INPUT object operators ($mergeObjects, $objectToArray) — §3.1-honest per-outcome
// covers (region-outcome-split). The success holds for a document input (server-constructed field order, hence
// the logical compare); the boundary is VALUE-LEVEL (a document is OperandOther), so a ClassifierToken (isObject),
// not a KindSet. Derisked from the prod impl (internal/expr/object.go), the two DISAGREE on a nullish input — the
// $concat/$strLen asymmetry, with isObject — so they carry SEPARATE partitions:
//   - $mergeObjects: a nullish argument is SKIPPED (a lone nullish operand → {}, a SUCCESS, not null — like
//     $substr's nullish→"" fold), so it has NO null region — object-or-nullish success / non-object error (40400).
//   - $objectToArray: a nullish input → null (a distinct outcome) — object success / null / non-object error
//     (40390).
//
// The multi-argument merge / object-literal / $$REMOVE space is a regions-⊥-agreement run (TestDiffObjectAgreement,
// domain-algebra.md §6).
var objectAtoms = []string{"$mergeObjects", "$objectToArray"}

// mergeObjectsPartition: $mergeObjects skips a nullish argument (a lone nullish → {} success), so nullish FOLDS
// into the success region (no null region) — object-or-nullish success / non-object error.
func mergeObjectsPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("object-or-nullish", "isObjectOrNullish", surface.CompareLogicalOrdered),
		exprClassifierErrorRegion("non-object error", "nonObjectError"),
	}}
}

// objectToArrayPartition: $objectToArray returns null on a nullish input (a distinct outcome) — object success /
// null / non-object error.
func objectToArrayPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("object", "isObject", surface.CompareLogicalOrdered),
		nullResultRegion(),
		exprClassifierErrorRegion("non-object error", "nonObjectError"),
	}}
}

// ObjectPartitions maps each document-input object operator to its §3.1-honest per-outcome partition (§3.1, §11.5).
func ObjectPartitions() map[string]surface.Partition {
	return map[string]surface.Partition{
		"$mergeObjects":  mergeObjectsPartition(),
		"$objectToArray": objectToArrayPartition(),
	}
}

// arrayToObjectAtoms is $arrayToObject — an ARRAY-INPUT object constructor whose success is value-level (an array
// of valid [key,val] pairs or {k,v} objects), so its own family. Derisked from internal/expr/object.go: an array
// of valid pairs → the reconstructed document (logicalOrdered), a nullish input → null, and a NON-array OR an
// array of MALFORMED pairs → an eval error (40386 non-array, 40391-40398 per malformation). The success/error
// boundary is value-level WITHIN the array (which pairs are well-formed), so a ClassifierToken (validPairArray)
// mirroring arrayToObjectPair — the $range valid/invalid precedent. The full malformation sweep rides the
// agreement run (TestDiffObjectAgreement, domain-algebra.md §6).
var arrayToObjectAtoms = []string{"$arrayToObject"}

func arrayToObjectPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("valid-pairs", "validPairArray", surface.CompareLogicalOrdered),
		nullResultRegion(),
		exprClassifierErrorRegion("invalid error", "arrayToObjectError"),
	}}
}

// ArrayToObjectPartitions maps $arrayToObject to its §3.1-honest per-outcome partition (valid-pairs / null /
// invalid error; §3.1, §11.5).
func ArrayToObjectPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(arrayToObjectAtoms))
	for _, n := range arrayToObjectAtoms {
		m[n] = arrayToObjectPartition()
	}
	return m
}

// dateValueAtoms are the date operators whose primary operand is a single date value: $dateToParts (decompose)
// and the date arithmetic ($dateAdd/$dateSubtract/$dateDiff/$dateTrunc) — a §3.1-honest per-outcome cover, the
// same isDateCoercible shape as dateExtract. Derisked from the prod impl (internal/expr/date.go + datemath.go):
// each coerces its primary date operand via coerceToDateMillis (Datetime/Timestamp/ObjectID, all OperandOther →
// a value-level ClassifierToken), short-circuits a nullish operand to null, and rejects a non-date with a per-op
// coercion error. The other arguments (unit/amount/endDate/timezone/binSize/iso8601/startOfWeek) are held at
// valid constants in the region runs — REQUIRED, because each atom evaluates them BEFORE the date coercibility
// check, so a nullish other-arg would short-circuit a non-date operand to null instead of the error (the error
// region's §3.1 true edge). Their full arg-shape / parse-error space is a regions-⊥-agreement run
// (TestDiffDateToPartsAgreement / TestDiffDateMathAgreement). $dateDiff's second date operand (endDate) is held
// at a valid constant date so the startDate operand alone drives the outcome.
var dateValueAtoms = []string{"$dateToParts", "$dateAdd", "$dateSubtract", "$dateDiff", "$dateTrunc"}

func dateValuePartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("date", "isDateCoercible", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-date error", "nonDateCoercible"),
	}}
}

// DateValuePartitions maps each date-value operator to its byteExact "date" partition (§3.1, §11.5).
func DateValuePartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(dateValueAtoms))
	for _, n := range dateValueAtoms {
		m[n] = dateValuePartition()
	}
	return m
}

// dateFromPartsAtoms is $dateFromParts — a part-document constructor ({year, month, day, …}), not a single date
// operand. Derisked from the prod impl (internal/expr/date.go): each part is evaluated in order, a nullish part
// short-circuits the whole result to null, and a bad part errors; the multi-part joint behaviour (which part
// errors, the order-dependent precedence, iso-vs-natural mixing, unknown fields, timezone) is the $zip case —
// NOT a clean region (domain-algebra.md §6), it is the agreement run (TestDiffDateFromPartsAgreement). The region
// runs collapse $dateFromParts to a SINGLE proxy part (the 'year', others defaulted) and characterize its
// VALUE-LEVEL Domain: 'year' is value-level (a ClassifierToken, not a KindSet) because a fractional double or an
// out-of-[1,9999] integer is numeric-kind yet errors. validYear (an integer in [1,9999] per value.Integral64) →
// the byteExact Date; a nullish 'year' → null; an invalidYear (non-integral or out-of-range, non-nullish) → the
// 40515 / 40523 error. byteExact carries no overflow exposure (year ≤ 9999 → millis well within int64).
var dateFromPartsAtoms = []string{"$dateFromParts"}

func dateFromPartsPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("date", "validYear", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("invalid-year error", "invalidYear"),
	}}
}

// DateFromPartsPartitions maps $dateFromParts to its byteExact "date" partition (§3.1, §11.5).
func DateFromPartsPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(dateFromPartsAtoms))
	for _, n := range dateFromPartsAtoms {
		m[n] = dateFromPartsPartition()
	}
	return m
}

// dateToStringAtoms is $dateToString — a §3.1-honest per-outcome cover, the isDateCoercible shape shared with
// dateExtract/dateValue. Derisked from the prod impl (internal/expr/datestr.go): a date-coercible operand renders
// to the format string (byteExact), a nullish operand short-circuits (to null when 'onNull' is absent), and a
// non-date operand rejects (CodeConvertToDate, 16006). The region runs hold 'format' at a NON-YEAR format
// ("%H:%M:%S.%L") and OMIT 'onNull'/'timezone' so the date operand alone drives the outcome: a non-year format
// renders EVERY date-coercible operand (only %Y/%G can exceed the [0,9999] pad bound → 18537), so the success
// Domain is the full isDateCoercible. The format (incl. %Y and its 18537 out-of-range error) / onNull / timezone
// space is a regions-⊥-agreement run (TestDiffDateToStringAgreement) — an operand×format interaction, not the
// operand Domain.
var dateToStringAtoms = []string{"$dateToString"}

func dateToStringPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("date", "isDateCoercible", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-date error", "nonDateCoercible"),
	}}
}

// DateToStringPartitions maps $dateToString to its byteExact "date" partition (§3.1, §11.5).
func DateToStringPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(dateToStringAtoms))
	for _, n := range dateToStringAtoms {
		m[n] = dateToStringPartition()
	}
	return m
}

// tsAtoms are the Timestamp field extractors ($tsSecond/$tsIncrement) — a §3.1-honest per-outcome cover
// (region-outcome-split): byteExact on a Timestamp operand (a NumberLong result), a null result on null/missing,
// and an eval-time error (5687301/5687302) on any non-timestamp non-nullish operand. The success/error boundary
// is VALUE-LEVEL within OperandOther (a Timestamp vs a string/date/array) — operandKind cannot single out a
// Timestamp — so it is a ClassifierToken (isTimestamp), not a KindSet.
var tsAtoms = []string{"$tsSecond", "$tsIncrement"}

func tsPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprClassifierParityRegion("timestamp", "isTimestamp", surface.CompareByteExact),
		nullResultRegion(),
		exprClassifierErrorRegion("non-timestamp error", "tsError"),
	}}
}

// TsPartitions maps each Timestamp extractor to its §3.1-honest per-outcome partition (timestamp / null /
// non-timestamp error; §3.1, §11.5).
func TsPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(tsAtoms))
	for _, n := range tsAtoms {
		m[n] = tsPartition()
	}
	return m
}

// hashedAtoms is $toHashedIndexKey — a single byteExact "any type" region (anyTypeKinds): it hashes a value
// of any BSON kind (the corpus roams genValue's full kind range) to a NumberLong (BSONElementHasher::hash64,
// seed 0); the hash is byte-exact, and a missing operand hashes as null. Both mongod engines (SBE/classic)
// and moncko's single engine must compute the same value.
var hashedAtoms = []string{"$toHashedIndexKey"}

func hashedPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("any type", anyTypeKinds, surface.CompareByteExact),
	}}
}

// HashedPartitions maps $toHashedIndexKey to its byteExact "any type" partition (§3.1, §11.5).
func HashedPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(hashedAtoms))
	for _, n := range hashedAtoms {
		m[n] = hashedPartition()
	}
	return m
}

// convertAtoms are $convert and the $to* shorthands ($convert, $toString/$toBool/$toInt/$toLong/$toDouble/
// $toDecimal/$toDate/$toObjectId). They are the surface.md §12.7 AGREEMENT EXCEPTION — NOT a per-outcome kind
// split and NOT total. Their outcome (a byteExact converted value, ConversionFailure 241, or null) is a function
// of the (input value × target type × onError/onNull presence) CELL, not the input KIND: the same kind (a string)
// converts to one target and 241s to another, and a 241 is caught (→ onError success) only when onError is set —
// the $to* shorthands never set it, so they 241. The split key is value-within-cell, so success/null/error have
// no KIND boundary to cut on; they ride the outcome-aware compareResults of the coupled convertTrial (which draws
// input+target together). The single "convertible" region below is therefore the regions-⊥-agreement COLLAPSE
// (kept on the spine to source the surface declaration's guarantee rows), NOT a byteExact-SUCCESS region — its
// consistency/coverage proofs are vacuous over the all-kinds domain and it carries no generator⊆Domain honesty
// entry, exactly because there is no single-outcome kind region to be honest about. The issue-deferred cells
// (string→date free-form parse, double-NaN→decimal payload — docs/issues/decimal-update-bytes.md) are excluded by
// the conformance generator (convDeferred), not a weaker region. $toUUID is split off (convertUUIDAtoms).
var convertAtoms = []string{
	"$convert", "$toString", "$toBool", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toDate", "$toObjectId",
}

// convertPartition is the regions-⊥-agreement collapse (surface.md §12.7 agreement exception): a single region
// whose byteExact COMPARE STRENGTH the coupled trial pairs with the outcome-aware compareResults to absorb the
// success / 241 / null cells. It is the surface-declaration source, not a per-outcome success region.
func convertPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("convertible", anyTypeKinds, surface.CompareByteExact),
	}}
}

// ConvertPartitions maps each full-kind convert atom to its regions-⊥-agreement "convertible" partition (§12.7).
func ConvertPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(convertAtoms))
	for _, n := range convertAtoms {
		m[n] = convertPartition()
	}
	return m
}

// convertUUIDKinds: $toUUID's operand is always a string in the corpus, so its region claims only {other}
// (claim what is proven — $toUUID is fed strings only). $toUUID is the same surface.md §12.7 AGREEMENT EXCEPTION
// as the convertAtoms: a valid-UUID string yields a byteExact BinData(subtype 4), an INVALID string 241s, and
// $toUUID has no onError to catch it — so the success/error split is value-within-cell (valid vs invalid UUID
// string), not a kind boundary, and the family is not total. The region is the regions-⊥-agreement collapse
// (outcome-aware compareResults over the coupled convertBinTrial), not a byteExact-SUCCESS region.
var convertUUIDKinds = []surface.OperandKind{surface.OperandOther}

// convertUUIDAtoms is $toUUID — a single regions-⊥-agreement region over the string operand domain (§12.7).
var convertUUIDAtoms = []string{"$toUUID"}

func convertUUIDPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("convertible", convertUUIDKinds, surface.CompareByteExact),
	}}
}

// ConvertUUIDPartitions maps $toUUID to its regions-⊥-agreement "convertible" partition (§12.7).
func ConvertUUIDPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(convertUUIDAtoms))
	for _, n := range convertUUIDAtoms {
		m[n] = convertUUIDPartition()
	}
	return m
}

// comparisonBooleanAtoms are the comparison operators ($eq/$ne/$lt/$lte/$gt/$gte/$cmp — a total order over
// any two BSON values → a byteExact bool, or -1/0/1 for $cmp) and the boolean operators ($and/$or/$not —
// truthiness coercion over any value → a byteExact bool). Both are **total** (they never error on operand
// kind, and null is a value in the order / a falsy success, not an error or null-result), so each is a single
// byteExact "any type" region claiming anyTypeKinds — there is no error/null/strength sub-space to split, so
// these stay single-region permanently (genuinely total, so the per-outcome split of surface.md §12.7 does not
// apply). Arity/shape parse errors are data-independent and covered by TestDiffExprErrorsRapid.
var comparisonBooleanAtoms = []string{
	"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp",
	"$and", "$or", "$not",
}

// comparisonBooleanPartition is the input-space partition for the comparison/boolean operators: one byteExact
// "any type" region (the success holds — byteExact bool/int — over every operand kind).
func comparisonBooleanPartition() surface.Partition {
	return surface.Partition{Regions: []surface.Region{
		exprParityRegion("any type", anyTypeKinds, surface.CompareByteExact),
	}}
}

// ComparisonBooleanPartitions maps each comparison/boolean atom to its byteExact "any type" partition
// (§3.1, §11.5).
func ComparisonBooleanPartitions() map[string]surface.Partition {
	m := make(map[string]surface.Partition, len(comparisonBooleanAtoms))
	for _, n := range comparisonBooleanAtoms {
		m[n] = comparisonBooleanPartition()
	}
	return m
}

// exprTreeAtoms are the combinator/control operators whose result kind is a *sub-expression's*, not a
// function of an operand kind — so they carry no operand-kind partition (§3.1). They are exercised
// compositionally as nodes of the genExpr expression-tree differential (conformance), so each declares a
// single EvidenceExprTree "expression tree" guarantee row evidenced by that differential. ($rand is the
// other non-region expr atom — non-deterministic — declared separately with EvidenceExprRand.)
var exprTreeAtoms = []string{"$cond", "$ifNull", "$switch", "$let", "$literal", "$const", "$expr"}

// ExprTreeAtoms is the spine source of the tree-covered combinator atoms, read by conformance to bind their
// evidence to the expression-tree differential and to pin (membership) that genExpr emits each one.
func ExprTreeAtoms() []string { return exprTreeAtoms }

func metaParseError(region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Row(surface.EvidenceMetaParseError, surface.Atom{Name: "$meta"}, region, evidenceCase)
}

// exprParseError builds an expr STRUCTURAL-parse-error row for atom (docs/design/surface.md §3.2): a
// parse-time rejection of a malformed EXPRESSION SHAPE (e.g. an arg count outside [min,max]), declared
// ALONGSIDE — never inside — the atom's operand-kind region partition, because the structural axis is
// orthogonal to the kind axis (region-outcome-split): a region characterizes the operand, arity the
// expression shape. The probed code is derived from the case (conformance exprParseErrorExpectedCode), the
// single source, so this row carries only the case.
func exprParseError(atom, region string, evidenceCase surface.EvidenceCase) surface.Guarantee {
	return surface.Row(surface.EvidenceExprParseError, surface.Atom{Name: atom}, region, evidenceCase)
}

// exprArityCase returns an atom's structural-arity parse-error case, and whether it has one. mongod splits the
// arity code by SHAPE (derisked from internal/expr): a FIXED-arity op (exactly N args — $bitNot:1, $pow/$log/
// $atan2:2) rejects a wrong count at parse time with 16020 (EvidenceCaseExprFixedArity); a RANGED-arity op (a
// [min,max] — $round/$trunc:[1,2], $range:[2,3]) with 28667 (EvidenceCaseExprRangedArity). This is the minimal
// non-vacuous proof of BOTH cases: every such atom already carries its operand-kind region rows, so the arity
// row is ADDITIONAL structural-axis attribution (region-outcome-split), not a §3.2 totality requirement on
// every fixed-arity atom.
func exprArityCase(atom string) (surface.EvidenceCase, bool) {
	switch atom {
	case "$bitNot", "$pow", "$log", "$atan2":
		return surface.EvidenceCaseExprFixedArity, true
	case "$round", "$trunc", "$range":
		return surface.EvidenceCaseExprRangedArity, true
	}
	return "", false
}

// exprRowsWithArity appends an atom's structural-arity parse-error row to its region rows when it has one (per
// exprArityCase) — the single attachment point so the row rides the atom's existing exprAtom decl rather than a
// duplicate. Atoms without a declared arity row pass through unchanged.
func exprRowsWithArity(atom string, rows []surface.Guarantee) []surface.Guarantee {
	if c, ok := exprArityCase(atom); ok {
		rows = append(rows, exprParseError(atom, "arity", c))
	}
	return rows
}

func unimplementedGuarantees(name string) []surface.Guarantee {
	switch name {
	case "$function":
		return []surface.Guarantee{failLoudAt(name, "javascript runtime", surface.PlacementParseTime, "")}
	case "$median", "$percentile":
		// $median/$percentile compute a t-digest ("approximate" method); matching its bytes is a decimal-fidelity
		// problem, so moncko recognizes the name but binds no expression parser and loud-fails (Unimplemented)
		// while the oracle computes a value — the EvidenceFailLoud oracle-OK/moncko-unsupported contract
		// (surface.md §3.1, §6). The other accumulator expressions ($sum/$avg/$min/$max/$stdDevPop/$stdDevSamp and
		// $minN/$maxN/$firstN/$lastN) ARE bound — see accumExprAtoms / accumNExprAtoms.
		return []surface.Guarantee{failLoudAt(name, "accumulator expression spelling", surface.PlacementParseTime, "")}
	case "$dateFromString":
		return []surface.Guarantee{failLoudAt(name, "free-form string parse", surface.PlacementParseTime, "docs/issues/datefromstring.md")}
	case "$_internalFindAllValuesAtPath", "$_internalFleBetween", "$_internalFleEq",
		"$_internalJsEmit", "$_internalKeyStringValue", "$_internalSortKey":
		// Internal-only operators: a client cannot meaningfully invoke them — the oracle rejects them with
		// its own code and moncko loud-fails. Both reject; moncko's code is pinned, the oracle's is not
		// matched (docs/design/surface.md §3.1, §3.2).
		return []surface.Guarantee{bothReject(name, "internal operator")}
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
	"dateFromString",
	"function",
	"median",
	"percentile",
}
