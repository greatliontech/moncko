package value

import "go.mongodb.org/mongo-driver/v2/bson"

// CoerceToBool is mongo's Value::coerceToBool (the truthiness used by $cond/$and/$or/$not and $expr):
// false, numeric zero, Null, Missing, and Undefined are false; everything else — any non-zero number
// (NaN is non-zero → true), any string, document, array, date, ObjectID, etc. — is true.
func CoerceToBool(v Value) bool {
	switch x := v.(type) {
	case Bool:
		return bool(x)
	case Missing, Null, Undefined:
		return false
	case Int32:
		return x != 0
	case Int64:
		return x != 0
	case Double:
		return x != 0 // NaN != 0 is true, matching mongo (NaN is truthy)
	case Decimal:
		return Compare(x, decimalZero) != 0 // exact; NaN compares unequal to 0 → truthy
	default:
		return true
	}
}

var decimalZero = func() Decimal {
	d, err := bson.ParseDecimal128("0")
	if err != nil {
		panic(err)
	}
	h, l := d.GetBytes()
	return Decimal{H: h, L: l}
}()
