package command

import (
	"math"
	"math/big"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// nsOf builds the "db.coll" namespace from a command body: the $db field and the command's
// collection argument (the value of the command-name field, e.g. find: "coll").
func nsOf(body bson.Raw, cmdField string) string {
	return strVal(body, "$db") + "." + strVal(body, cmdField)
}

func strVal(body bson.Raw, key string) string {
	if s, ok := body.Lookup(key).StringValueOK(); ok {
		return s
	}
	return ""
}

// subDoc returns the embedded document at key, or nil if absent / not a document.
func subDoc(body bson.Raw, key string) bson.Raw {
	rv := body.Lookup(key)
	if rv.Type == bson.TypeEmbeddedDocument {
		if d, ok := rv.DocumentOK(); ok {
			return bson.Raw(d)
		}
	}
	return nil
}

// present reports whether key exists in body.
func present(body bson.Raw, key string) bool {
	_, err := body.LookupErr(key)
	return err == nil
}

// rawArray reads rv as a BSON array and returns its elements as raw documents (each element decoded as
// bson.Raw); nil when rv is not an array. The caller validates element shape.
func rawArray(rv bson.RawValue) []bson.Raw {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil
	}
	out := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		if d, ok := e.Value().DocumentOK(); ok {
			out = append(out, bson.Raw(d))
		}
	}
	return out
}

// intArg reads key as an integral int64 command argument. Missing is not an error; wrong-type,
// non-integral, and out-of-range values are parse errors rather than silent zero/absent values.
func intArg(body bson.Raw, key string) (int64, bool, error) {
	rv, err := body.LookupErr(key)
	if err != nil {
		return 0, false, nil
	}
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32()), true, nil
	case bson.TypeInt64:
		return rv.Int64(), true, nil
	case bson.TypeDouble:
		d := rv.Double()
		const maxInt64PlusOne = 9223372036854775808.0
		if math.IsNaN(d) || math.IsInf(d, 0) || math.Trunc(d) != d || d < float64(math.MinInt64) || d >= maxInt64PlusOne {
			return 0, true, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be an integral 64-bit value", key)
		}
		return int64(d), true, nil
	default:
		return 0, true, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be an integral 64-bit value", key)
	}
}

// safeInt64Arg reads MongoDB 8.0's safeInt64: any BSON numeric value coerced to a long
// (the safeNumberLong coercion). Missing is not an error.
func safeInt64Arg(body bson.Raw, key string) (int64, bool, error) {
	rv, err := body.LookupErr(key)
	if err != nil {
		return 0, false, nil
	}
	if !rv.IsNumber() {
		return 0, true, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be a numeric 64-bit value", key)
	}
	return safeNumberLong(rv), true, nil
}

func nonNegativeSafeInt64Arg(body bson.Raw, key string) (int64, bool, error) {
	n, ok, err := safeInt64Arg(body, key)
	if err != nil || !ok {
		return n, ok, err
	}
	if n < 0 {
		return 0, true, mongoerr.Newf(mongoerr.CodeBadValue, "BSON field '%s' must be greater than or equal to 0", key)
	}
	return n, true, nil
}

func safeNumberLong(rv bson.RawValue) int64 {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32())
	case bson.TypeInt64:
		return rv.Int64()
	case bson.TypeDouble:
		d := rv.Double()
		const maxInt64PlusOne = 9223372036854775808.0
		if math.IsNaN(d) {
			return 0
		}
		if d >= maxInt64PlusOne || math.IsInf(d, 1) {
			return math.MaxInt64
		}
		if d < float64(math.MinInt64) || math.IsInf(d, -1) {
			return math.MinInt64
		}
		return int64(d)
	case bson.TypeDecimal128:
		return safeDecimalLong(rv.Decimal128())
	default:
		return 0
	}
}

func safeDecimalLong(d bson.Decimal128) int64 {
	switch d.String() {
	case "NaN":
		return 0
	case "Infinity":
		return math.MaxInt64
	case "-Infinity":
		return math.MinInt64
	}
	bi, exp, err := d.BigInt()
	if err != nil {
		return 0
	}
	pow := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(exp))), nil)
	if exp >= 0 {
		bi.Mul(bi, pow)
	} else {
		bi.Quo(bi, pow)
	}
	max := big.NewInt(math.MaxInt64)
	min := big.NewInt(math.MinInt64)
	if bi.Cmp(max) > 0 {
		return math.MaxInt64
	}
	if bi.Cmp(min) < 0 {
		return math.MinInt64
	}
	return bi.Int64()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func boolArg(body bson.Raw, key string) (bool, bool, error) {
	rv, err := body.LookupErr(key)
	if err != nil {
		return false, false, nil
	}
	b, ok := rv.BooleanOK()
	if !ok {
		return false, true, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '%s' must be a bool", key)
	}
	return b, true, nil
}

// boolDefault reads key as a bool, returning def if absent.
func boolDefault(body bson.Raw, key string, def bool) bool {
	if b, ok := body.Lookup(key).BooleanOK(); ok {
		return b
	}
	return def
}

// int64Slice reads key as an array of int64 cursor ids (int64/int32), skipping non-numeric elements.
func int64Slice(body bson.Raw, key string) []int64 {
	arr, ok := body.Lookup(key).ArrayOK()
	if !ok {
		return nil
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil
	}
	out := make([]int64, 0, len(elems))
	for _, e := range elems {
		switch v := e.Value(); v.Type {
		case bson.TypeInt64:
			out = append(out, v.Int64())
		case bson.TypeInt32:
			out = append(out, int64(v.Int32()))
		}
	}
	return out
}
