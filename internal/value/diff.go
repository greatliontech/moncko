package value

import (
	"bytes"
	"strconv"
)

// --- update oplog-diff duplicate-field detection (port of mongod's document_diff_calculator.cpp) ---
//
// mongod represents a non-replacement update as a v2 oplog "delta" diff. While building that diff it
// records each modified field name into a per-(sub)document map and rejects a second entry for the same
// name with error 7693400 (document_diff_serialization.cpp DocumentSubDiffNode::addChild). So whether an
// update that would write a duplicate field name is *accepted* depends entirely on the diff: a duplicate
// is rejected only when the diff records the name twice at one document level, which in turn depends on
//   (a) the lock-step pre/post alignment (binaryEqual-matched fields are skipped, so an *unchanged*
//       duplicate is fine, and a duplicate is detected only inside a *recursed* object→object change —
//       a dup introduced by an insert or a whole-value replace is stored verbatim, never recursed), and
//   (b) a size heuristic: a sub-diff larger than its sub-object is discarded and the field replaced
//       whole, and the per-level build bails out once the diff-so-far exceeds the post image — either of
//       which can stop the build before reaching a colliding field.
// UpdateProducesDuplicate computes that diff faithfully (for the collision verdict only — it does not
// materialize the diff). All BSON sizes are measured through the codec (appendValue / ToRaw), so the
// size accounting matches the stored bytes exactly rather than re-deriving per-type byte counts.
//
// Mongod runs this only for a non-noop update generating an oplog entry; callers must gate accordingly.

const (
	sizeOfEmptyDocDiffBuilder   = 5  // kSizeOfEmptyDocumentDiffBuilder
	sizeOfEmptyArrayDiffBuilder = 9  // kSizeOfEmptyArrayDiffBuilder
	sizeOfDeltaOplogMetadata    = 15 // kSizeOfDeltaOplogEntryMetadata — the top-level padding PipelineExecutor passes
)

// UpdateProducesDuplicate reports the field name mongod's oplog-diff builder would reject with 7693400
// when diffing pre→post (the update's pre- and post-images), or ("", false) when the diff is clean.
func UpdateProducesDuplicate(pre, post *Document) (string, bool) {
	_, name, dup, _ := docDiff(pre, post, sizeOfDeltaOplogMetadata)
	return name, dup
}

// elemBytes encodes the (key, v) BSON element: type byte + key cstring + value. A failure cannot occur
// for a decoded value, and a partial result would only perturb a size estimate, never panic.
func elemBytes(key string, v Value) []byte {
	b, _ := appendValue(nil, key, v)
	return b
}

// valueSize is the BSON "valuesize" of v: the value bytes, excluding the type byte and field name (the
// element with an empty key is type(1) + null(1) + value, so subtract 2).
func valueSize(v Value) int { return len(elemBytes("", v)) - 2 }

// docObjSize is the BSON object size of d (its live, non-tombstone fields — ToRaw drops tombstones,
// matching the image mongod diffs).
func docObjSize(d *Document) int { b, _ := d.ToRaw(); return len(b) }

// liveFields returns d's non-tombstone fields in order (the fields that survive BSON encoding).
func liveFields(d *Document) []field {
	out := make([]field, 0, len(d.fields))
	for _, f := range d.fields {
		if !IsMissing(f.val) {
			out = append(out, f)
		}
	}
	return out
}

// bothContainersSameType reports whether a and b are both documents or both arrays — the only case in
// which the diff recurses (calculateSubDiffHelper); any other change is recorded as a whole-value update.
func bothContainersSameType(a, b Value) bool {
	switch a.(type) {
	case *Document:
		_, ok := b.(*Document)
		return ok
	case Array:
		_, ok := b.(Array)
		return ok
	}
	return false
}

// subDiff dispatches a recursed object→object / array→array change. The caller guarantees both values
// are the same container kind.
func subDiff(preVal, postVal Value) (size int, name string, dup, isNull bool) {
	if pd, ok := preVal.(*Document); ok {
		return docDiff(pd, postVal.(*Document), 0)
	}
	return arrayDiff(preVal.(Array), postVal.(Array))
}

// docDiff ports computeDocDiff for the collision verdict. It returns the diff's accumulated object size
// (getObjSize), the colliding field name and whether a collision occurred, and whether the diff was
// discarded as null (the per-level size bailout, or not strictly smaller than the post image). On a
// collision it returns immediately.
func docDiff(pre, post *Document, padding int) (size int, name string, dup, isNull bool) {
	pf, qf := liveFields(pre), liveFields(post)
	postObjSize := docObjSize(post)
	size = padding + sizeOfEmptyDocDiffBuilder
	children := make(map[string]struct{}, len(qf))
	deletes := make(map[string]struct{})
	// EVERY recorded entry (update, insert, delete, sub-diff) goes through addChild's duplicate-name
	// check (7693400); a duplicate at one document level is rejected regardless of kind. record returns
	// true on the second occurrence of a name. The reason a duplicate UPDATE often does NOT reject is
	// not that updates are unchecked — it is that the per-level diff is DISCARDED by the size bailout
	// (the diff exceeds the post image) before the second occurrence is added; see the wrapping below.
	record := func(k string) bool {
		if _, ok := children[k]; ok {
			return true
		}
		children[k] = struct{}{}
		return false
	}
	// addChild adds a per-SECTION wrapper ("u"/"i"/"d": type + name + null + empty subobj = 8 bytes) the
	// first time a section is used (ApproxBSONSizeTracker::addSizeForWrapping). That +8 is what tips the
	// running diff size past the post image and trips the bailout — so it is load-bearing for the
	// accept/reject verdict, not just an estimate. Sub-diff/array children use a 1-byte 's' prefix instead.
	const wrap = 8
	var wrapU, wrapI, wrapD bool
	i, j := 0, 0
	for i < len(pf) && j < len(qf) {
		if postObjSize < size { // mid-loop bailout → the diff is discarded (null), nothing further recorded
			return size, "", false, true
		}
		pv, qv := pf[i], qf[j]
		if bytes.Equal(elemBytes(pv.key, pv.val), elemBytes(qv.key, qv.val)) { // binaryEqual fast path
			i++
			j++
			continue
		}
		if pv.key == qv.key {
			if bothContainersSameType(pv.val, qv.val) {
				sub, scn, scol, snull := subDiff(pv.val, qv.val)
				if scol {
					return 0, scn, true, false
				}
				if snull {
					size += len(elemBytes(qv.key, qv.val)) // sub-diff discarded → addUpdate(name, whole)
					if record(qv.key) {
						return 0, qv.key, true, false
					}
					if !wrapU {
						size += wrap
						wrapU = true
					}
				} else {
					size += len(qv.key) + 2 + sub // addChild(name, subdiff)
					if record(qv.key) {
						return 0, qv.key, true, false
					}
					size += 1 // 's' prefix
				}
			} else {
				size += len(elemBytes(qv.key, qv.val)) // addUpdate(name, value)
				if record(qv.key) {
					return 0, qv.key, true, false
				}
				if !wrapU {
					size += wrap
					wrapU = true
				}
			}
			i++
			j++
		} else {
			deletes[pv.key] = struct{}{} // tentative delete; addDelete deferred to the end
			i++
		}
	}
	for ; i < len(pf); i++ { // remaining pre → deletes (direct addDelete, per occurrence; no bailout here)
		size += len(pf[i].key) + 2 + 1 // delete node
		if record(pf[i].key) {
			return 0, pf[i].key, true, false
		}
		if !wrapD {
			size += wrap
			wrapD = true
		}
	}
	for ; j < len(qf); j++ { // remaining post → inserts (no bailout here)
		size += len(elemBytes(qf[j].key, qf[j].val)) // insert node
		if record(qf[j].key) {
			return 0, qf[j].key, true, false
		}
		if !wrapI {
			size += wrap
			wrapI = true
		}
		delete(deletes, qf[j].key) // an inserted name is not also a delete
	}
	for d := range deletes { // deferred tentative deletes (set: deduped, order-independent for the verdict)
		size += len(d) + 2 + 1
		if record(d) {
			return 0, d, true, false
		}
		if !wrapD {
			size += wrap
			wrapD = true
		}
	}
	return size, "", false, !(postObjSize > size)
}

// arrayDiff ports computeArrayDiff. Array children are keyed by index, so an array level never collides;
// a collision only arises by recursing into an element object. It returns the same tuple as docDiff.
func arrayDiff(pre, post Array) (size int, name string, dup, isNull bool) {
	postObjSize := valueSize(post) // a BSON array value's size is its object size
	size = sizeOfEmptyArrayDiffBuilder
	k := 0
	for k < len(pre) && k < len(post) {
		if postObjSize < size { // mid-loop bailout → null
			return size, "", false, true
		}
		pv, qv := pre[k], post[k]
		if !bytes.Equal(elemBytes("", pv), elemBytes("", qv)) { // binaryEqual (same index ⇒ name matches)
			if bothContainersSameType(pv, qv) {
				sub, scn, scol, snull := subDiff(pv, qv)
				if scol {
					return 0, scn, true, false
				}
				if snull {
					size += arrayUpdateSize(k, qv)
				} else {
					size += 1 + digits(k) + 2 + sub // addChild(idx, subdiff): addEntry(1+digits, sub)
				}
			} else {
				size += arrayUpdateSize(k, qv)
			}
		}
		k++
	}
	for ; k < len(post); k++ { // remaining post → updates
		size += arrayUpdateSize(k, post[k])
	}
	if len(pre) > len(post) { // remaining pre → a resize
		size += 1 + 4 + 2 // setResize: type char + uint32 + 2
	}
	return size, "", false, !(postObjSize > size)
}

// arrayUpdateSize is the size an array update entry adds: addEntry(1 /* mod-type char */ + index
// digits, updateNode) = (1 + digits) + 2 + valuesize.
func arrayUpdateSize(idx int, v Value) int { return 1 + digits(idx) + 2 + valueSize(v) }

func digits(n int) int { return len(strconv.Itoa(n)) }
