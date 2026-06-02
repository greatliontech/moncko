// Package update is moncko's update AST (architecture §3): the modification language for the update
// and findAndModify commands. An update argument (`u`) is one of three forms (mongo's UpdateType,
// update_driver.h): an operator update ({$set:…,$inc:…} — the default), a replacement document (no
// $-prefixed field), or an aggregation pipeline (an array — not yet implemented). Parsing is
// validation; Apply mutates a value.Document. One Go type per operator, dispatched by a switch.
package update

import (
	"bytes"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Update is a parsed update. Apply modifies doc in place and reports whether it changed; isInsert is
// true when the document is being created by an upsert (so $setOnInsert applies). The interface is
// sealed to this package.
type Update interface {
	Apply(doc *value.Document, isInsert bool) (bool, error)
	// IsReplacement reports whether this is a replacement-style update (a literal document) rather than
	// an operator update — mongod forbids multi:true for replacement-style updates.
	IsReplacement() bool
	isUpdate()
}

// Parse compiles the update argument. An array is a pipeline update (unimplemented-loud); an object
// whose first field starts with '$' is an operator update; any other object is a replacement.
func Parse(rv bson.RawValue) (Update, error) {
	switch rv.Type {
	case bson.TypeArray:
		return nil, mongoerr.Unimplemented("pipeline-style update")
	case bson.TypeEmbeddedDocument:
		doc, _ := rv.DocumentOK()
		return parseObject(bson.Raw(doc))
	default:
		return nil, mongoerr.New(mongoerr.CodeFailedToParse,
			"Update document must be either an object or an array")
	}
}

func parseObject(doc bson.Raw) (Update, error) {
	elems, err := doc.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed update document")
	}
	if len(elems) == 0 {
		return &replacement{doc: value.NewDocument()}, nil // {} replaces with an empty document (keeps _id)
	}
	if !strings.HasPrefix(elems[0].Key(), "$") {
		return parseReplacement(elems)
	}
	return parseOperators(elems)
}

// parseReplacement builds a whole-document replacement. mongod rejects $-prefixed fields and dotted
// field names in a replacement (it is a literal document).
func parseReplacement(elems []bson.RawElement) (Update, error) {
	d := value.NewDocument()
	for _, e := range elems {
		key := e.Key()
		if strings.HasPrefix(key, "$") {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Unknown modifier: %s. Expected a valid update modifier or pipeline-style update specified as an array", key)
		}
		if strings.Contains(key, ".") {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue,
				"The dotted field '%s' in '%s' is not valid for storage.", key, key)
		}
		v, derr := value.Decode(e.Value())
		if derr != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid value in replacement document")
		}
		d.Set(key, v)
	}
	return &replacement{doc: d}, nil
}

// parseOperators builds an operator update: every top-level field must be a $-operator whose value is
// a document of field-path → argument.
func parseOperators(elems []bson.RawElement) (Update, error) {
	u := &operatorUpdate{}
	for _, e := range elems {
		op := e.Key()
		if !strings.HasPrefix(op, "$") {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
				"Unknown modifier: %s. Expected a valid update modifier or pipeline-style update specified as an array", op)
		}
		argDoc, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "Modifiers operate on fields but we found type %s instead. For example: {$mod: {<field>: ...}} not {%s: ...}", e.Value().Type.String(), op)
		}
		fields, ferr := bson.Raw(argDoc).Elements()
		if ferr != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed update operator argument")
		}
		for _, f := range fields {
			m, err := parseModifier(op, f.Key(), f.Value())
			if err != nil {
				return nil, err
			}
			u.mods = append(u.mods, m)
			if m.kind == modSetOnInsert {
				u.hasOnInsert = true
			}
		}
	}
	if len(u.mods) == 0 {
		return nil, mongoerr.New(mongoerr.CodeFailedToParse, "'$' update operator must specify at least one field")
	}
	return u, nil
}

// --- replacement update ---

type replacement struct{ doc *value.Document }

func (*replacement) isUpdate()           {}
func (*replacement) IsReplacement() bool { return true }

// Apply replaces every field except _id with the replacement document's fields (mongod preserves the
// existing _id; the replacement may not specify a different _id, but moncko's command layer guards
// that). It reports whether the whole document actually changed (the empty-replacement path uses this;
// a non-empty replacement's nModified follows mongod's binaryEqual(original, replacement) rule applied
// in the store).
func (r *replacement) Apply(doc *value.Document, _ bool) (bool, error) {
	before, _ := doc.ToRaw()
	id, hasID := doc.Get("_id")
	*doc = *value.NewDocument()
	if hasID {
		doc.Set("_id", id)
	}
	for k, v := range r.doc.All() {
		if k == "_id" {
			continue // _id is preserved from the original
		}
		doc.Set(k, v)
	}
	after, err := doc.ToRaw()
	if err != nil {
		return false, err
	}
	return !bytes.Equal(before, after), nil
}
