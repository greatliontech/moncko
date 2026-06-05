package value

import (
	"bytes"
	"cmp"
	"math"
)

// Compare returns -1, 0, or +1 for a<b, a==b, a>b in MongoDB's canonical total order — a faithful
// port of Value::compare (r8.0.23 src/mongo/db/exec/document_value/value.cpp). Cross-type comparison
// uses the canonical rank (Type.CanonicalRank); within a rank each kind has its own rule. String
// comparison is binary — no collation, mongo's default.
//
// Ordered leaves use the stdlib cmp.Compare, whose float semantics match mongo's compareDoubles
// exactly (NaN sorts below every non-NaN, NaN==NaN, -0.0==0.0); only the precise long-vs-double rule
// (compareLongToDouble) and the boolean order need bespoke code.
func Compare(a, b Value) int {
	at, bt := a.Type(), b.Type()
	if at != bt {
		if r := cmp.Compare(at.CanonicalRank(), bt.CanonicalRank()); r != 0 {
			return r // different canonical rank → ordered by rank
		}
		// same rank, different BSON type (int/long/double, or String/Symbol) → fall through
	}
	switch x := a.(type) {
	case Missing, Null, Undefined, MinKey, MaxKey:
		return 0 // valueless kinds: equal within their rank
	case Bool:
		return compareBools(bool(x), bool(b.(Bool)))
	case Int32, Int64, Double, Decimal:
		return compareNumbers(a, b)
	case Str, Symbol:
		return cmp.Compare(stringContent(a), stringContent(b)) // String≡Symbol by content
	case JavaScript:
		return cmp.Compare(string(x), string(b.(JavaScript)))
	case ObjectID:
		y := b.(ObjectID)
		return bytes.Compare(x[:], y[:])
	case Datetime:
		return cmp.Compare(int64(x), int64(b.(Datetime)))
	case Timestamp:
		return cmp.Compare(tsU64(x), tsU64(b.(Timestamp)))
	case Array:
		return compareArrays(x, b.(Array))
	case *Document:
		return compareDocuments(x, b.(*Document))
	case Binary:
		return compareBinary(x, b.(Binary))
	case Regex:
		y := b.(Regex)
		if r := cmp.Compare(x.Pattern, y.Pattern); r != 0 {
			return r
		}
		return cmp.Compare(x.Options, y.Options)
	case DBPointer:
		y := b.(DBPointer)
		if r := cmp.Compare(len(x.Namespace), len(y.Namespace)); r != 0 { // mongo: ns LENGTH, not content
			return r
		}
		return bytes.Compare(x.ID[:], y.ID[:])
	case CodeWScope:
		y := b.(CodeWScope)
		if r := cmp.Compare(x.Code, y.Code); r != 0 {
			return r
		}
		return compareDocuments(x.Scope, y.Scope)
	default:
		panic("value: Compare on unhandled kind")
	}
}

// Equal reports MongoDB value equality (Compare == 0): numbers compare across int/long/double,
// String≡Symbol by content, NaN==NaN. The query null/missing rule ({f:null} also matching a missing
// field) is a matcher-layer rule, NOT value equality — Equal(Missing{}, Null{}) is false.
func Equal(a, b Value) bool { return Compare(a, b) == 0 }

// compareNumbers compares two numeric values across int32/int64/double/decimal precisely (mongo:
// ints convert to the rhs type; long-vs-double uses the precise compareLongToDouble; decimal cases
// are in decimal.go, exact via math/big with NaN/±Inf rules).
func compareNumbers(a, b Value) int {
	switch x := a.(type) {
	case Int32:
		switch y := b.(type) {
		case Int32:
			return cmp.Compare(int32(x), int32(y))
		case Int64:
			return cmp.Compare(int64(x), int64(y))
		case Double:
			return cmp.Compare(float64(x), float64(y))
		case Decimal:
			return -compareDecimalToInt64(y, int64(x))
		}
	case Int64:
		switch y := b.(type) {
		case Int32:
			return cmp.Compare(int64(x), int64(y))
		case Int64:
			return cmp.Compare(int64(x), int64(y))
		case Double:
			return compareLongToDouble(int64(x), float64(y))
		case Decimal:
			return -compareDecimalToInt64(y, int64(x))
		}
	case Double:
		switch y := b.(type) {
		case Int32:
			return cmp.Compare(float64(x), float64(y))
		case Int64:
			return -compareLongToDouble(int64(y), float64(x))
		case Double:
			return cmp.Compare(float64(x), float64(y))
		case Decimal:
			return -compareDecimalToDouble(y, float64(x))
		}
	case Decimal:
		switch y := b.(type) {
		case Int32:
			return compareDecimalToInt64(x, int64(y))
		case Int64:
			return compareDecimalToInt64(x, int64(y))
		case Double:
			return compareDecimalToDouble(x, float64(y))
		case Decimal:
			return compareDecimals(x, y)
		}
	}
	panic("value: compareNumbers on non-numeric kind")
}

// compareLongToDouble ports compare_numbers.h (r8.0.23): precise beyond 2^53, where naive
// float64(long) would lose bits. All longs sort above NaN. Leaves use cmp.Compare (whose float NaN
// order matches mongo's).
func compareLongToDouble(l int64, r float64) int {
	if math.IsNaN(r) {
		return 1 // all longs > NaN
	}
	const precise = int64(1) << 53 // |long| ≤ 2^53 is exactly representable as a double
	if l >= -precise && l <= precise {
		return cmp.Compare(float64(l), r)
	}
	bound := -float64(math.MinInt64) // +2^63: doubles beyond the long range are strictly outside it
	if r >= bound {
		return -1
	}
	if r < -bound {
		return 1
	}
	// r's integer part fits in a long; a fractional part can't flip the large-magnitude result.
	return cmp.Compare(l, int64(r))
}

func compareArrays(l, r Array) int {
	n := min(len(l), len(r))
	for i := 0; i < n; i++ {
		if c := Compare(l[i], r[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(l), len(r)) // a prefix sorts before the longer array
}

// compareDocuments ports Document::compare (r8.0.23): per field in order, compare the value's
// canonical TYPE first (the BSONObj::woCompare nuance — type before name), then the field NAME, then
// the value; a shorter document (a prefix) sorts first. Tombstones (Missing-valued fields) are
// skipped — they hold a position in the order but are not part of the document's value.
func compareDocuments(l, r *Document) int {
	li, ri := nextField(l, 0), nextField(r, 0)
	for {
		lEnd, rEnd := li >= len(l.fields), ri >= len(r.fields)
		switch {
		case lEnd && rEnd:
			return 0
		case lEnd:
			return -1
		case rEnd:
			return 1
		}
		lf, rf := l.fields[li], r.fields[ri]
		if lf.val.Type() != rf.val.Type() {
			if c := cmp.Compare(lf.val.Type().CanonicalRank(), rf.val.Type().CanonicalRank()); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(lf.key, rf.key); c != 0 {
			return c
		}
		if c := Compare(lf.val, rf.val); c != 0 {
			return c
		}
		li, ri = nextField(l, li+1), nextField(r, ri+1)
	}
}

// nextField returns the index of the first non-tombstone field at or after i.
func nextField(d *Document, i int) int {
	for i < len(d.fields) && IsMissing(d.fields[i].val) {
		i++
	}
	return i
}

// compareBinary: length, then subtype, then bytes (mongo memcmp semantics). For BinData subtype 2,
// mongod's length comparison includes the legacy inner 4-byte length prefix even though the Go driver
// exposes only the payload bytes.
func compareBinary(l, r Binary) int {
	if c := cmp.Compare(binaryCompareLen(l), binaryCompareLen(r)); c != 0 {
		return c
	}
	if c := cmp.Compare(l.Subtype, r.Subtype); c != 0 {
		return c
	}
	return bytes.Compare(l.Data, r.Data)
}

func binaryCompareLen(b Binary) int {
	if b.Subtype == 0x02 {
		return len(b.Data) + 4
	}
	return len(b.Data)
}

func stringContent(v Value) string {
	switch s := v.(type) {
	case Str:
		return string(s)
	case Symbol:
		return string(s)
	}
	panic("value: stringContent on non-string kind")
}

func tsU64(t Timestamp) uint64 { return uint64(t.T)<<32 | uint64(t.I) }

// compareBools: false < true (mongo compares the bool as an int).
func compareBools(l, r bool) int {
	switch {
	case l == r:
		return 0
	case !l:
		return -1
	default:
		return 1
	}
}
