package conformance

import (
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// dateTZ1990 / dateTZ2200 bound the byte-exact UTC date window (millis) shared across the date tests: the
// curated named-zone tz window AND the string-coercible Date source (genStringCoercibleV) — well inside year
// [0,9999], the range $dateToString/$convert prove the "%Y-…-%LZ" render byte-exact. Hermetic (both builds).
const (
	dateTZ1990 = int64(631152000000)
	dateTZ2200 = int64(7258118400000)
)

// regionPred returns the test-side predicate for a region's Domain — the closure form of "which inputs this
// region claims" (docs/design/domain-algebra.md). A KindSet claims a (non-empty) tuple iff every arg's kind is
// in the set (the single/symmetric-operand form; for a 1-tuple it is that operand's kind). A ClassifierToken's
// predicate is value-level and bound test-side by name (classifierPred). A Wildcard claims everything. The
// data-only spine holds only the Domain DATA; the predicate that realizes "which inputs" lives here, exactly as
// Exec and the runner tokens do — so there is no AST to evaluate (and no evaluator to separately test): a kind
// check is a one-liner, a value-level check is a closure that mirrors the production eval.
func regionPred(r surface.Region) func([]value.Value) bool {
	switch d := r.Domain.(type) {
	case surface.KindSet:
		return func(args []value.Value) bool {
			if len(args) == 0 {
				return false
			}
			for _, v := range args {
				if !slices.Contains(d, operandKind(v)) {
					return false
				}
			}
			return true
		}
	case surface.ClassifierToken:
		return classifierPred(string(d))
	case surface.Wildcard:
		return func([]value.Value) bool { return true }
	default:
		panic("conformance: unknown Domain variant in regionPred")
	}
}

// classifierPred binds a ClassifierToken to its value-level predicate — the closure form of the boundary §3.1's
// widening discipline establishes by value, not by kind (e.g. $range's integral-int32 validity). It GROWS as
// value-level families land; a token with no binding is a wiring error.
func classifierPred(token string) func([]value.Value) bool {
	switch token {
	case "rangeValid":
		return rangeValid
	case "rangeInvalid":
		return rangeInvalid
	case "isTimestamp":
		return func(args []value.Value) bool { return len(args) == 1 && isTimestamp(args[0]) }
	case "isString":
		return func(args []value.Value) bool { return len(args) == 1 && isStringVal(args[0]) }
	case "isArray":
		return func(args []value.Value) bool { return len(args) == 1 && isArrayVal(args[0]) }
	case "arithByteNumeric":
		// $multiply/$divide/$mod success: a byteExact numeric (int/long/decimal or a FINITE double — a non-finite
		// double yields a non-contractual NaN through $mod, so it is agreement-only, not this region).
		return func(args []value.Value) bool { return len(args) == 1 && isArithByteNumeric(args[0]) }
	case "arithByteNumericOrDate":
		// $add/$subtract success: a byteExact numeric OR a Date operand (date±0 → date). A Date is OperandOther,
		// indistinguishable by kind, so this is value-level; a non-finite double is excluded (agreement-only).
		return func(args []value.Value) bool {
			return len(args) == 1 && (isArithByteNumeric(args[0]) || isDateVal(args[0]))
		}
	case "arithNonNumericNonDate":
		// $add/$subtract error: a non-numeric, non-Date, non-nullish operand (string/bool/array → TypeMismatch).
		return func(args []value.Value) bool {
			return len(args) == 1 && !value.IsNumeric(args[0]) && !isDateVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "nonArray":
		// the null-PROPAGATING array operators' error region: a non-array non-nullish operand (per-op code
		// 34435/28724/40090). A nullish operand is the null region; an array is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isArrayVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "nonArrayStrict":
		// the null-ERRORING array operators' error region ($size/$in/$any/$all): ANY non-array operand,
		// INCLUDING nullish (these ops error on null/missing — 17124/40081/17040/17041 — unlike $arrayElemAt).
		return func(args []value.Value) bool { return len(args) == 1 && !isArrayVal(args[0]) }
	case "stringOrNullish":
		// the regex success region: a string (the match subject) OR a nullish input (the defined "no-match"
		// result — null/[]/false per atom, NOT an error). The complement of concatNonString.
		return func(args []value.Value) bool {
			return len(args) == 1 && (isStringVal(args[0]) || operandKind(args[0]) == surface.OperandNullish)
		}
	case "concatNonString":
		// $concat's error region: a non-string, non-nullish operand (16702). A nullish operand is the null
		// region (left-to-right short-circuit: $concat returns null on the first nullish).
		return func(args []value.Value) bool {
			return len(args) == 1 && !isStringVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "strLenNonString":
		// $strLenBytes/$strLenCP's error region: ANY non-string operand, INCLUDING nullish ($strLen errors on
		// null/missing — 34473/34471 — unlike $concat which returns null).
		return func(args []value.Value) bool { return len(args) == 1 && !isStringVal(args[0]) }
	case "tsError":
		// the $tsSecond/$tsIncrement error region: a non-timestamp, non-nullish operand (a nullish operand is
		// the null region; a Timestamp is the success region).
		return func(args []value.Value) bool {
			return len(args) == 1 && !isTimestamp(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "isDateCoercible":
		// the date-component extractors' success region: a value coerceToDate accepts (Datetime/Timestamp/
		// ObjectID — all OperandOther, so value-level, not kind-decidable). Mirrors coerceToDateMillis.
		return func(args []value.Value) bool { return len(args) == 1 && isDateCoercibleVal(args[0]) }
	case "nonDateCoercible":
		// the date-component extractors' error region: a non-date-coercible, non-nullish operand (an int/double or
		// a non-date "other" → 16006). A nullish operand is the null region; a date-coercible is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isDateCoercibleVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "validYear":
		// $dateFromParts' single-proxy-part (year) success region: an integer in [1,9999]. Value-level (a fractional
		// double or an out-of-range int is numeric-kind yet errors). A FAITHFUL mirror of evalDatePart + the
		// [1,9999] year check (internal/expr/date.go) — value.Integral64 is the same function prod uses.
		return func(args []value.Value) bool { return len(args) == 1 && isValidYear(args[0]) }
	case "invalidYear":
		// $dateFromParts' year error region: a non-integral or out-of-[1,9999] 'year', non-nullish (→ 40515 / 40523).
		// A nullish 'year' is the null region; a validYear is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isValidYear(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "binarySizeable":
		// $binarySize's success region: a string (byte length) OR a BinData (data length). Value-level — a BinData
		// is OperandOther, indistinguishable by kind. Mirrors binarySizeOf's String||BinData accept.
		return func(args []value.Value) bool { return len(args) == 1 && isBinarySizeableVal(args[0]) }
	case "binarySizeError":
		// $binarySize's error region: a non-string non-BinData, non-nullish operand (51276). A nullish operand is
		// the null region; a string/BinData is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isBinarySizeableVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "bsonSizeable":
		// $bsonSize's success region: a document (serialized size). Value-level — a document is OperandOther, as
		// are the array/string/BinData it must be distinguished from. Mirrors bsonSizeOf's Object accept.
		return func(args []value.Value) bool { return len(args) == 1 && isBsonSizeableVal(args[0]) }
	case "bsonSizeError":
		// $bsonSize's error region: a non-document, non-nullish operand (31393), INCLUDING an array (not a
		// document). A nullish operand is the null region; a document is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isBsonSizeableVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "isObject":
		// $objectToArray's success region: a document. Value-level — a document is OperandOther.
		return func(args []value.Value) bool { return len(args) == 1 && isObjectVal(args[0]) }
	case "isObjectOrNullish":
		// $mergeObjects' success region: a document OR a nullish (a lone nullish argument is SKIPPED → {}, a
		// SUCCESS — like $substr's nullish→"" fold), so nullish folds into success, NO null region.
		return func(args []value.Value) bool {
			return len(args) == 1 && (isObjectVal(args[0]) || operandKind(args[0]) == surface.OperandNullish)
		}
	case "nonObjectError":
		// the document-input ops' error region: a non-document, non-nullish operand (incl. an array) → 40390 /
		// 40400. A nullish operand is $objectToArray's null region / $mergeObjects' success; a document is success.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isObjectVal(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "validPairArray":
		// $arrayToObject's success region: an array of well-formed pairs (or empty). Value-level (which pairs are
		// well-formed), a FAITHFUL mirror of arrayToObjectPair (internal/expr/object.go) — the $range precedent.
		return func(args []value.Value) bool { return len(args) == 1 && isValidPairArray(args[0]) }
	case "arrayToObjectError":
		// $arrayToObject's error region: a non-array OR an array of malformed pairs, non-nullish (40386 / 40391-
		// 40398). A nullish input is the null region; a valid pair array is the success region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isValidPairArray(args[0]) && operandKind(args[0]) != surface.OperandNullish
		}
	case "stringCoercible":
		// $substr*'s success region: a value coerceToString succeeds on — string/symbol/code, a number, OR a nullish
		// (→ ""). NO null region (nullish coerces to "" success). Mirrors coerceToString's nil-error cases.
		return func(args []value.Value) bool { return len(args) == 1 && isStringCoercibleVal(args[0]) }
	case "nonStringCoercible":
		// $substr*'s error region: a NON-coercible, NON-date operand (bool/array/object/… → 16007). An in-range
		// Date is now a string-coercible success (excluded by isStringCoercibleVal); a Timestamp (loud-115) and an
		// out-of-range-year Date (18537, not 16007) are excluded by isDateOrTimestampVal — so neither is in this region.
		return func(args []value.Value) bool {
			return len(args) == 1 && !isStringCoercibleVal(args[0]) && !isDateOrTimestampVal(args[0])
		}
	default:
		panic("conformance: no predicate bound for classifier token " + token)
	}
}

// rangeValid is the test-side closure for $range's byteExact "valid" region's Domain (docs/design/domain-
// algebra.md §0): a FAITHFUL boolean mirror of rangeExpr.Eval's success path (internal/expr/array.go). A tuple
// is valid iff it has arity 2 or 3, every arg is numeric AND representable as a 32-bit integer (rangeInt), the
// step (when present) is non-zero, AND the result clears mongod's 100 MiB internalQueryMaxRangeBytes guard.
// "invalid" is exactly its negation, so the two regions are disjoint-and-total by construction (§3.1 honesty:
// the Domain is exactly the inputs on which byteExact holds — over-large ±2e9 tuples are integral-int32 yet
// error, so the memNeeded guard is part of the success characterization, not a widening dodge).
func rangeValid(args []value.Value) bool {
	if len(args) != 2 && len(args) != 3 {
		return false
	}
	bounds := make([]int64, len(args))
	for i, a := range args {
		if !value.IsNumeric(a) {
			return false
		}
		n, ok := value.Integral32(a)
		if !ok {
			return false
		}
		bounds[i] = n
	}
	start, end := bounds[0], bounds[1]
	step := int64(1)
	if len(args) == 3 {
		step = bounds[2]
		if step == 0 {
			return false
		}
	}
	// mongod's memNeeded guard (rangeExpr.Eval): reject a result too large to materialize before allocating.
	steps := (end - start) / step
	length := int64(0)
	if steps >= 0 {
		length = 1 + steps
	}
	const elemSize, vecOverhead, memLimit = 16, 24, 100 * 1024 * 1024
	return vecOverhead+length*elemSize < memLimit
}

// rangeInvalid is the Domain of $range's eval-error "invalid" region — exactly the negation of rangeValid. The
// two are complementary by construction (disjoint AND total over argument tuples), so the dynamic consistency/
// coverage proofs hold trivially while each region's §3.1 guarantee (byteExact vs errorCode) stays honest.
func rangeInvalid(args []value.Value) bool { return !rangeValid(args) }

// checkPartitionConsistency pins that no input is claimed by two strength-INCOMPARABLE regions of an atom's
// partition (§3.1, §8) — confirmed DYNAMICALLY: gen roams the family's operand domain, and for each sampled
// operand (as a 1-tuple) any two regions that both claim it must be strength-comparable (CompareImplies). The
// data-only spine no longer reasons about overlap statically (docs/design/domain-algebra.md); a value-level
// (ClassifierToken) region's true overlap is only decidable by evaluating its predicate, which this does.
func checkPartitionConsistency(t *testing.T, parts map[string]surface.Partition, gen func(*rapid.T) value.Value) {
	t.Helper()
	if len(parts) == 0 {
		t.Fatal("empty partition map")
	}
	for name, p := range parts {
		preds := make([]func([]value.Value) bool, len(p.Regions))
		for i, r := range p.Regions {
			preds[i] = regionPred(r)
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				args := []value.Value{gen(t)}
				for i := range p.Regions {
					if !preds[i](args) {
						continue
					}
					for j := i + 1; j < len(p.Regions); j++ {
						if !preds[j](args) {
							continue
						}
						ci, cj := p.Regions[i].Compare, p.Regions[j].Compare
						if !surface.CompareImplies(ci, cj) && !surface.CompareImplies(cj, ci) {
							t.Fatalf("%s: operand %#v claimed by strength-incomparable regions %q (%s) and %q (%s)",
								name, args[0], p.Regions[i].Name, ci, p.Regions[j].Name, cj)
						}
					}
				}
			})
		})
	}
}

// checkPartitionCoverage is the §8 coverage proof: gen roams the operand domain and every sampled operand (as a
// 1-tuple) is claimed by at least one region's predicate — no gaps. Dropping a claimed kind (so gen emits an
// operand no region's predicate accepts) fails this, the model demanding the next region be declared.
func checkPartitionCoverage(t *testing.T, parts map[string]surface.Partition, gen func(*rapid.T) value.Value) {
	t.Helper()
	for name, p := range parts {
		preds := make([]func([]value.Value) bool, len(p.Regions))
		for i, r := range p.Regions {
			preds[i] = regionPred(r)
		}
		t.Run(name, func(t *testing.T) {
			rapid.Check(t, func(t *rapid.T) {
				args := []value.Value{gen(t)}
				if slices.ContainsFunc(preds, func(pred func([]value.Value) bool) bool { return pred(args) }) {
					return
				}
				t.Fatalf("%s: operand %#v (kind %q) is claimed by no region; partition does not cover it", name, args[0], operandKind(args[0]))
			})
		})
	}
}
