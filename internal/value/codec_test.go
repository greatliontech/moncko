package value

import (
	"bytes"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// TestCodecRoundTripBytes: a BSON document built by the driver decodes into the value model and
// re-encodes byte-for-byte identically (canonical encodings — the driver Marshal and our bsoncore
// append are the same library).
func TestCodecRoundTripBytes(t *testing.T) {
	raw1, err := bson.Marshal(bson.D{
		{Key: "d", Value: 1.5},
		{Key: "s", Value: "hi"},
		{Key: "sub", Value: bson.D{{Key: "a", Value: int32(1)}}},
		{Key: "arr", Value: bson.A{int32(1), "x", true}},
		{Key: "b", Value: true},
		{Key: "i32", Value: int32(7)},
		{Key: "i64", Value: int64(9000000000)},
		{Key: "nul", Value: nil},
		{Key: "dt", Value: bson.DateTime(123456)},
		{Key: "oid", Value: bson.NewObjectID()},
		{Key: "bin", Value: bson.Binary{Subtype: 0x00, Data: []byte{1, 2, 3}}},
		{Key: "ts", Value: bson.Timestamp{T: 5, I: 6}},
		{Key: "re", Value: bson.Regex{Pattern: "a", Options: "i"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := FromRaw(raw1)
	if err != nil {
		t.Fatal(err)
	}
	raw2, err := doc.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Errorf("byte round-trip mismatch:\n raw1=%x\n raw2=%x", []byte(raw1), []byte(raw2))
	}
}

// TestCodecDecimal128RoundTrip: Decimal128 is supported — it decodes to a Decimal (raw bits) and
// re-encodes byte-for-byte.
func TestCodecDecimal128RoundTrip(t *testing.T) {
	d, err := bson.ParseDecimal128("1.50")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := bson.Marshal(bson.D{{Key: "x", Value: d}})
	doc, err := FromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := doc.Get("x")
	dec, ok := v.(Decimal)
	if !ok {
		t.Fatalf("decoded %T, want Decimal", v)
	}
	if h, l := d.GetBytes(); dec.H != h || dec.L != l {
		t.Errorf("decimal bits: got (%d,%d), want (%d,%d)", dec.H, dec.L, h, l)
	}
	raw2, _ := doc.ToRaw()
	if !bytes.Equal(raw, raw2) {
		t.Error("decimal byte round-trip mismatch")
	}
}

func TestCodecSubtype2BinaryRoundTrip(t *testing.T) {
	raw := bson.Raw(bsoncore.BuildDocumentFromElements(nil,
		bsoncore.AppendBinaryElement(nil, "bin", 0x02, []byte{1, 2, 3}),
	))
	doc, err := FromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("bin")
	bin, ok := v.(Binary)
	if !ok || bin.Subtype != 0x02 || !bytes.Equal(bin.Data, []byte{1, 2, 3}) {
		t.Fatalf("decoded bin = %#v (ok=%v), want subtype 2 payload [1 2 3]", v, ok)
	}
	roundTrip, err := doc.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, roundTrip) {
		t.Errorf("subtype 2 binary byte round-trip mismatch:\n raw=%x\n got=%x", []byte(raw), []byte(roundTrip))
	}
}

// TestDocumentTombstoneOmitted: a Missing field keeps its slot in the Document order but is dropped
// by ToRaw (the tombstone semantics — architecture §2.3).
func TestDocumentTombstoneOmitted(t *testing.T) {
	d := NewDocument()
	d.Set("a", Int32(1))
	d.Set("z", Missing{}) // tombstone
	d.Set("b", Int32(2))
	if d.Len() != 3 {
		t.Fatalf("Len = %d, want 3 (tombstone keeps its slot)", d.Len())
	}
	raw, err := d.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	back, err := FromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	if back.Len() != 2 {
		t.Errorf("ToRaw kept %d fields, want 2 (tombstone dropped)", back.Len())
	}
	if _, ok := back.Get("z"); ok {
		t.Error("tombstone z must be absent in the encoded BSON")
	}
}

// TestCodecRareKindsRoundTrip covers kinds the driver's bson.D marshal doesn't trivially express:
// build Values directly, encode, decode back, and confirm equality + type.
func TestCodecRareKindsRoundTrip(t *testing.T) {
	vals := map[string]Value{
		"sym":   Symbol("sy"),
		"js":    JavaScript("x=1"),
		"min":   MinKey{},
		"max":   MaxKey{},
		"undef": Undefined{},
		"dbp":   DBPointer{Namespace: "n", ID: ObjectID{1, 2}},
		"cws":   CodeWScope{Code: "c", Scope: NewDocument()},
	}
	d := NewDocument()
	for k, v := range vals {
		d.Set(k, v)
	}
	raw, err := d.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	back, err := FromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range vals {
		got, ok := back.Get(k)
		if !ok || got.Type() != want.Type() || !Equal(got, want) {
			t.Errorf("rare kind %q: got %T (ok=%v), want %T", k, got, ok, want)
		}
	}
}
