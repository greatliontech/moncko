package value

// Value is a parsed or computed BSON value (architecture §2.2). It is an interface implemented by
// one concrete Go type per kind — type-safe and explicit, not an `any`-box. The interface is sealed
// to this package (isValue), so a type switch over the kinds is exhaustive.
//
// Missing is its own kind, distinct from Null — it models mongo's default-constructed Value (the
// "absent" state, value.h r8.0.23), load-bearing across $ifNull / $eq[missing,null] / {f:null} /
// $$REMOVE / the stage tombstone. IsMissing reports it; its Type() is an internal sentinel.
type Value interface {
	Type() Type
	isValue()
}

// IsMissing reports whether v is the Missing kind.
func IsMissing(v Value) bool { _, ok := v.(Missing); return ok }

// --- nullary kinds (no payload) ---

type Missing struct{}
type Null struct{}
type Undefined struct{} // deprecated BSON type; mongo still stores/orders it (≡ [] is a §2.4 corner)
type MinKey struct{}
type MaxKey struct{}

func (Missing) isValue()   {}
func (Null) isValue()      {}
func (Undefined) isValue() {}
func (MinKey) isValue()    {}
func (MaxKey) isValue()    {}

func (Missing) Type() Type   { return typeMissing }
func (Null) Type() Type      { return TypeNull }
func (Undefined) Type() Type { return TypeUndefined }
func (MinKey) Type() Type    { return TypeMinKey }
func (MaxKey) Type() Type    { return TypeMaxKey }

// --- numeric kinds (share canonical rank 10; compared cross-type by value) ---

type Int32 int32
type Int64 int64
type Double float64

// Decimal is an IEEE 754-2008 decimal128 value, stored as its raw 128 bits (high, low) so it
// round-trips byte-faithfully; ordering (incl. cross-type with int/long/double, NaN/±Inf) is decoded
// via the driver's BigInt and compared exactly with math/big (decimal.go). Supported — not opted out.
type Decimal struct{ H, L uint64 }

func (Int32) isValue()   {}
func (Int64) isValue()   {}
func (Double) isValue()  {}
func (Decimal) isValue() {}

func (Int32) Type() Type   { return TypeInt32 }
func (Int64) Type() Type   { return TypeInt64 }
func (Double) Type() Type  { return TypeDouble }
func (Decimal) Type() Type { return TypeDecimal128 }

// --- string-class kinds (String and Symbol share canonical rank 15, compared by content) ---

type Str string
type Symbol string     // deprecated; orders as a String by content (a §2.4 corner)
type JavaScript string // BSON code (rank 60)

func (Str) isValue()        {}
func (Symbol) isValue()     {}
func (JavaScript) isValue() {}

func (Str) Type() Type        { return TypeString }
func (Symbol) Type() Type     { return TypeSymbol }
func (JavaScript) Type() Type { return TypeJavaScript }

// --- other scalar kinds ---

type Bool bool
type ObjectID [12]byte
type Datetime int64 // milliseconds since the Unix epoch (BSON UTC datetime)

func (Bool) isValue()     {}
func (ObjectID) isValue() {}
func (Datetime) isValue() {}

func (Bool) Type() Type     { return TypeBool }
func (ObjectID) Type() Type { return TypeObjectID }
func (Datetime) Type() Type { return TypeDate }

// Timestamp is a BSON timestamp: T seconds since the epoch, I an in-second ordinal (compared as the
// unsigned 64-bit (T,I) pair).
type Timestamp struct{ T, I uint32 }

func (Timestamp) isValue()   {}
func (Timestamp) Type() Type { return TypeTimestamp }

// Binary is a BSON binary: a subtype byte plus the payload. Subtype 2 ("BinDataOld") has a legacy
// inner length prefix on the wire; the driver exposes only the payload, and comparison accounts for
// the prefix length at the value boundary.
type Binary struct {
	Subtype byte
	Data    []byte
}

func (Binary) isValue()   {}
func (Binary) Type() Type { return TypeBinData }

// Regex is a BSON regular expression (the pattern and its options, not the compiled matcher).
type Regex struct{ Pattern, Options string }

func (Regex) isValue()   {}
func (Regex) Type() Type { return TypeRegex }

// DBPointer is a deprecated BSON type (namespace + ObjectID); mongo still stores/orders it
// (ordered by the ObjectID, a §2.4 corner).
type DBPointer struct {
	Namespace string
	ID        ObjectID
}

func (DBPointer) isValue()   {}
func (DBPointer) Type() Type { return TypeDBPointer }

// CodeWScope is BSON JavaScript-with-scope: code plus a scope document.
type CodeWScope struct {
	Code  string
	Scope *Document
}

func (CodeWScope) isValue()   {}
func (CodeWScope) Type() Type { return TypeCodeWScope }

// --- composite kinds ---

// Array is an ordered list of values (a Value itself; rank 25).
type Array []Value

func (Array) isValue()   {}
func (Array) Type() Type { return TypeArray }

// Document is a Value too (its definition and the tombstone semantics live in document.go).
func (*Document) isValue()   {}
func (*Document) Type() Type { return TypeObject }
