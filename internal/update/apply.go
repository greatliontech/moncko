package update

import (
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
}

// operatorUpdate is a set of field modifications applied in document order.
type operatorUpdate struct {
	mods        []modifier
	hasOnInsert bool
}

func (*operatorUpdate) isUpdate()           {}
func (*operatorUpdate) IsReplacement() bool { return false }

func (u *operatorUpdate) Apply(doc *value.Document, isInsert bool) (bool, error) {
	changed := false
	for _, m := range u.mods {
		c, err := applyMod(doc, m, isInsert)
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
		if dest == path { // rename_node.cpp: source and target must differ
			return modifier{}, mongoerr.New(mongoerr.CodeBadValue,
				"The source and target field for $rename must differ: "+path)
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
		return parsePushLike(modPush, p, arg)
	case "$addToSet":
		return parsePushLike(modAddToSet, p, arg)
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

// parsePushLike compiles $push / $addToSet: a bare value is one element; a {$each: [...]} document is
// the element list (mongod's PushNode/AddToSetNode). The $push positional/sizing modifiers
// ($slice/$sort/$position) are loud-unimplemented.
func parsePushLike(kind modKind, p []string, arg bson.RawValue) (modifier, error) {
	if doc, ok := arg.DocumentOK(); ok {
		if each, err := bson.Raw(doc).LookupErr("$each"); err == nil {
			arr, isArr := each.ArrayOK()
			if !isArr {
				code := mongoerr.CodeBadValue
				if kind == modAddToSet {
					code = mongoerr.CodeTypeMismatch
				}
				return modifier{}, mongoerr.New(code, "The argument to $each must be an array")
			}
			elems, _ := bson.Raw(doc).Elements()
			for _, e := range elems {
				if e.Key() != "$each" {
					return modifier{}, mongoerr.Unimplemented("$push modifier " + e.Key())
				}
			}
			vals, derr := decodeArrayElems(bson.Raw(arr))
			if derr != nil {
				return modifier{}, derr
			}
			return modifier{kind: kind, path: p, vals: vals}, nil
		}
	}
	return modifier{kind: kind, path: p, vals: []value.Value{decode(arg)}}, nil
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

func applyMod(doc *value.Document, m modifier, isInsert bool) (bool, error) {
	switch m.kind {
	case modSet:
		old, existed := getPath(doc, m.path)
		if _, err := setPath(doc, m.path, m.arg); err != nil {
			return false, err
		}
		return !existed || !value.SameStored(old, m.arg), nil // modified iff the stored value actually changes
	case modSetOnInsert:
		if !isInsert {
			return false, nil
		}
		return setPath(doc, m.path, m.arg)
	case modUnset:
		return unsetPath(doc, m.path), nil
	case modMin:
		if cur, found := getPath(doc, m.path); !found || value.Compare(m.arg, cur) < 0 {
			return setPath(doc, m.path, m.arg)
		}
		return false, nil
	case modMax:
		if cur, found := getPath(doc, m.path); !found || value.Compare(m.arg, cur) > 0 {
			return setPath(doc, m.path, m.arg)
		}
		return false, nil
	case modRename:
		cur, found := getPath(doc, m.path)
		if !found {
			return false, nil // $rename of a missing field is a no-op
		}
		unsetPath(doc, m.path)
		if _, err := setPath(doc, m.destPath, cur); err != nil {
			return false, err
		}
		return true, nil
	case modInc:
		// arithmetic_node.cpp: $inc on a missing field sets it to the increment; on an existing numeric
		// field it adds (commutatively); a non-numeric field is a TypeMismatch. nModified follows the
		// store's byte comparison (a $inc by 0 that preserves the type is a no-op).
		cur, found := getPath(doc, m.path)
		if !found {
			return setPath(doc, m.path, m.arg)
		}
		if !value.IsNumeric(cur) {
			return false, mongoerr.New(mongoerr.CodeTypeMismatch, "Cannot apply $inc to a value of non-numeric type")
		}
		res, ok := value.SafeAdd(cur, m.arg)
		if !ok { // SafeNum int64 overflow → invalid → "Failed to apply" (the doc is left unchanged)
			return false, mongoerr.New(mongoerr.CodeBadValue, "Failed to apply $inc operations to current value")
		}
		if _, err := setPath(doc, m.path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil // SafeNum::isIdentical: NaN-over-NaN is a modification
	case modMul:
		// $mul on a missing field sets it to (factor × 0), typed by the multiplication (arithmetic_node.cpp
		// setValueForNewElement); on an existing numeric field it multiplies; a non-numeric field errors.
		cur, found := getPath(doc, m.path)
		if !found {
			created, _ := value.SafeMul(m.arg, value.Int32(0)) // factor × 0, typed by the multiplication
			return setPath(doc, m.path, created)
		}
		if !value.IsNumeric(cur) {
			return false, mongoerr.New(mongoerr.CodeTypeMismatch, "Cannot apply $mul to a value of non-numeric type")
		}
		res, ok := value.SafeMul(cur, m.arg)
		if !ok {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Failed to apply $mul operations to current value")
		}
		if _, err := setPath(doc, m.path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil
	case modPush:
		cur, found := getPath(doc, m.path)
		if !found {
			return setPath(doc, m.path, append(value.Array{}, m.vals...)) // create [vals...] (empty array if $each:[])
		}
		arr, ok := cur.(value.Array)
		if !ok {
			return false, mongoerr.Newf(mongoerr.CodeBadValue, "The field '%s' must be an array but is of type %s", lastSeg(m.path), cur.Type().Name())
		}
		if len(m.vals) == 0 {
			return false, nil // $push {$each: []} is a no-op
		}
		return setPath(doc, m.path, append(append(value.Array{}, arr...), m.vals...))
	case modAddToSet:
		cur, found := getPath(doc, m.path)
		var base value.Array
		if found {
			arr, ok := cur.(value.Array)
			if !ok {
				return false, mongoerr.Newf(mongoerr.CodeBadValue, "Cannot apply $addToSet to non-array field. Field named '%s' has non-array type %s", lastSeg(m.path), cur.Type().Name())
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
			return setPath(doc, m.path, newArr) // created
		}
		if !added {
			return false, nil
		}
		return setPath(doc, m.path, newArr)
	case modPop:
		cur, found := getPath(doc, m.path)
		if !found {
			return false, nil // $pop of a missing field is a no-op
		}
		arr, ok := cur.(value.Array)
		if !ok {
			return false, mongoerr.Newf(mongoerr.CodeTypeMismatch, "Path '%s' contains an element of non-array type '%s'", strings.Join(m.path, "."), cur.Type().Name())
		}
		if len(arr) == 0 {
			return false, nil
		}
		if m.popFront {
			return setPath(doc, m.path, append(value.Array{}, arr[1:]...)) // -1: remove first
		}
		return setPath(doc, m.path, append(value.Array{}, arr[:len(arr)-1]...)) // 1: remove last
	case modPullAll:
		cur, found := getPath(doc, m.path)
		if !found {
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
		return setPath(doc, m.path, kept)
	case modBit:
		// bit_node.cpp: a new (missing) field starts from int32(0); an existing field must be integral,
		// else BadValue. nModified follows SafeNum::isIdentical (a no-op bit op leaves the value unchanged).
		cur, found := getPath(doc, m.path)
		if !found {
			return setPath(doc, m.path, applyBitOps(value.Int32(0), m.bitOps))
		}
		if !isIntegral(cur) {
			return false, mongoerr.New(mongoerr.CodeBadValue, "Cannot apply $bit to a value of non-integral type")
		}
		res := applyBitOps(cur, m.bitOps)
		if _, err := setPath(doc, m.path, res); err != nil {
			return false, err
		}
		return !value.Identical(res, cur), nil
	case modPull:
		cur, found := getPath(doc, m.path)
		if !found {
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
		return setPath(doc, m.path, kept)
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
		if _, err := setPath(doc, m.path, v); err != nil {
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
		return m.matcher.Matches(d)
	case pullObject:
		ed, ok := elem.(*value.Document)
		if !ok {
			return false, nil // a non-operator query cannot match a non-document element
		}
		return m.matcher.Matches(ed)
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

// lastSeg is the final segment of a dotted path, for the field name in array-operator errors.
func lastSeg(path []string) string { return path[len(path)-1] }

// getPath returns the value at the dotted path through nested documents, and whether it was found.
// (Array traversal is added with the array operators.)
func getPath(doc *value.Document, path []string) (value.Value, bool) {
	var cur value.Value = doc
	for _, seg := range path {
		d, ok := cur.(*value.Document)
		if !ok {
			return nil, false
		}
		v, found := d.Get(seg)
		if !found {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

// setPath writes v at the dotted path, creating intermediate documents. A non-document value blocking
// the path is a PathNotViable error, as mongod's "cannot create field in element".
func setPath(doc *value.Document, path []string, v value.Value) (bool, error) {
	cur := doc
	for i := 0; i < len(path)-1; i++ {
		seg := path[i]
		nv, found := cur.Get(seg)
		if !found {
			sub := value.NewDocument()
			cur.Set(seg, sub)
			cur = sub
			continue
		}
		sub, ok := nv.(*value.Document)
		if !ok {
			return false, mongoerr.Newf(mongoerr.CodePathNotViable,
				"Cannot create field '%s' in element {%s: ...}", path[i+1], seg)
		}
		cur = sub
	}
	cur.Set(path[len(path)-1], v)
	return true, nil
}

// unsetPath removes the field at the dotted path, returning whether it existed.
func unsetPath(doc *value.Document, path []string) bool {
	cur := doc
	for i := 0; i < len(path)-1; i++ {
		nv, found := cur.Get(path[i])
		if !found {
			return false
		}
		sub, ok := nv.(*value.Document)
		if !ok {
			return false
		}
		cur = sub
	}
	return cur.Remove(path[len(path)-1])
}
