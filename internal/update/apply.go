package update

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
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
)

// modifier is one field modification: an operator, the dotted path it targets, and its argument
// ($rename also carries a destination path).
type modifier struct {
	kind     modKind
	path     []string
	destPath []string
	arg      value.Value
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

// parseModifier compiles one operator field ($op: {path: arg}) into a modifier. The arithmetic
// ($inc/$mul), date ($currentDate), array ($push/$pull/...), and bitwise ($bit) operators are
// recognized but loud-fail until their chunks land; an unrecognized $op is FailedToParse.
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
	case "$currentDate", "$push", "$pull", "$pullAll", "$pop", "$addToSet", "$bit":
		return modifier{}, mongoerr.Unimplemented("update operator " + op)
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
	}
	return false, nil
}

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
