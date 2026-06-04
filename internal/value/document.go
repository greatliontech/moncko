package value

import "iter"

// Document is an ORDERED list of (key, Value) fields, and a Value kind itself (rank 20). A field may
// hold a Missing value — a "tombstone": it keeps its position in the field order but is omitted on
// BSON serialization (ToRaw). This is the field-order fidelity raw BSON bytes structurally cannot
// give and that the aggregation pipeline needs — a field set to missing then re-added keeps its
// reserved slot (mongo passes Documents, not BSON, between stages). See architecture §2.3.
type Document struct {
	fields       []field
	materialized bool // true for MutableDocument/cache semantics; false for BSON-backed/fast-path output
}

type field struct {
	key string
	val Value
}

// NewDocument returns an empty computed document.
func NewDocument() *Document { return &Document{materialized: true} }

// RawBacked reports whether projection execution should use BSON fast-path occurrence semantics.
func (d *Document) RawBacked() bool { return !d.materialized }

// MarkRawBacked marks a projection result as BSON fast-path-equivalent for later stages.
func (d *Document) MarkRawBacked() { d.materialized = false }

// MarkMaterialized marks a document as using MutableDocument/cache semantics.
func (d *Document) MarkMaterialized() { d.materialized = true }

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
	d.materialized = true
	for i := range d.fields {
		if d.fields[i].key == key {
			d.fields[i].val = val
			return
		}
	}
	d.fields = append(d.fields, field{key, val})
}

// SetProjected assigns key to val with aggregation MutableDocument setField semantics: once a field name
// is materialized, every duplicate BSON occurrence reads through that cached value, so setting a duplicate
// name updates every serialized occurrence. Distinct-key documents behave exactly like Set.
func (d *Document) SetProjected(key string, val Value) {
	updated := false
	for i := range d.fields {
		if d.fields[i].key == key {
			d.fields[i].val = val
			updated = true
		}
	}
	if !updated {
		d.fields = append(d.fields, field{key, val})
	}
	d.materialized = true
}

// SetProjectedOccurrence assigns one raw/fast-path occurrence of key. It is used for child
// projections, where mongo's BSON fast path transforms each matched duplicate parent independently.
func (d *Document) SetProjectedOccurrence(key string, occurrence int, val Value) {
	seen := 0
	for i := range d.fields {
		if d.fields[i].key != key {
			continue
		}
		if seen == occurrence {
			d.fields[i].val = val
			return
		}
		seen++
	}
	d.fields = append(d.fields, field{key, val})
}

// Remove deletes the first field named key — its slot and all — reporting whether it existed. This is
// the storage-level delete primitive; callers that need all duplicates gone must call it repeatedly.
func (d *Document) Remove(key string) bool {
	removed := d.removeFirst(key)
	if removed {
		d.materialized = true
	}
	return removed
}

func (d *Document) removeFirst(key string) bool {
	for i := range d.fields {
		if d.fields[i].key == key {
			d.fields = append(d.fields[:i], d.fields[i+1:]...)
			return true
		}
	}
	return false
}

// RemoveProjected removes a field with aggregation projection semantics over duplicate names. A raw-
// backed / fast-path document removes one BSON occurrence per call; a materialized document removes all
// occurrences for that name because the cached missing value is observed by every duplicate.
func (d *Document) RemoveProjected(key string) bool {
	if !d.materialized {
		return d.removeFirst(key)
	}
	out := d.fields[:0]
	removed := false
	for _, f := range d.fields {
		if f.key == key {
			removed = true
			continue
		}
		out = append(out, f)
	}
	d.fields = out
	return removed
}

// Append adds a (key, val) field unconditionally — used when building from BSON, where duplicate
// field names are preserved verbatim rather than overwritten.
func (d *Document) Append(key string, val Value) {
	d.fields = append(d.fields, field{key, val})
	d.materialized = true
}

// Clone returns a shallow copy: a new Document with its own field slice, sharing the field VALUES.
// Pipeline reshape stages ($addFields/$set) overlay computed fields onto a clone — they replace a
// field's value rather than mutate it in place, so sharing the values with the input is safe and the
// input document is left untouched (it is also the $$ROOT against which expressions evaluate).
func (d *Document) Clone() *Document {
	fs := make([]field, len(d.fields))
	copy(fs, d.fields)
	return &Document{fields: fs, materialized: d.materialized}
}

// DeepClone returns an isolated copy of the document value graph. It is used where MongoDB creates
// independent pipeline branches (notably $facet): shallow field-slice cloning is insufficient because a
// branch can replaceRoot to a nested document and then mutate it.
func (d *Document) DeepClone() *Document {
	fs := make([]field, len(d.fields))
	for i, f := range d.fields {
		fs[i] = field{key: f.key, val: DeepClone(f.val)}
	}
	return &Document{fields: fs, materialized: d.materialized}
}

// DeepClone returns an isolated copy of composite values; scalar values are immutable and reused.
func DeepClone(v Value) Value {
	switch x := v.(type) {
	case *Document:
		return x.DeepClone()
	case Array:
		out := make(Array, len(x))
		for i, e := range x {
			out[i] = DeepClone(e)
		}
		return out
	case CodeWScope:
		if x.Scope != nil {
			x.Scope = x.Scope.DeepClone()
		}
		return x
	case Binary:
		x.Data = append([]byte(nil), x.Data...)
		return x
	default:
		return v
	}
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
