package conformance

import (
	"strings"

	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// The object operators — split out of the dishonest single logicalOrdered "object" region into honest
// per-outcome covers (region-outcome-split; docs/design/surface.md §3.1). The document-input ops ($mergeObjects,
// $objectToArray) DISAGREE on a nullish input (the $concat/$strLen asymmetry, with isObject); $arrayToObject is
// array-input with a value-level success (well-formed pairs), its own family. The spine owns the regions
// (catalogue.ObjectPartitions / ArrayToObjectPartitions); conformance owns the generators.
var (
	mergeObjectsOps  = []string{"$mergeObjects"}
	objectToArrayOps = []string{"$objectToArray"}
	arrayToObjectOps = []string{"$arrayToObject"}
)

// isObjectVal reports whether a value is a document — the value-level classifier the document-input ops'
// success regions ($mergeObjects "object-or-nullish", $objectToArray "object") and the shared "nonObjectError"
// closure are built on. A FAITHFUL mirror of internal/expr/object.go's `*value.Document` accept (mongod requires
// BSONType::Object); an array is value.Array (not *Document), so it is NOT an object → the 40390/40400 error.
func isObjectVal(v value.Value) bool {
	_, ok := v.(*value.Document)
	return ok
}

// isValidPairArray reports whether $arrayToObject SUCCEEDS on a value — a FAITHFUL mirror of arrayToObjectExpr.Eval
// + arrayToObjectPair's success path (internal/expr/object.go): the value must be an array; an empty array → {}
// (success); otherwise the FIRST element fixes the format (a 2-array vs a {k,v} object) and EVERY element must be
// a well-formed pair under that format (a size-2 array with a string non-embedded-null key, or an object with
// exactly the non-missing keys 'k' (string, non-embedded-null) and 'v' (present)). Any deviation → an eval error,
// so it is NOT in this success region.
func isValidPairArray(v value.Value) bool {
	arr, ok := v.(value.Array)
	if !ok {
		return false
	}
	if len(arr) == 0 {
		return true // empty array → empty document (a success)
	}
	var arrayFormat bool
	switch arr[0].(type) {
	case value.Array:
		arrayFormat = true
	case *value.Document:
		arrayFormat = false
	default:
		return false // first element neither array nor object → 40398
	}
	for _, elem := range arr {
		if !isValidPair(elem, arrayFormat) {
			return false
		}
	}
	return true
}

// isValidPair mirrors arrayToObjectPair's success path for one element under the established format.
func isValidPair(elem value.Value, arrayFormat bool) bool {
	if arrayFormat {
		pair, ok := elem.(value.Array)
		if !ok || len(pair) != 2 {
			return false
		}
		key, ok := pair[0].(value.Str)
		if !ok {
			return false
		}
		return strings.IndexByte(string(key), 0) < 0
	}
	obj, ok := elem.(*value.Document)
	if !ok {
		return false
	}
	n := 0
	for _, fv := range obj.All() {
		if !value.IsMissing(fv) {
			n++
		}
	}
	if n != 2 {
		return false
	}
	k, hasK := obj.Get("k")
	val, hasV := obj.Get("v")
	if !hasK || !hasV || value.IsMissing(k) || value.IsMissing(val) {
		return false
	}
	key, ok := k.(value.Str)
	if !ok {
		return false
	}
	return strings.IndexByte(string(key), 0) < 0
}

// genObjScalarV draws a simple pair/field value — int/string/bool/null. The region runs characterize the INPUT
// shape (document / array-of-pairs), not value richness (the agreement run roams the full scalar space via
// genGroupScalar/genConst), so a small byte-stable, logical-stable set suffices (no NaN/Inf — a non-finite double
// passes through unchanged but is needless noise here).
func genObjScalarV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 3).Draw(t, "objsc") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "objsci"))
	case 1:
		return value.Str(rapid.SampledFrom([]string{"", "p", "qq"}).Draw(t, "objscs"))
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "objscb"))
	default:
		return value.Null{}
	}
}

// The object per-region operand SOURCES — hermetic, derived into the differential corpus by regionFieldDoc and
// asserted in-Domain by the generator⊆Domain honesty meta-test (docs/design/domain-algebra.md §5).

// genObjectV draws a document operand — the $objectToArray success region and (with genObjectOrNullishV) the
// $mergeObjects success region.
func genObjectV(t *rapid.T) value.Value {
	d := value.NewDocument()
	keys := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a", "b", "c", "x", "y"}), 0, 4, rapid.ID[string]).Draw(t, "objk")
	for _, k := range keys {
		d.Set(k, genObjScalarV(t))
	}
	return d
}

// genObjectOrNullishV draws the $mergeObjects "object-or-nullish" success region's operand — a document OR a
// nullish (a lone nullish argument is SKIPPED → {}, a SUCCESS, not null), so nullish folds into success.
func genObjectOrNullishV(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "oon") == 0 {
		return genStrNullishV(t)
	}
	return genObjectV(t)
}

// genNonObjectV draws the document-input ops' "non-object error" operand — a non-document, non-nullish value (an
// int/double, a string, a bool, an ARRAY (not a document), or a Datetime) → 40390 ($objectToArray) / 40400
// ($mergeObjects). value.Undefined is NOT drawn: it is nullish (operandKind → OperandNullish, mirroring prod
// isNullish), so it belongs to the null region, not this error region.
func genNonObjectV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "nonobj") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "noi"))
	case 1:
		return value.Str(rapid.SampledFrom([]string{"", "x", "abc"}).Draw(t, "nos"))
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "nob"))
	case 3:
		return value.Double(genFloat(t))
	case 4:
		return value.Array{value.Int32(1)} // an array is NOT a document → error (both ops)
	default:
		return value.Datetime(rapid.Int64().Draw(t, "nod"))
	}
}

// genValidPairArrayV draws the $arrayToObject "valid-pairs" success region's operand — a consistent-format array
// of 0-4 well-formed pairs (all [key,val] arrays OR all {k,v} objects; an empty array → {}). The reconstructed
// document is compared logicalOrdered (server-built field order).
func genValidPairArrayV(t *rapid.T) value.Value {
	arrayFormat := rapid.Bool().Draw(t, "vpaf")
	n := rapid.IntRange(0, 4).Draw(t, "vpan")
	arr := value.Array{}
	for range n {
		k := rapid.SampledFrom([]string{"a", "b", "c", "x", "y"}).Draw(t, "vpak")
		val := genObjScalarV(t)
		if arrayFormat {
			arr = append(arr, value.Array{value.Str(k), val})
		} else {
			d := value.NewDocument()
			d.Set("k", value.Str(k))
			d.Set("v", val)
			arr = append(arr, d)
		}
	}
	return arr
}

// genArrayToObjectErrV draws the $arrayToObject "invalid error" region's operand — a non-array OR an
// array of malformed pairs, non-nullish: a non-array (int/string/document → 40386), an array whose first element
// is a scalar (→ 40398), or an array of size-3 arrays (→ 40397). Each makes BOTH backends reject with the same
// code (moncko mirrors mongod's classic codes). The full malformation sweep (inconsistent format, non-string key,
// object-format variants) rides the agreement run; this source draws a representative, byte-proven subset.
func genArrayToObjectErrV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "a2oerr") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "a2oi")) // non-array → 40386
	case 1:
		return value.Str("x") // non-array → 40386
	case 2:
		d := value.NewDocument()
		d.Set("k", value.Str("a"))
		return d // a document is non-array → 40386
	case 3:
		return value.Array{value.Int32(5)} // first element a scalar → 40398
	default:
		return value.Array{value.Array{value.Str("a"), value.Int32(1), value.Int32(2)}} // size-3 array → 40397
	}
}

// genObjectInputV roams the document-input ops' whole operand domain for the §8 coverage proof — a document (the
// success region, and $mergeObjects' object-or-nullish), nullish ($objectToArray's null / $mergeObjects' success),
// and a non-object (the error region) — so every sampled operand is claimed by exactly one region in each atom's
// partition.
func genObjectInputV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "objcov") {
	case 0:
		return genObjectV(t)
	case 1:
		return genStrNullishV(t)
	default:
		return genNonObjectV(t)
	}
}

// genArrayToObjectCovV roams $arrayToObject's whole operand domain for the §8 coverage proof — a valid pair array
// (success), nullish (null), and an invalid input (error).
func genArrayToObjectCovV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 2).Draw(t, "a2ocov") {
	case 0:
		return genValidPairArrayV(t)
	case 1:
		return genStrNullishV(t)
	default:
		return genArrayToObjectErrV(t)
	}
}
