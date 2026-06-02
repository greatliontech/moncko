package value

import "strings"

// keygen.go — mongod's index/sort key generation over the value tree, shared by unique-index key sets
// (internal/store) and the find/aggregate/findAndModify sort key (internal/command). It mirrors
// BtreeKeyGenerator for the non-positional path model: moncko's index and sort specs split paths on "."
// and treat every component as a field name — numeric array-index components (e.g. "a.0") are not part
// of the supported surface, so the positional machinery mongod layers on top is intentionally omitted.

// pathOutcome classifies how one key path resolves within a single frame (document).
type pathOutcome int

const (
	pathMissing pathOutcome = iota // a component is absent, or the path descends through a scalar
	pathScalar                     // the path ends at a non-array leaf — its value is the key
	pathArray                      // an array is met at some component (including the leaf)
)

// extractAlongPath walks path within doc, mirroring dps::extractElementAtPathOrArrayAlongPath: it
// descends Document fields and stops at the FIRST array met at any component (pathArray — returning that
// array, the path suffix AFTER the array's field, and the consumed-prefix location string), at a
// non-array leaf (pathScalar with its value), or when a component is absent / the path runs through a
// scalar (pathMissing). The location string identifies WHICH array was reached: two paths that reach an
// array at the same location within one frame reached the SAME array (mongod's e.rawdata() identity),
// while different locations are distinct arrays — the parallel-array test.
func extractAlongPath(doc *Document, path []string) (loc string, v Value, rest []string, outcome pathOutcome) {
	cur := doc
	for i, comp := range path {
		if cur == nil {
			return "", nil, nil, pathMissing
		}
		fv, found := cur.Get(comp)
		if !found || IsMissing(fv) {
			return "", nil, nil, pathMissing
		}
		if arr, ok := fv.(Array); ok {
			return strings.Join(path[:i+1], "."), arr, path[i+1:], pathArray
		}
		if i == len(path)-1 {
			return "", fv, nil, pathScalar
		}
		sub, ok := fv.(*Document)
		if !ok {
			return "", nil, nil, pathMissing // scalar encountered mid-path
		}
		cur = sub
	}
	return "", nil, nil, pathMissing // empty path
}

// KeyTuples generates a document's set of index/sort key tuples for the given field paths, faithful to
// BtreeKeyGenerator (non-positional). One tuple per generated key: a scalar field contributes its value;
// a missing field contributes Null; an empty array contributes undefined (Missing — canonical rank 0,
// distinct from null); a multikey (array) field expands to one key per element. Fields whose paths share
// a single array prefix expand in CORRELATION — lockstep over that array's elements — NOT a cartesian
// product (sort {a.x:1,a.y:1} over {a:[{x:1,y:5},{x:3,y:2}]} yields tuples (1,5),(3,2), never (1,2)).
// parallel is true when two fields reach two DISTINCT arrays at one level (mongod's
// CannotIndexParallelArrays); the caller maps it to the domain error — a unique index to code 171
// "cannot index parallel arrays", a sort to BadValue "cannot sort with keys that are parallel arrays".
// When parallel is true, tuples is nil. Tuples are NOT deduplicated — a caller wanting set semantics
// (unique-index collision) dedupes; a caller wanting the ordered minimum (sort key) does not need to.
func KeyTuples(doc *Document, paths [][]string) (tuples [][]Value, parallel bool) {
	fixed := make([]Value, len(paths))
	suffix := make([][]string, len(paths))
	copy(suffix, paths)
	var out [][]Value
	if genKeys(doc, suffix, fixed, &out) {
		return nil, true
	}
	return out, false
}

// genKeys is _getKeysWithArray: frame is the current document; suffix[i] is field i's remaining path
// within frame (empty once resolved); fixed[i] is field i's resolved key value. It expands the single
// array shared at this level over its elements, recursing per element with all sharing fields advanced
// in lockstep, and appends one tuple per generated key to *out. Returns true on a parallel-array clash.
func genKeys(frame Value, suffix [][]string, fixed []Value, out *[][]Value) (parallel bool) {
	doc, _ := frame.(*Document) // a non-document frame resolves all lookups as missing
	var arrElt Array
	haveArr := false
	arrLoc := ""
	var arrIdxs []int
	next := make([][]string, len(suffix))
	copy(next, suffix)
	for i := range suffix {
		if len(suffix[i]) == 0 {
			continue // field already resolved on a previous level
		}
		loc, v, rest, outcome := extractAlongPath(doc, suffix[i])
		switch outcome {
		case pathMissing:
			fixed[i] = Null{}
			next[i] = nil
		case pathScalar:
			fixed[i] = v
			next[i] = nil
		case pathArray:
			if !haveArr {
				haveArr, arrElt, arrLoc = true, v.(Array), loc
			} else if loc != arrLoc {
				return true // a second, distinct array at this level → parallel arrays
			}
			arrIdxs = append(arrIdxs, i)
			next[i] = rest
		}
	}
	if !haveArr { // no array at or below this level: one key from the resolved scalars
		*out = append(*out, append([]Value(nil), fixed...))
		return false
	}
	if len(arrElt) == 0 { // empty shared array: no elements to expand
		f := append([]Value(nil), fixed...)
		for _, i := range arrIdxs {
			if len(next[i]) == 0 {
				f[i] = Missing{} // empty array AT THE LEAF → undefined (rank 0)
			} else {
				f[i] = Null{} // empty array MID-path → the trailing field is absent → null
			}
		}
		*out = append(*out, f)
		return false
	}
	for _, elem := range arrElt { // correlated expansion: one recursion per shared-array element
		f := append([]Value(nil), fixed...)
		s := append([][]string(nil), next...)
		for _, i := range arrIdxs {
			if len(next[i]) == 0 {
				f[i] = elem // the array was this field's leaf: the element itself is the key
			}
		}
		if genKeys(elem, s, f, out) {
			return true
		}
	}
	return false
}
