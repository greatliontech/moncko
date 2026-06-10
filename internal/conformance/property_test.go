package conformance

import (
	"bytes"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"pgregory.net/rapid"
)

// TestCompareIsTotalOrder checks value.Compare is a total order over generated values (including
// Missing): reflexive, antisymmetric (by sign), and transitive. No oracle needed — these are
// internal invariants of the comparator. rapid shrinks any violation to a minimal triple.
func TestCompareIsTotalOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := rapid.OneOf(genValue(3), rapid.Just(value.Value(value.Missing{})))
		a := g.Draw(t, "a")
		b := g.Draw(t, "b")
		c := g.Draw(t, "c")

		if value.Compare(a, a) != 0 {
			t.Fatalf("not reflexive: Compare(a,a)=%d, a=%#v", value.Compare(a, a), a)
		}
		if sgn(value.Compare(a, b)) != -sgn(value.Compare(b, a)) {
			t.Fatalf("not antisymmetric: Compare(a,b)=%d Compare(b,a)=%d\n a=%#v\n b=%#v",
				value.Compare(a, b), value.Compare(b, a), a, b)
		}
		if value.Compare(a, b) <= 0 && value.Compare(b, c) <= 0 && value.Compare(a, c) > 0 {
			t.Fatalf("not transitive: a<=b<=c but a>c\n a=%#v\n b=%#v\n c=%#v", a, b, c)
		}
	})
}

// TestValueRoundTrip checks the codec is a byte-stable round-trip: decoding a document's BSON and
// re-encoding it reproduces the same bytes (ToRaw∘FromRaw∘ToRaw == ToRaw). This is the value-model
// half of the §2.1 byte-faithfulness invariant. No oracle needed.
func TestValueRoundTrip(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		d := genDocument(3).Draw(t, "doc")
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatalf("ToRaw: %v", err)
		}
		d2, err := value.FromRaw(raw)
		if err != nil {
			t.Fatalf("FromRaw: %v", err)
		}
		raw2, err := d2.ToRaw()
		if err != nil {
			t.Fatalf("ToRaw (re-encode): %v", err)
		}
		if !bytes.Equal(raw, raw2) {
			t.Fatalf("round-trip not byte-stable:\n in:  %x\n out: %x", []byte(raw), []byte(raw2))
		}
	})
}

func sgn(x int) int {
	switch {
	case x < 0:
		return -1
	case x > 0:
		return 1
	default:
		return 0
	}
}
