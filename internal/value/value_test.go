package value

import "testing"

// allKinds is every concrete Value kind, used to assert each implements the sealed interface and
// reports the expected BSON type.
var allKinds = []struct {
	v    Value
	want Type
}{
	{Missing{}, typeMissing},
	{Null{}, TypeNull},
	{Undefined{}, TypeUndefined},
	{MinKey{}, TypeMinKey},
	{MaxKey{}, TypeMaxKey},
	{Int32(0), TypeInt32},
	{Int64(0), TypeInt64},
	{Double(0), TypeDouble},
	{Str(""), TypeString},
	{Symbol(""), TypeSymbol},
	{JavaScript(""), TypeJavaScript},
	{Bool(false), TypeBool},
	{ObjectID{}, TypeObjectID},
	{Datetime(0), TypeDate},
	{Timestamp{}, TypeTimestamp},
	{Binary{}, TypeBinData},
	{Regex{}, TypeRegex},
	{DBPointer{}, TypeDBPointer},
	{CodeWScope{}, TypeCodeWScope},
	{Array{}, TypeArray},
	{NewDocument(), TypeObject},
}

func TestKindTypes(t *testing.T) {
	for _, c := range allKinds {
		if got := c.v.Type(); got != c.want {
			t.Errorf("%T.Type() = %d, want %d", c.v, got, c.want)
		}
	}
}

func TestIsMissing(t *testing.T) {
	if !IsMissing(Missing{}) {
		t.Error("IsMissing(Missing{}) = false")
	}
	for _, v := range []Value{Null{}, Int32(0), Str(""), Array{}} {
		if IsMissing(v) {
			t.Errorf("IsMissing(%T) = true", v)
		}
	}
}

// TestCanonicalRank pins MongoDB's canonical sort order (bsontypes.h r8.0.23): same-rank groups
// (numbers; String/Symbol) and the strict ordering of the rest, MinKey lowest, MaxKey highest.
func TestCanonicalRank(t *testing.T) {
	// numeric types share a rank; String and Symbol share a rank.
	for _, n := range []Type{TypeDouble, TypeInt32, TypeInt64, TypeDecimal128} {
		if n.CanonicalRank() != TypeInt32.CanonicalRank() {
			t.Errorf("%s rank %d != int rank %d", n.Name(), n.CanonicalRank(), TypeInt32.CanonicalRank())
		}
	}
	if TypeString.CanonicalRank() != TypeSymbol.CanonicalRank() {
		t.Error("String and Symbol must share a canonical rank")
	}

	// The strict canonical order (one representative per rank), low → high.
	order := []Type{
		TypeMinKey, TypeUndefined, TypeNull, TypeInt32, TypeString, TypeObject, TypeArray,
		TypeBinData, TypeObjectID, TypeBool, TypeDate, TypeTimestamp, TypeRegex, TypeDBPointer,
		TypeJavaScript, TypeCodeWScope, TypeMaxKey,
	}
	for i := 1; i < len(order); i++ {
		if order[i-1].CanonicalRank() >= order[i].CanonicalRank() {
			t.Errorf("canonical order broken: %s(%d) !< %s(%d)",
				order[i-1].Name(), order[i-1].CanonicalRank(), order[i].Name(), order[i].CanonicalRank())
		}
	}
}
