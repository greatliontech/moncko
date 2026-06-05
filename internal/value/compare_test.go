package value

import (
	"math"
	"testing"
)

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// TestCompareOrder pins the cross-type canonical order and value-equality semantics — the corners
// the POC had to discover, here asserted against the r8.0.23 Value::compare port. Each case is
// (a, b, want) with want = sign(Compare(a,b)); the reverse is asserted to be -want.
func TestCompareOrder(t *testing.T) {
	doc := func(kv ...any) *Document {
		d := NewDocument()
		for i := 0; i < len(kv); i += 2 {
			d.fields = append(d.fields, field{kv[i].(string), kv[i+1].(Value)})
		}
		return d
	}
	cases := []struct {
		name string
		a, b Value
		want int
	}{
		// cross-type rank
		{"minkey < null", MinKey{}, Null{}, -1},
		{"undefined < null", Undefined{}, Null{}, -1},
		{"missing == undefined", Missing{}, Undefined{}, 0},
		{"missing < null", Missing{}, Null{}, -1},
		{"number < string", Int32(5), Str("a"), -1},
		{"string < object", Str("z"), doc(), -1},
		{"object < array", doc(), Array{}, -1},
		{"array < bindata", Array{}, Binary{}, -1},
		{"bool < date", Bool(true), Datetime(0), -1},
		{"date < timestamp", Datetime(0), Timestamp{}, -1},
		{"anything < maxkey", CodeWScope{Scope: NewDocument()}, MaxKey{}, -1},
		// numeric cross-type (precision)
		{"int==long", Int32(5), Int64(5), 0},
		{"int==double", Int32(5), Double(5), 0},
		{"long==double", Int64(5), Double(5), 0},
		{"long>double beyond 2^53", Int64((1 << 53) + 1), Double(float64(int64(1) << 53)), 1},
		{"double<long beyond 2^53", Double(float64(int64(1) << 53)), Int64((1 << 53) + 1), -1},
		{"NaN < 1.0", Double(math.NaN()), Double(1), -1},
		{"NaN == NaN", Double(math.NaN()), Double(math.NaN()), 0},
		{"NaN < int", Double(math.NaN()), Int64(0), -1},
		// string class: Symbol ≡ String by content
		{"str == symbol same content", Str("abc"), Symbol("abc"), 0},
		{"str < symbol by content", Str("abc"), Symbol("abd"), -1},
		// bool, objectid, bindata
		{"false < true", Bool(false), Bool(true), -1},
		{"oid byte order", ObjectID{0, 0, 1}, ObjectID{0, 0, 2}, -1},
		{"bindata length first", Binary{0, []byte{1, 2}}, Binary{0, []byte{1, 2, 3}}, -1},
		{"bindata subtype after length", Binary{0, []byte{9}}, Binary{2, []byte{1}}, -1},
		{"subtype2 length includes legacy prefix", Binary{2, []byte{}}, Binary{0, []byte{1, 2, 3}}, 1},
		{"subtype2 equal adjusted length compares subtype", Binary{2, []byte{1}}, Binary{0, []byte{1, 2, 3, 4, 5}}, 1},
		// array element-wise + prefix
		{"array elementwise", Array{Int32(1), Int32(2)}, Array{Int32(1), Int32(3)}, -1},
		{"array prefix shorter first", Array{Int32(1)}, Array{Int32(1), Int32(0)}, -1},
		// document: type-before-name, then name, then value, then prefix
		{"doc value-type before name", doc("b", Int32(1)), doc("a", Str("x")), -1}, // number(b) < string(a) by TYPE
		{"doc name when same type", doc("a", Int32(1)), doc("b", Int32(1)), -1},
		{"doc value when same name+type", doc("a", Int32(1)), doc("a", Int32(2)), -1},
		{"doc prefix shorter first", doc("a", Int32(1)), doc("a", Int32(1), "b", Int32(0)), -1},
		// tombstones are skipped in document comparison
		{"doc tombstone ignored", doc("a", Int32(1), "z", Missing{}), doc("a", Int32(1)), 0},
		// regex pattern then options
		{"regex pattern first", Regex{"a", "i"}, Regex{"b", ""}, -1},
		{"regex options when pattern equal", Regex{"a", "i"}, Regex{"a", "x"}, -1},
		// dbpointer: ns LENGTH then id (mongo quirk — not ns content)
		{"dbpointer ns length", DBPointer{"aa", ObjectID{}}, DBPointer{"b", ObjectID{}}, 1},
		{"dbpointer id when ns len equal", DBPointer{"zz", ObjectID{1}}, DBPointer{"aa", ObjectID{2}}, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sign(Compare(c.a, c.b)); got != c.want {
				t.Errorf("Compare(%T,%T) sign = %d, want %d", c.a, c.b, got, c.want)
			}
			if got := sign(Compare(c.b, c.a)); got != -c.want {
				t.Errorf("reverse Compare(%T,%T) sign = %d, want %d", c.b, c.a, got, -c.want)
			}
			if Equal(c.a, c.b) != (c.want == 0) {
				t.Errorf("Equal(%T,%T) = %v, want %v", c.a, c.b, Equal(c.a, c.b), c.want == 0)
			}
		})
	}
}
