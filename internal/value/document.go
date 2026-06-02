package value

import "iter"

// Document is an ORDERED list of (key, Value) fields, and a Value kind itself (rank 20). A field may
// hold a Missing value — a "tombstone": it keeps its position in the field order but is omitted on
// BSON serialization (ToRaw). This is the field-order fidelity raw BSON bytes structurally cannot
// give and that the aggregation pipeline needs — a field set to missing then re-added keeps its
// reserved slot (mongo passes Documents, not BSON, between stages). See architecture §2.3.
type Document struct {
	fields []field
}

type field struct {
	key string
	val Value
}

// NewDocument returns an empty Document.
func NewDocument() *Document { return &Document{} }

// Len reports the number of fields, including tombstones.
func (d *Document) Len() int { return len(d.fields) }

// Get returns the value of the first field named key and whether such a field exists. A tombstone
// reports (Missing{}, true) — present in the order, absent in value.
func (d *Document) Get(key string) (Value, bool) {
	for _, f := range d.fields {
		if f.key == key {
			return f.val, true
		}
	}
	return Missing{}, false
}

// Set assigns key to val: it overwrites the first existing field in place (keeping its position),
// otherwise appends. A Missing val is a tombstone — it reserves/keeps the position but is dropped by
// ToRaw. This is the $set/$addFields field-order semantics (architecture §2.3).
func (d *Document) Set(key string, val Value) {
	for i := range d.fields {
		if d.fields[i].key == key {
			d.fields[i].val = val
			return
		}
	}
	d.fields = append(d.fields, field{key, val})
}

// Remove deletes the first field named key — its slot and all — reporting whether it existed. This is
// the $unset semantics: the field is gone, not tombstoned.
func (d *Document) Remove(key string) bool {
	for i := range d.fields {
		if d.fields[i].key == key {
			d.fields = append(d.fields[:i], d.fields[i+1:]...)
			return true
		}
	}
	return false
}

// Append adds a (key, val) field unconditionally — used when building from BSON, where duplicate
// field names are preserved verbatim rather than overwritten.
func (d *Document) Append(key string, val Value) {
	d.fields = append(d.fields, field{key, val})
}

// Clone returns a shallow copy: a new Document with its own field slice, sharing the field VALUES.
// Pipeline reshape stages ($addFields/$set) overlay computed fields onto a clone — they replace a
// field's value rather than mutate it in place, so sharing the values with the input is safe and the
// input document is left untouched (it is also the $$ROOT against which expressions evaluate).
func (d *Document) Clone() *Document {
	fs := make([]field, len(d.fields))
	copy(fs, d.fields)
	return &Document{fields: fs}
}

// All iterates the fields in order, INCLUDING tombstones (range-over-func).
func (d *Document) All() iter.Seq2[string, Value] {
	return func(yield func(string, Value) bool) {
		for _, f := range d.fields {
			if !yield(f.key, f.val) {
				return
			}
		}
	}
}
