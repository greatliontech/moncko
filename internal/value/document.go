package value

// Document is an ORDERED list of (key, Value) fields, and a Value kind itself (rank 20). A field may
// hold a Missing value — a "tombstone": it keeps its position in the field order but is omitted on
// BSON serialization. This is the field-order fidelity that raw BSON bytes structurally cannot give
// and that the aggregation pipeline needs: a field set to missing then re-added keeps its reserved
// slot (mongo passes Documents, not BSON, between stages). See architecture §2.3.
type Document struct {
	fields []field
}

type field struct {
	key string
	val Value
}

// NewDocument returns an empty Document.
func NewDocument() *Document { return &Document{} }

// Len reports the number of fields (including tombstones).
func (d *Document) Len() int { return len(d.fields) }
