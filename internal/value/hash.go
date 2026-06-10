package value

import (
	"crypto/md5"
	"encoding/binary"
	"hash"
	"math"
	"math/big"
	"strconv"
)

// HashIndexKey computes mongod's BSONElementHasher::hash64 of v with the default seed 0 (MongoDB 8.0)
// — the int64 that backs $toHashedIndexKey and hashed indexes / hashed shard keys. The element hashed
// is BSON("" << v): v is wrapped in a one-field document with an empty field name, then for that
// element (and recursively for any sub-element) the canonical type, optional field name, and value are
// fed to MD5, preceded by the little-endian int32 seed. The low 8 bytes of the 16-byte digest, read
// little-endian, are the result.
//
// Numeric types are squashed to a 64-bit int via safeNumberLongForHash, so NumberInt(4), NumberLong(4),
// NumberDouble(4.1), and NumberDecimal("4") all hash identically (the truncate-toward-zero squash mongod
// relies on so a hashed index/shard key routes equal-canonical-type numbers to the same bucket). A
// Missing input hashes as Null (mongod maps a missing Value to BSONNULL before hashing).
func HashIndexKey(v Value) int64 {
	if IsMissing(v) {
		v = Null{}
	}
	h := md5.New()
	var seed [4]byte // DEFAULT_HASH_SEED = 0, written as a little-endian int32 (Hasher::addSeed)
	h.Write(seed[:])
	recursiveHash(h, "", v, false)
	sum := h.Sum(nil)
	return int64(binary.LittleEndian.Uint64(sum[:8]))
}

// recursiveHash is a faithful port of mongod's recursiveHash (MongoDB 8.0): it writes the element's canonical
// type (little-endian int32), then — when includeFieldName — the field name plus its terminating null
// (BSONElement::fieldNameSize is nameLen+1), then the value: a number squashed to an int64, an
// object/array/codeWScope's children followed by the EOO terminator, or the raw BSON value bytes.
func recursiveHash(h hash.Hash, fieldName string, v Value, includeFieldName bool) {
	var ctb [4]byte
	binary.LittleEndian.PutUint32(ctb[:], uint32(int32(v.Type().CanonicalRank())))
	h.Write(ctb[:])

	if includeFieldName {
		h.Write([]byte(fieldName))
		h.Write([]byte{0}) // fieldNameSize includes the terminating null
	}

	switch x := v.(type) {
	case Int32, Int64, Double, Decimal:
		var nb [8]byte
		binary.LittleEndian.PutUint64(nb[:], uint64(safeNumberLongForHash(v)))
		h.Write(nb[:])
	case *Document:
		for _, f := range x.fields {
			if IsMissing(f.val) {
				continue // tombstone: dropped on serialization (ToRaw), so not hashed
			}
			recursiveHash(h, f.key, f.val, true)
		}
		writeEOO(h)
	case Array:
		for i, e := range x {
			if IsMissing(e) {
				e = Null{} // a missing array slot serializes as null
			}
			recursiveHash(h, strconv.Itoa(i), e, true)
		}
		writeEOO(h)
	case CodeWScope:
		// CodeWScope value layout is [int32 total][int32 codeLen][code bytes incl null][scope doc]; the
		// hasher adds the code bytes INCLUDING the trailing null (codeWScopeCodeLen), then the scope's
		// elements, then the scope's EOO terminator.
		h.Write([]byte(x.Code))
		h.Write([]byte{0})
		for _, f := range x.Scope.fields {
			if IsMissing(f.val) {
				continue
			}
			recursiveHash(h, f.key, f.val, true)
		}
		writeEOO(h)
	default:
		// Any other scalar hashes its raw BSON value bytes (BSONElement::value()/valuesize()). The
		// canonical encoder yields exactly those: appendValue(nil,"",v) is [type][\0][value...], so the
		// value part is elem[2:]. appendValue cannot fail for these scalar kinds.
		elem, _ := appendValue(nil, "", v)
		h.Write(elem[2:])
	}
}

// writeEOO appends the trailing EOO element a sub-object contributes to the hash: its canonical type is
// 0 and BSONObjIterator::moreWithEOO yields it with a zero-length field name and zero-length value
// (kFixedSizes[EOO]=1 → valuesize 0), so only the 4-byte little-endian canonical type is written.
func writeEOO(h hash.Hash) { h.Write([]byte{0, 0, 0, 0}) }

// safeNumberLongForHash ports BSONElement::safeNumberLongForHash (MongoDB 8.0): the int64 a numeric
// element squashes to for hashing. Int/Long are exact; Double and Decimal clamp out-of-range / NaN.
func safeNumberLongForHash(v Value) int64 {
	switch x := v.(type) {
	case Int32:
		return int64(x)
	case Int64:
		return int64(x)
	case Double:
		return safeDoubleToLongForHash(float64(x))
	case Decimal:
		return safeDecimalToLongForHash(x)
	}
	panic("value: safeNumberLongForHash on a non-number")
}

// twoPow63 is 2^63 as a float64 (mongod's kLongLongMaxPlusOneAsDouble = scalbn(1, 63)); negTwoPow63 is
// -2^63, which is exactly representable as a double and equals int64's minimum.
const (
	twoPow63    = 9223372036854775808.0
	negTwoPow63 = -9223372036854775808.0
)

// safeDoubleToLongForHash ports safeNumberLongForHash's NumberDouble path: it preserves the historical
// edge case that the double 2^63 maps to -2^63 (rather than clamping to int64 max), then applies
// safeNumberLong — NaN→0, >2^63 (or +Inf)→max, <-2^63 (or -Inf)→min, else truncation toward zero.
func safeDoubleToLongForHash(f float64) int64 {
	if f == twoPow63 { // the historical 2^63 special case → int64 min
		return math.MinInt64
	}
	if math.IsNaN(f) {
		return 0
	}
	if !(f < twoPow63) { // f > 2^63 or +Inf
		return math.MaxInt64
	}
	if f < negTwoPow63 { // f < -2^63 or -Inf
		return math.MinInt64
	}
	return int64(f) // -2^63 <= f < 2^63: truncate toward zero
}

// safeDecimalToLongForHash ports safeNumberLong's NumberDecimal path: NaN→0, clamp to int64 bounds via
// the exact decimal comparison mongod's isGreater/isLess use, else Decimal128::toLong (round ties to
// even, the default rounding mode). ±Inf clamp through compareDecimalToInt64's infinity handling.
func safeDecimalToLongForHash(d Decimal) int64 {
	if d.IsNaN() {
		return 0
	}
	if compareDecimalToInt64(d, math.MaxInt64) > 0 { // d.isGreater(Decimal128(int64max))
		return math.MaxInt64
	}
	if compareDecimalToInt64(d, math.MinInt64) < 0 { // d.isLess(Decimal128(int64min))
		return math.MinInt64
	}
	return d.toLongTiesToEven()
}

// toLongTiesToEven rounds a FINITE, in-int64-range decimal to the nearest integer with ties to even —
// Decimal128::toLong's default rounding. The exact rational (d.rat) is split by Euclidean division into
// a floor quotient and a non-negative remainder; the remainder vs half the denominator decides the
// direction, with an exact half rounded toward the even quotient.
func (d Decimal) toLongTiesToEven() int64 {
	r := d.rat()
	q := new(big.Int)
	rem := new(big.Int)
	q.DivMod(r.Num(), r.Denom(), rem) // q = floor(num/denom); 0 <= rem < denom
	switch new(big.Int).Lsh(rem, 1).Cmp(r.Denom()) {
	case -1: // 2*rem < denom: fractional part < 0.5 → floor
	case 1: // 2*rem > denom: fractional part > 0.5 → ceil
		q.Add(q, big.NewInt(1))
	default: // exactly 0.5: round to the even neighbour
		if q.Bit(0) == 1 {
			q.Add(q, big.NewInt(1))
		}
	}
	return q.Int64()
}
