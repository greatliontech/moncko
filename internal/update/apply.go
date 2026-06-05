package update

import (
	"sort"
	"strconv"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// modKind is an update field-operator kind.
type modKind int

const (
	modSet modKind = iota
	modSetOnInsert
	modUnset
	modMin
	modMax
	modRename
	modInc
	modMul
	modPush
	modPop
	modAddToSet
	modPullAll
	modBit
	modPull
	modCurrentDate
)

// pullMode selects how $pull matches each array element (pull_node.cpp init).
type pullMode int

const (
	pullEqual   pullMode = iota // a scalar/array spec → remove elements value-equal to it
	pullWrapped                 // a query-operator object / regex → predicate applied to the element
	pullObject                  // a non-operator object → query matched against the element-as-document
)

// bitOp is one $bit operation: an operator name ("and"/"or"/"xor") and an integer operand.
type bitOp struct {
	op      string
	operand value.Value // Int32 or Int64
}

// pushSortKey is one $push $sort key: the dotted path within each element to sort by (empty = sort the
// whole element by value), and the direction.
type pushSortKey struct {
	path []string
	desc bool
}

// modifier is one field modification: an operator, the dotted path it targets, and its argument
// ($rename also carries a destination path; the array operators carry an element list / a $pop direction;
// $bit carries an op list; $pull carries a match mode and, for the query modes, a compiled matcher).
type modifier struct {
	kind       modKind
	path       []string
	destPath   []string
	arg        value.Value
	vals       []value.Value   // $push/$addToSet element list, $pullAll removal list
	popFront   bool            // $pop: true = remove first (-1), false = remove last (1)
	bitOps     []bitOp         // $bit operations, applied in order
	pullMode   pullMode        // $pull match mode
	matcher    query.MatchExpr // $pull matcher (pullWrapped / pullObject modes)
	typeIsDate bool            // $currentDate: true → Date, false → Timestamp
	pushPos    *int64          // $push $position (nil = append at the end)
	pushSlice  *int64          // $push $slice (nil = no trimming)
	pushSort   []pushSortKey   // $push $sort keys (nil = no sort)
}

// operatorUpdate is a set of field modifications applied in document order, with the array filters the
// modifiers' $[<id>] placeholders resolve against. positional is set when any modifier path contains a
// first-match $, so the caller supplies the matched array index (matchedField) to Apply.
type operatorUpdate struct {
	mods        []modifier
	hasOnInsert bool
	positional  bool
	filters     arrayFilterSet
}

func (*operatorUpdate) isUpdate()            {}
func (*operatorUpdate) IsReplacement() bool  { return false }
func (u *operatorUpdate) IsPositional() bool { return u.positional }

func (u *operatorUpdate) Apply(doc *value.Document, isInsert bool, matchedField string) (bool, error) {
	changed := false
	for _, m := range u.mods {
		c, err := applyMod(doc, m, u.filters, isInsert, matchedField)
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// parsePath splits a dotted field path and rejects the empty path / empty segments (mongod's
// validation). Array-index segments are accepted here and resolved at apply time.
func parsePath(s string) ([]string, error) {
	if s == "" {
		return nil, mongoerr.New(mongoerr.CodeEmptyFieldName, "An empty update path is not valid.")
	}
	parts := strings.Split(s, ".")
	for _, p := range parts {
		if p == "" {
			return nil, mongoerr.Newf(mongoerr.CodeEmptyFieldName,
				"The update path '%s' contains an empty field name, which is not allowed.", s)
		}
	}
	return parts, nil
}

// parseModifier compiles one operator field ($op: {path: arg}) into a modifier. An unrecognized $op
// is FailedToParse.
func parseModifier(op, path string, arg bson.RawValue) (modifier, error) {
	p, err := parsePath(path)
	if err != nil {
		return modifier{}, err
	}
	// Positional placeholders. $[] (all-positional) and $[<id>] (array-filter) fan out at apply time
	// (their first-position / declared-filter validation is in parseOperators, which has the filter
	// set); the first-match $ resolves at apply time to the query's matched array index. $rename rejects
	// every dynamic form ("may not be dynamic") in its own case, so the $ validation here is for the
	// other operators: at most one $, never in the first position (update_object_node.cpp).
	if op != "$rename" {
		if err := validateDollarPositional(p); err != nil {
			return modifier{}, err
		}
	}
	switch op {
	case "$set":
		return modifier{kind: modSet, path: p, arg: decode(arg)}, nil
	case "$setOnInsert":
		return modifier{kind: modSetOnInsert, path: p, arg: decode(arg)}, nil
	case "$unset":
		return modifier{kind: modUnset, path: p}, nil
	case "$min":
		return modifier{kind: modMin, path: p, arg: decode(arg)}, nil
	case "$max":
		return modifier{kind: modMax, path: p, arg: decode(arg)}, nil
	case "$rename":
		dest, ok := arg.StringValueOK()
		if !ok {
			return modifier{}, mongoerr.New(mongoerr.CodeBadValue, "The 'to' field for $rename must be a string: "+path)
		}
		dp, derr := parsePath(dest)
		if derr != nil {
			return modifier{}, derr
		}
		if pathIsDynamic(p) { // rename_node.cpp init: a positional/array-filter source is rejected
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue, "The source field for $rename may not be dynamic: %s", path)
		}
		if pathIsDynamic(dp) {
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue, "The destination field for $rename may not be dynamic: %s", dest)
		}
		if dest == path { // rename_node.cpp init: source and target must differ
			return modifier{}, mongoerr.New(mongoerr.CodeBadValue,
				"The source and target field for $rename must differ: "+path)
		}
		if isPathPrefix(p, dp) || isPathPrefix(dp, p) { // …nor be on the same path (one a prefix of the other)
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
				"The source and target field for $rename must not be on the same path: %s", path)
		}
		return modifier{kind: modRename, path: p, destPath: dp}, nil
	case "$inc", "$mul":
		v := decode(arg)
		if !value.IsNumeric(v) { // arithmetic_node.cpp init: a non-numeric argument is rejected at parse
			return modifier{}, mongoerr.Newf(mongoerr.CodeTypeMismatch,
				"Cannot %s with non-numeric argument: {%s: %s}", op[1:], path, arg.String())
		}
		kind := modInc
		if op == "$mul" {
			kind = modMul
		}
		return modifier{kind: kind, path: p, arg: v}, nil
	case "$push":
		return parsePush(p, arg)
	case "$addToSet":
		return parseAddToSet(p, arg)
	case "$pop":
		n, ok := numArg(arg)
		if !ok || (n != 1 && n != -1) {
			return modifier{}, mongoerr.Newf(mongoerr.CodeFailedToParse, "$pop expects 1 or -1, found: %s", arg.String())
		}
		return modifier{kind: modPop, path: p, popFront: n == -1}, nil
	case "$pullAll":
		arr, ok := arg.ArrayOK()
		if !ok {
			return modifier{}, mongoerr.New(mongoerr.CodeBadValue, "$pullAll requires an array argument but was given a non-array")
		}
		vals, derr := decodeArrayElems(bson.Raw(arr))
		if derr != nil {
			return modifier{}, derr
		}
		return modifier{kind: modPullAll, path: p, vals: vals}, nil
	case "$bit":
		return parseBit(p, arg)
	case "$pull":
		return parsePull(p, arg)
	case "$currentDate":
		return parseCurrentDate(p, arg)
	default:
		return modifier{}, mongoerr.Newf(mongoerr.CodeFailedToParse,
			"Unknown modifier: %s. Expected a valid update modifier or pipeline-style update specified as an array", op)
	}
}

func decode(rv bson.RawValue) value.Value {
	v, err := value.Decode(rv)
	if err != nil {
		return value.Null{}
	}
	return v
}

// parsePush compiles $push (push_node.cpp init): when the argument is an object containing a $each
// clause (anywhere), the element list comes from $each and the optional $slice/$sort/$position clauses
// modify the result — any other clause is BadValue; otherwise the whole argument is a single element.
func parsePush(p []string, arg bson.RawValue) (modifier, error) {
	doc, ok := arg.DocumentOK()
	if !ok {
		return modifier{kind: modPush, path: p, vals: []value.Value{decode(arg)}}, nil
	}
	if _, err := bson.Raw(doc).LookupErr("$each"); err != nil {
		return modifier{kind: modPush, path: p, vals: []value.Value{decode(arg)}}, nil // no $each → single element
	}
	m := modifier{kind: modPush, path: p}
	seen := map[string]bool{}
	elems, _ := bson.Raw(doc).Elements()
	for _, e := range elems {
		k := e.Key()
		if seen[k] {
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue, "Only one %s is supported.", k)
		}
		seen[k] = true
		switch k {
		case "$each":
			arr, isArr := e.Value().ArrayOK()
			if !isArr {
				return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
					"The argument to $each in $push must be an array but it was of type: %s", e.Value().Type.String())
			}
			vals, derr := decodeArrayElems(bson.Raw(arr))
			if derr != nil {
				return modifier{}, derr
			}
			m.vals = vals
		case "$slice":
			n, ok := numArg(e.Value())
			if !ok {
				return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
					"The value for $slice must be an integer value but was given type: %s", e.Value().Type.String())
			}
			m.pushSlice = &n
		case "$position":
			n, ok := numArg(e.Value())
			if !ok {
				return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
					"The value for $position must be an integer value, not of type: %s", e.Value().Type.String())
			}
			m.pushPos = &n
		case "$sort":
			keys, serr := parsePushSort(e.Value())
			if serr != nil {
				return modifier{}, serr
			}
			m.pushSort = keys
		default:
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue, "Unrecognized clause in $push: %s", k)
		}
	}
	return m, nil
}

// parsePushSort compiles a $push $sort clause: 1/-1 sorts the whole element by value; an object
// {field: 1/-1, …} sorts embedded fields. Any other form is BadValue (push_node.cpp).
func parsePushSort(rv bson.RawValue) ([]pushSortKey, error) {
	if obj, ok := rv.DocumentOK(); ok {
		elems, err := bson.Raw(obj).Elements()
		if err != nil || len(elems) == 0 {
			return nil, mongoerr.New(mongoerr.CodeBadValue,
				"The $sort is invalid: use 1/-1 to sort the whole element, or {field:1/-1} to sort embedded fields")
		}
		keys := make([]pushSortKey, 0, len(elems))
		for _, e := range elems {
			dir, ok := numArg(e.Value())
			if !ok || (dir != 1 && dir != -1) {
				return nil, mongoerr.New(mongoerr.CodeBadValue,
					"The $sort element value must be either 1 or -1")
			}
			keys = append(keys, pushSortKey{path: strings.Split(e.Key(), "."), desc: dir == -1})
		}
		return keys, nil
	}
	if n, ok := numArg(rv); ok && (n == 1 || n == -1) {
		return []pushSortKey{{path: nil, desc: n == -1}}, nil // whole-element sort
	}
	if rv.Type == bson.TypeInt32 || rv.Type == bson.TypeInt64 || rv.Type == bson.TypeDouble {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "The $sort element value must be either 1 or -1")
	}
	return nil, mongoerr.New(mongoerr.CodeBadValue,
		"The $sort is invalid: use 1/-1 to sort the whole element, or {field:1/-1} to sort embedded fields")
}

// parseAddToSet compiles $addToSet (addtoset_node.cpp init): when the argument is an object whose
// FIRST field is $each, the element list comes from $each (an array, else TypeMismatch) and no other
// field may follow it (BadValue); otherwise the whole argument is a single element.
func parseAddToSet(p []string, arg bson.RawValue) (modifier, error) {
	if doc, ok := arg.DocumentOK(); ok {
		if elems, _ := bson.Raw(doc).Elements(); len(elems) > 0 && elems[0].Key() == "$each" {
			arr, isArr := elems[0].Value().ArrayOK()
			if !isArr {
				return modifier{}, mongoerr.Newf(mongoerr.CodeTypeMismatch,
					"The argument to $each in $addToSet must be an array but it was of type %s", elems[0].Value().Type.String())
			}
			if len(elems) > 1 {
				return modifier{}, mongoerr.New(mongoerr.CodeBadValue, "Found unexpected fields after $each in $addToSet")
			}
			vals, derr := decodeArrayElems(bson.Raw(arr))
			if derr != nil {
				return modifier{}, derr
			}
			return modifier{kind: modAddToSet, path: p, vals: vals}, nil
		}
	}
	return modifier{kind: modAddToSet, path: p, vals: []value.Value{decode(arg)}}, nil
}

// numArg reads a numeric argument as an integer (int/long, or an integral double), for $pop.
func numArg(rv bson.RawValue) (int64, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32()), true
	case bson.TypeInt64:
		return rv.Int64(), true
	case bson.TypeDouble:
		if d := rv.Double(); d == float64(int64(d)) {
			return int64(d), true
		}
	}
	return 0, false
}

func decodeArrayElems(arr bson.Raw) ([]value.Value, error) {
	elems, err := arr.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed array argument")
	}
	out := make([]value.Value, 0, len(elems))
	for _, e := range elems {
		v, derr := value.Decode(e.Value())
		if derr != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid array element")
		}
		out = append(out, v)
	}
	return out, nil
}

// containsValue reports whether arr holds an element equal to v under the canonical value order (1 and
// 1.0 are equal), the equality $addToSet/$pullAll use.
func containsValue(arr value.Array, v value.Value) bool {
	for _, e := range arr {
		if value.Compare(e, v) == 0 {
			return true
		}
	}
	return false
}

// applyMod applies one modifier. It first resolves a first-match positional $ to the concrete index
// the query matched (matchedField, mongo's elemMatchKey) — an empty matchedField means the query had
// no array match, which is the "positional operator did not find the match" error. It then recurses
// through any all-positional/array-filter ($[] / $[<id>]) segments to fan the operator out, else
// applies directly at the (now $-free) path.
func applyMod(doc *value.Document, m modifier, filters arrayFilterSet, isInsert bool, matchedField string) (bool, error) {
	path := m.path
	if i := positionalDollar(path); i >= 0 {
		if matchedField == "" {
			return false, mongoerr.New(mongoerr.CodeBadValue,
				"The positional operator did not find the match needed from the query.")
		}
		path = append(append(append([]string(nil), path[:i]...), matchedField), path[i+1:]...)
	}
	return applyModRec(doc, m, path, filters, isInsert)
}

// positionalDollar returns the index of the first-match positional $ segment in p, or -1. Parse
// guarantees at most one (validateDollarPositional).
func positionalDollar(p []string) int {
	for i, s := range p {
		if s == "$" {
			return i
		}
	}
	return -1
}

// validateDollarPositional enforces mongod's first-match positional rules on an update path
// (update_object_node.cpp): at most one $ element, and never in the first position. Both are BadValue.
func validateDollarPositional(p []string) error {
	count, first := 0, -1
	for i, s := range p {
		if s == "$" {
			count++
			if first < 0 {
				first = i
			}
		}
	}
	if count > 1 {
		return mongoerr.Newf(mongoerr.CodeBadValue, "Too many positional (i.e. '$') elements found in path '%s'", strings.Join(p, "."))
	}
	if first == 0 {
		return mongoerr.Newf(mongoerr.CodeBadValue, "Cannot have positional (i.e. '$') element in the first position in path '%s'", strings.Join(p, "."))
	}
	return nil
}

// applyModRec walks path left to right; at the first positional placeholder it resolves the array it
// addresses (which must already exist and be an array, else BadValue — update_array_node.cpp), then
// recurses into each element IN ORDER, applying the operator depth-first. For $[] every element is
// updated; for a named $[<id>] only elements its array filter matches (the element is bound to the
// identifier and tested, as in $pull). Depth-first, element-by-element application (rather than
// expand-all-then-apply) is what makes a per-element error surface in mongod's order — e.g. a $pop on
// the first element's scalar leaf is reached before a later element's non-array $[]. The iterated
// array's length is stable across the loop because the operator targets the element or deeper, never
// the iterated array itself. A per-element error aborts the whole document update (the store discards
// the partially-mutated document), matching mongod's atomic-per-document semantics.
func applyModRec(doc *value.Document, m modifier, path []string, filters arrayFilterSet, isInsert bool) (bool, error) {
	idx := -1
	for i, s := range path {
		if isArrayFilterSeg(s) {
			idx = i
			break
		}
	}
	if idx == -1 {
		return applyModAtPath(doc, m, path, isInsert)
	}
	id := filterID(path[idx])
	prefix := path[:idx]
	suffix := path[idx+1:]
	target, st := resolvePath(doc, prefix)
	if st != pathFound {
		return false, mongoerr.Newf(mongoerr.CodeBadValue,
			"The path '%s' must exist in the document in order to apply array updates.", strings.Join(prefix, "."))
	}
	arr, ok := target.(value.Array)
	if !ok {
		return false, mongoerr.Newf(mongoerr.CodeBadValue,
			"Cannot apply array updates to non-array element of type %s", target.Type().Name())
	}
	var matcher query.MatchExpr // nil for $[] (matches every element); the filter's expr for $[<id>]
	if id != "" {
		matcher = filters[id] // present: validatePositional rejected a $[<id>] without a declared filter
	}
	changed := false
	for i := range arr {
		if matcher != nil {
			d := value.NewDocument()
			d.Set(id, arr[i]) // bind the element to the placeholder, then test the filter (cf. $pull)
			match, merr := matcher.Matches(d, nil)
			if merr != nil {
				return changed, merr
			}
			if !match {
				continue
			}
		}
		concrete := make([]string, 0, len(prefix)+1+len(suffix))
		concrete = append(concrete, prefix...)
		concrete = append(concrete, strconv.Itoa(i))
		concrete = append(concrete, suffix...)
		c, err := applyModRec(doc, m, concrete, filters, isInsert)
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// applyModAtPath applies one modifier at a single concrete (placeholder-free) path.
func applyModAtPath(doc *value.Document, m modifier, path []string, isInsert bool) (bool, error) {
	switch m.kind {
	case modSet:
		old, existed := getPath(doc, path)
		if _, err := setPath(doc, path, m.arg); err != nil {
			return false, err
		}
		return !existed || !value.SameStored(old, m.arg), nil // modified iff the stored value actually changes
	case modSetOnInsert:
		if !isInsert {
			return false, nil
		}
		return setPath(doc, path, m.arg)
	case modUnset:
		return unsetPath(doc, path), nil
	case modMin:
		if cur, found := getPath(doc, path); !found || value.Compare(m.arg, cur) < 0 {
			return setPath(doc, path, m.arg)
		}
		return false, nil
	case modMax:
		if cur, found := getPath(doc, path); !found || value.Compare(m.arg, cur) > 0 {
			return setPath(doc, path, m.arg)
		}
		return false, nil
	case modRename:
		cur, st := resolvePath(doc, path)
		if st == pathNonViable { // a scalar blocks the source path → PathNotViable, even though absent
			return false, nonViablePathErr(path)
		}
		if st == pathAbsent {
			return false, nil // $rename of a (viably) missing field is a no-op
		}
		// rename_node.cpp: renaming through an array is prohibited (the renamed element may itself be an
		// array, but no ancestor of either endpoint may be). Checked only once the source exists, so a
		// missing source stays a no-op even when its path would traverse an array.
		if traversesArray(doc, path) {
			return false, mongoerr.Newf(mongoerr.CodeBadValue,
				"The source field cannot be an array element, '%s'", strings.Join(path, "."))
		}
		if traversesArray(doc, m.destPath) {
			return false, mongoerr.Newf(mongoerr.CodeBadValue,
				"The destination field cannot be an array element, '%s'", strings.Join(m.destPath, "."))
		}
		// mongod applies the rename as set(dest) then unset(source); the order is observable when the
		// destination path overlaps the source (e.g. {$rename:{a:"a.b"}} on {a:5} is PathNotViable).
		if _, err := setPath(doc, m.destPath, cur); err != nil {
			return false, err
		}
		unsetPath(doc, path)
		return true, nil
	case modInc:
		// arithmetic_node.cpp: $inc on a missing field sets it to the increment; on an existing numeric
		// field it adds (commutatively); a non-numeric field is a TypeMismatch. nModified follows the
		// SafeNum identity comparison (a decimal NaN over NaN is still a modification).
		cur, found := getPath(doc, path)
		if !found {
			return setPath(doc, path, m.arg)
		}
		if !value.IsNumeric(cur) {
			return false, mongoerr.New(mongoerr.CodeTypeMismatch, "Cannot apply $inc to a value of non-numeric type")
		}
		res, ok := value.SafeAdd(cur, m.arg)
		if !ok { // SafeNum int64 overflow → invalid → "Failed to apply" (the doc is left unchanged)
			return false, mongoerr.New(mongoerr.CodeBadValue, "Failed to apply $inc operations to current value")
		}
		if _, err := setPath(doc, path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil // SafeNum::isIdentical: NaN-over-NaN is a modification
	case modMul:
		// $mul on a missing field sets it to (factor × 0), typed by the multiplication (arithmetic_node.cpp
		// setValueForNewElement); on an existing numeric field it multiplies; a non-numeric field errors.
		cur, found := getPath(doc, path)
		if !found {
			created, _ := value.SafeMul(m.arg, value.Int32(0)) // factor × 0, typed by the multiplication
			return setPath(doc, path, created)
		}
		if !value.IsNumeric(cur) {
			return false, mongoerr.New(mongoerr.CodeTypeMismatch, "Cannot apply $mul to a value of non-numeric type")
		}
		res, ok := value.SafeMul(cur, m.arg)
		if !ok {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Failed to apply $mul operations to current value")
		}
		if _, err := setPath(doc, path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil
	case modPush:
		cur, found := getPath(doc, path)
		var base value.Array
		if found {
			arr, ok := cur.(value.Array)
			if !ok {
				return false, mongoerr.Newf(mongoerr.CodeBadValue, "The field '%s' must be an array but is of type %s", lastSeg(path), cur.Type().Name())
			}
			base = arr
		}
		// push_node.cpp performPush: insert the $each values at $position, then $sort the whole array,
		// then $slice it. nModified follows the operator's structural effect, NOT a byte comparison
		// (verified against mongo:8.0.23): a non-empty $each is a modification (even when $slice trims it
		// straight back), a $sort over a non-empty array is a modification (even with no reorder), and a
		// $slice is a modification only when it actually trims. A $sort/$slice over an empty array, or a
		// $slice that does not trim, is a no-op.
		out := pushInsert(base, m.vals, m.pushPos)
		changed := len(m.vals) > 0
		if m.pushSort != nil {
			if len(out) > 0 {
				changed = true
			}
			pushSortArray(out, m.pushSort)
		}
		if m.pushSlice != nil {
			before := len(out)
			out = pushSlice(out, *m.pushSlice)
			if len(out) != before {
				changed = true
			}
		}
		if !found {
			return setPath(doc, path, out) // create the field (an empty array when $each:[] and no clauses)
		}
		if !changed {
			return false, nil
		}
		return setPath(doc, path, out)
	case modAddToSet:
		cur, found := getPath(doc, path)
		var base value.Array
		if found {
			arr, ok := cur.(value.Array)
			if !ok {
				return false, mongoerr.Newf(mongoerr.CodeBadValue, "Cannot apply $addToSet to non-array field. Field named '%s' has non-array type %s", lastSeg(path), cur.Type().Name())
			}
			base = arr
		}
		newArr := append(value.Array{}, base...)
		added := false
		for _, v := range m.vals { // append each value not already present (set semantics, in $each order)
			if !containsValue(newArr, v) {
				newArr = append(newArr, v)
				added = true
			}
		}
		if !found {
			return setPath(doc, path, newArr) // created
		}
		if !added {
			return false, nil
		}
		return setPath(doc, path, newArr)
	case modPop:
		cur, st := resolvePath(doc, path)
		if st == pathNonViable {
			return false, nonViablePathErr(path)
		}
		if st == pathAbsent {
			return false, nil // $pop of a (viably) missing field is a no-op
		}
		arr, ok := cur.(value.Array)
		if !ok {
			return false, mongoerr.Newf(mongoerr.CodeTypeMismatch, "Path '%s' contains an element of non-array type '%s'", strings.Join(path, "."), cur.Type().Name())
		}
		if len(arr) == 0 {
			return false, nil
		}
		if m.popFront {
			return setPath(doc, path, append(value.Array{}, arr[1:]...)) // -1: remove first
		}
		return setPath(doc, path, append(value.Array{}, arr[:len(arr)-1]...)) // 1: remove last
	case modPullAll:
		cur, st := resolvePath(doc, path)
		if st == pathNonViable {
			return false, nonViablePathErr(path)
		}
		if st == pathAbsent {
			return false, nil
		}
		arr, ok := cur.(value.Array)
		if !ok {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Cannot apply $pull to a non-array value")
		}
		kept := value.Array{}
		for _, e := range arr {
			if !containsValue(value.Array(m.vals), e) {
				kept = append(kept, e)
			}
		}
		if len(kept) == len(arr) {
			return false, nil // nothing removed
		}
		return setPath(doc, path, kept)
	case modBit:
		// bit_node.cpp: a new (missing) field starts from int32(0); an existing field must be integral,
		// else BadValue. nModified follows SafeNum::isIdentical (a no-op bit op leaves the value unchanged).
		cur, found := getPath(doc, path)
		if !found {
			return setPath(doc, path, applyBitOps(value.Int32(0), m.bitOps))
		}
		if !isIntegral(cur) {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Cannot apply $bit to a value of non-integral type")
		}
		res := applyBitOps(cur, m.bitOps)
		if _, err := setPath(doc, path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil
	case modPull:
		cur, st := resolvePath(doc, path)
		if st == pathNonViable {
			return false, nonViablePathErr(path)
		}
		if st == pathAbsent {
			return false, nil
		}
		arr, ok := cur.(value.Array)
		if !ok {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Cannot apply $pull to a non-array value")
		}
		kept := value.Array{}
		for _, e := range arr {
			match, err := pullMatches(m, e)
			if err != nil {
				return false, err
			}
			if !match {
				kept = append(kept, e)
			}
		}
		if len(kept) == len(arr) {
			return false, nil
		}
		return setPath(doc, path, kept)
	case modCurrentDate:
		// $currentDate sets the field to the current time. The value (NOW) is non-deterministic and
		// non-reproducible across servers — a moncko lib choice — so a fixed type-correct value is
		// stored; mongod sets a fresh now on every apply, so this always counts as a modification.
		var v value.Value
		if m.typeIsDate {
			v = value.Datetime(0)
		} else {
			v = value.Timestamp{T: 1, I: 1}
		}
		if _, err := setPath(doc, path, v); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// parseCurrentDate compiles one $currentDate field spec (current_date_node.cpp init): a boolean (any
// value) selects a Date; {$type: "date"|"timestamp"} selects the type explicitly; anything else is a
// BadValue.
func parseCurrentDate(p []string, arg bson.RawValue) (modifier, error) {
	switch arg.Type {
	case bson.TypeBoolean:
		return modifier{kind: modCurrentDate, path: p, typeIsDate: true}, nil
	case bson.TypeEmbeddedDocument:
		elems, _ := bson.Raw(arg.Document()).Elements()
		if len(elems) == 1 && elems[0].Key() == "$type" {
			s, _ := elems[0].Value().StringValueOK()
			switch s {
			case "date":
				return modifier{kind: modCurrentDate, path: p, typeIsDate: true}, nil
			case "timestamp":
				return modifier{kind: modCurrentDate, path: p, typeIsDate: false}, nil
			}
			return modifier{}, mongoerr.New(mongoerr.CodeBadValue,
				"The '$type' string field is required to be 'date' or 'timestamp': {$currentDate: {field : {$type: 'date'}}}")
		}
		if len(elems) >= 1 {
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue, "Unrecognized $currentDate option: %s", elems[0].Key())
		}
		return modifier{}, mongoerr.New(mongoerr.CodeBadValue,
			"The '$type' string field is required to be 'date' or 'timestamp': {$currentDate: {field : {$type: 'date'}}}")
	default:
		return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
			"%s is not valid type for $currentDate. Please use a boolean ('true') or a $type expression ({$type: 'timestamp/date'}).", arg.Type.String())
	}
}

// parseBit compiles a $bit modifier {field: {and|or|xor: <int/long>}}; all malformed forms are
// BadValue (bit_node.cpp init).
func parseBit(p []string, arg bson.RawValue) (modifier, error) {
	obj, ok := arg.DocumentOK()
	if !ok {
		return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
			"The $bit modifier is not compatible with a %s. You must pass in an embedded document: {$bit: {field: {and/or/xor: #}}", arg.Type.String())
	}
	elems, _ := bson.Raw(obj).Elements()
	var ops []bitOp
	for _, e := range elems {
		k := e.Key()
		if k != "and" && k != "or" && k != "xor" {
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
				"The $bit modifier only supports 'and', 'or', and 'xor', not '%s' which is an unknown operator", k)
		}
		if e.Value().Type != bson.TypeInt32 && e.Value().Type != bson.TypeInt64 {
			return modifier{}, mongoerr.Newf(mongoerr.CodeBadValue,
				"The $bit modifier field must be an Integer(32/64 bit); a '%s' is not supported here", e.Value().Type.String())
		}
		ops = append(ops, bitOp{op: k, operand: decode(e.Value())})
	}
	if len(ops) == 0 {
		return modifier{}, mongoerr.New(mongoerr.CodeBadValue, "You must pass in at least one bitwise operation.")
	}
	return modifier{kind: modBit, path: p, bitOps: ops}, nil
}

// parsePull compiles a $pull modifier, selecting the match mode (pull_node.cpp init): a scalar/array
// spec is value-equality; an object whose first field is a query operator (or a regex) is a predicate
// applied to each element; any other object is a query matched against the element as a document.
func parsePull(p []string, arg bson.RawValue) (modifier, error) {
	if doc, ok := arg.DocumentOK(); ok {
		elems, _ := bson.Raw(doc).Elements()
		if len(elems) > 0 && strings.HasPrefix(elems[0].Key(), "$") {
			m, err := query.Parse(wrapField(arg))
			if err != nil {
				return modifier{}, err
			}
			return modifier{kind: modPull, path: p, pullMode: pullWrapped, matcher: m}, nil
		}
		m, err := query.Parse(bson.Raw(doc))
		if err != nil {
			return modifier{}, err
		}
		return modifier{kind: modPull, path: p, pullMode: pullObject, matcher: m}, nil
	}
	if arg.Type == bson.TypeRegex {
		m, err := query.Parse(wrapField(arg))
		if err != nil {
			return modifier{}, err
		}
		return modifier{kind: modPull, path: p, pullMode: pullWrapped, matcher: m}, nil
	}
	return modifier{kind: modPull, path: p, pullMode: pullEqual, arg: decode(arg)}, nil
}

// pullMatches reports whether an array element should be removed by the $pull modifier.
func pullMatches(m modifier, elem value.Value) (bool, error) {
	switch m.pullMode {
	case pullWrapped:
		d := value.NewDocument()
		d.Set("x", elem)
		return m.matcher.Matches(d, nil)
	case pullObject:
		ed, ok := elem.(*value.Document)
		if !ok {
			return false, nil // a non-operator query cannot match a non-document element
		}
		return m.matcher.Matches(ed, nil)
	default: // pullEqual
		return value.Equal(m.arg, elem), nil
	}
}

// wrapField builds the one-field document {"x": <rv>}, so a $pull predicate / equality spec can be
// matched against an array element via the path-based query layer (the element is bound to "x").
func wrapField(rv bson.RawValue) bson.Raw {
	idx, dst := bsoncore.AppendDocumentStart(nil)
	dst = bsoncore.AppendValueElement(dst, "x", bsoncore.Value{Type: bsoncore.Type(rv.Type), Data: rv.Value})
	dst, _ = bsoncore.AppendDocumentEnd(dst, idx)
	return bson.Raw(dst)
}

func isIntegral(v value.Value) bool {
	switch v.(type) {
	case value.Int32, value.Int64:
		return true
	}
	return false
}

// applyBitOps folds the $bit operations over v (SafeNum bitwise: the result is Int32 only when both
// operands are Int32, else Int64 with the Int32 sign-extended).
func applyBitOps(v value.Value, ops []bitOp) value.Value {
	cur := v
	for _, o := range ops {
		a32, aIs32 := cur.(value.Int32)
		b32, bIs32 := o.operand.(value.Int32)
		if aIs32 && bIs32 {
			x, y := int32(a32), int32(b32)
			switch o.op {
			case "and":
				cur = value.Int32(x & y)
			case "or":
				cur = value.Int32(x | y)
			default:
				cur = value.Int32(x ^ y)
			}
			continue
		}
		x, y := bitLong(cur), bitLong(o.operand)
		switch o.op {
		case "and":
			cur = value.Int64(x & y)
		case "or":
			cur = value.Int64(x | y)
		default:
			cur = value.Int64(x ^ y)
		}
	}
	return cur
}

func bitLong(v value.Value) int64 {
	switch x := v.(type) {
	case value.Int32:
		return int64(x)
	case value.Int64:
		return int64(x)
	}
	return 0
}

// pushInsert returns base with vals inserted contiguously at the $push $position (push_node.cpp
// insertElementsWithPosition): nil or a position past the end appends; a positive position p inserts
// at index p; a negative position counts from the end (-1 inserts before the last element); a position
// at or beyond the start (≤ -len) inserts at the front. An empty vals list leaves base unchanged.
func pushInsert(base value.Array, vals []value.Value, pos *int64) value.Array {
	out := append(value.Array{}, base...)
	if len(vals) == 0 {
		return out
	}
	size := int64(len(base))
	var idx int64
	switch {
	case pos == nil || *pos >= size:
		idx = size
	case *pos >= 0:
		idx = *pos
	case *pos > -size:
		idx = size + *pos
	default:
		idx = 0
	}
	res := make(value.Array, 0, len(base)+len(vals))
	res = append(res, base[:idx]...)
	res = append(res, vals...)
	res = append(res, base[idx:]...)
	return res
}

// pushSortArray sorts arr in place by the $push $sort keys (stable), comparing each element's field
// value (or the whole element when the key path is empty) under the canonical value order.
func pushSortArray(arr value.Array, keys []pushSortKey) {
	sort.SliceStable(arr, func(i, j int) bool {
		for _, k := range keys {
			c := value.Compare(elemField(arr[i], k.path), elemField(arr[j], k.path))
			if c == 0 {
				continue
			}
			if k.desc {
				return c > 0
			}
			return c < 0
		}
		return false
	})
}

// elemField returns the value at the dotted path within an array element (a document descent; Missing
// when absent or non-document), or the element itself for an empty path (whole-element $sort).
func elemField(e value.Value, path []string) value.Value {
	cur := e
	for _, seg := range path {
		d, ok := cur.(*value.Document)
		if !ok {
			return value.Missing{}
		}
		v, found := d.Get(seg)
		if !found {
			return value.Missing{}
		}
		cur = v
	}
	return cur
}

// pushSlice trims arr to abs(n) elements (push_node.cpp): a non-negative n keeps the first abs(n), a
// negative n keeps the last abs(n); n == 0 empties the array. An array already within the limit is
// returned unchanged.
func pushSlice(arr value.Array, n int64) value.Array {
	abs := n
	if abs < 0 {
		abs = -abs
	}
	if int64(len(arr)) <= abs {
		return arr
	}
	if n >= 0 {
		return append(value.Array{}, arr[:abs]...)
	}
	return append(value.Array{}, arr[int64(len(arr))-abs:]...)
}

// lastSeg is the final segment of a dotted path, for the field name in array-operator errors.
func lastSeg(path []string) string { return path[len(path)-1] }

// isPathPrefix reports whether a is a component-wise prefix of b (a ≤ b in length, and a's segments
// match b's leading segments) — mongod's FieldRef::isPrefixOf, used to reject $rename whose source
// and target lie on the same path. Component-wise (not string-wise): "a" is a prefix of "a.0" but
// not of "ab".
func isPathPrefix(a, b []string) bool {
	if len(a) > len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// maxArrayPadding is mongod's pathsupport::kMaxPaddingAllowed: an update may backfill an array with at
// most this many null elements to reach a target index, else CannotBackfillArray.
const maxArrayPadding = 1500000

// resolveArrayIndex parses a path segment as a non-negative array index, mirroring mongod's
// str::parseUnsignedBase10Integer: the first byte must be an ASCII digit and the whole segment must
// parse as an unsigned 32-bit integer. A segment that is not such an index (e.g. "x", "-1", "1a",
// "") is not an array index — against an array it is a non-viable path; against a document it is a
// literal field name.
func resolveArrayIndex(seg string) (int, bool) {
	if seg == "" || seg[0] < '0' || seg[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseUint(seg, 10, 32)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

// pathStatus classifies the result of resolving an update path against a document, mirroring the
// viable/non-viable distinction mongod's pathsupport::findLongestPrefix draws.
type pathStatus int

const (
	pathFound     pathStatus = iota // the leaf exists; its value is returned
	pathAbsent                      // the prefix is viable but the leaf is absent (a no-op for non-creating ops)
	pathNonViable                   // a scalar blocks traversal, or a non-numeric segment indexes an array
)

// resolvePath walks the dotted path and classifies it: pathFound (with the leaf value), pathAbsent
// (a document field that could be created, or an out-of-range array index — both no-ops for a
// non-creating operator), or pathNonViable (a scalar with path remaining, or a non-numeric segment
// against an array — neither could be created even if we wanted to).
func resolvePath(doc *value.Document, path []string) (value.Value, pathStatus) {
	var cur value.Value = doc
	for _, seg := range path {
		switch c := cur.(type) {
		case *value.Document:
			v, found := c.Get(seg)
			if !found {
				return nil, pathAbsent
			}
			cur = v
		case value.Array:
			idx, ok := resolveArrayIndex(seg)
			if !ok {
				return nil, pathNonViable
			}
			if idx >= len(c) {
				return nil, pathAbsent
			}
			cur = c[idx]
		default:
			return nil, pathNonViable
		}
	}
	return cur, pathFound
}

// getPath returns the value at the dotted path, and whether the leaf exists (a creating operator
// distinguishes absent from non-viable via setPath, which errors on the latter; the non-creating
// operators use resolvePath directly).
func getPath(doc *value.Document, path []string) (value.Value, bool) {
	v, st := resolvePath(doc, path)
	return v, st == pathFound
}

// nonViablePathErr is the PathNotViable error a non-creating operator ($pop/$pull/$pullAll and the
// $rename source) raises when its path is blocked by a scalar or indexes an array with a non-numeric
// segment (modifier_node.cpp checkViability). The message text is non-contractual.
func nonViablePathErr(path []string) error {
	return mongoerr.Newf(mongoerr.CodePathNotViable,
		"cannot use the path '%s' to traverse the document", strings.Join(path, "."))
}

// --- positional ($[]) placeholders (field_checker.cpp) ---

// pathIsDynamic reports whether any segment is a positional placeholder — the first-match $, the
// all-positional $[], or a named array filter $[<id>] — which $rename forbids on either endpoint.
func pathIsDynamic(p []string) bool {
	for _, s := range p {
		if s == "$" || (len(s) >= 3 && s[0] == '$' && s[1] == '[' && s[len(s)-1] == ']') {
			return true
		}
	}
	return false
}

// setPath writes v at the dotted path, creating intermediate documents and padding arrays as mongod's
// pathsupport::setElementAtPath does. The root *Document is mutated in place; nested arrays are
// rebuilt and written back into their parent.
func setPath(doc *value.Document, path []string, v value.Value) (bool, error) {
	if _, err := setValueAt(doc, path, v); err != nil {
		return false, err
	}
	return true, nil
}

// setValueAt sets v at path within container (a *Document or Array), returning the possibly-replaced
// container so an Array parent can write back the new slice. Numeric segments index into arrays that
// already exist; freshly created levels are always documents (so a numeric segment under a new level
// becomes a field name), matching pathsupport::createPathAt.
func setValueAt(container value.Value, path []string, v value.Value) (value.Value, error) {
	seg := path[0]
	last := len(path) == 1
	switch c := container.(type) {
	case *value.Document:
		if last {
			c.Set(seg, v)
			return c, nil
		}
		child, found := c.Get(seg)
		if !found {
			c.Set(seg, buildChain(path[1:], v))
			return c, nil
		}
		switch child.(type) {
		case *value.Document, value.Array:
			nc, err := setValueAt(child, path[1:], v)
			if err != nil {
				return nil, err
			}
			c.Set(seg, nc)
			return c, nil
		default:
			return nil, mongoerr.Newf(mongoerr.CodePathNotViable,
				"Cannot create field '%s' in element {%s: %s}", path[1], seg, child.Type().Name())
		}
	case value.Array:
		idx, ok := resolveArrayIndex(seg)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodePathNotViable,
				"Cannot create field '%s' in element (an array)", seg)
		}
		if last {
			if idx < len(c) {
				c[idx] = v
				return c, nil
			}
			return padAndAppend(c, idx, v)
		}
		if idx < len(c) {
			switch c[idx].(type) {
			case *value.Document, value.Array:
				nc, err := setValueAt(c[idx], path[1:], v)
				if err != nil {
					return nil, err
				}
				c[idx] = nc
				return c, nil
			default:
				return nil, mongoerr.Newf(mongoerr.CodePathNotViable,
					"Cannot create field '%s' in element {%s: %s}", path[1], seg, c[idx].Type().Name())
			}
		}
		return padAndAppend(c, idx, buildChain(path[1:], v))
	default:
		return nil, mongoerr.Newf(mongoerr.CodePathNotViable, "Cannot create field '%s' in a scalar element", seg)
	}
}

// buildChain wraps v in a chain of fresh documents for the (all-new) path — every level is a document,
// so a numeric segment here is a literal field name (createPathAt creates objects, never arrays).
func buildChain(path []string, v value.Value) value.Value {
	cur := v
	for i := len(path) - 1; i >= 0; i-- {
		d := value.NewDocument()
		d.Set(path[i], cur)
		cur = d
	}
	return cur
}

// padAndAppend grows arr with null elements up to idx, then sets v at idx (returning a new slice).
// Backfilling more than maxArrayPadding elements is CannotBackfillArray (maybePadTo).
func padAndAppend(arr value.Array, idx int, v value.Value) (value.Array, error) {
	if idx-len(arr) > maxArrayPadding {
		return nil, mongoerr.Newf(mongoerr.CodeCannotBackfillArray,
			"can't backfill more than %d elements", maxArrayPadding)
	}
	out := make(value.Array, 0, idx+1)
	out = append(out, arr...)
	for len(out) < idx {
		out = append(out, value.Null{})
	}
	return append(out, v), nil
}

// unsetPath removes the leaf at the dotted path, returning whether the document changed. On a document
// the field is removed; on an array element it is set to null (unset_node.cpp's special case — the
// array is not shortened, and the element existing makes it a normal modification). A path that does
// not resolve to an existing leaf is a no-op.
func unsetPath(doc *value.Document, path []string) bool {
	var parent value.Value = doc
	if len(path) > 1 {
		p, ok := getPath(doc, path[:len(path)-1])
		if !ok {
			return false
		}
		parent = p
	}
	last := path[len(path)-1]
	switch p := parent.(type) {
	case *value.Document:
		return p.Remove(last)
	case value.Array:
		idx, ok := resolveArrayIndex(last)
		if !ok || idx >= len(p) {
			return false
		}
		p[idx] = value.Null{}
		return true
	default:
		return false
	}
}

// traversesArray reports whether resolving path[:len-1] descends through an array — i.e. whether any
// ancestor container of the leaf is an array. The leaf value itself may be an array; only traversal
// *through* an array is what $rename prohibits. A path whose parent chain is not fully present returns
// false (no existing array was traversed; createPathAt would build documents).
func traversesArray(doc *value.Document, path []string) bool {
	var cur value.Value = doc
	for i := 0; i < len(path)-1; i++ {
		switch c := cur.(type) {
		case *value.Document:
			v, ok := c.Get(path[i])
			if !ok {
				return false
			}
			if _, isArr := v.(value.Array); isArr {
				return true
			}
			cur = v
		case value.Array:
			return true
		default:
			return false
		}
	}
	return false
}
