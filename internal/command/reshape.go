package command

import (
	"slices"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// addFieldsExec is a compiled $addFields/$set specification — a tree mirroring mongo's
// AddFieldsProjectionExecutor (add_fields_projection_executor.cpp + projection_node.cpp). $addFields
// and $set are exact aliases: each adds or overwrites the named (possibly dotted) fields of every
// input document with the value of a computed expression, leaving all other fields untouched. A
// dotted path builds/traverses nested documents, with implicit array traversal (map over array
// elements) and scalar→document replacement (applying {"a.b":1} to {a:5} yields {a:{b:1}}).
type addFieldsExec struct{ root *addNode }

// addNode is one level of the spec tree. order holds field-name components in spec order (the
// mongo _orderToProcessAdditionsAndChildren); a component is either a leaf expression or a child
// subtree (never both — the spec validator rejects conflicting paths).
type addNode struct {
	order []string             // component names, in spec order
	leaf  map[string]expr.Expr // component → leaf expression
	child map[string]*addNode  // component → nested subtree
}

func newAddNode() *addNode {
	return &addNode{leaf: map[string]expr.Expr{}, child: map[string]*addNode{}}
}

// addExpr inserts a leaf expression at the dotted path comps, creating intermediate child nodes. A
// component reused by a sibling path (e.g. "a.b" then "a.c") shares the child created the first time.
func (n *addNode) addExpr(comps []string, e expr.Expr) {
	cur := n
	for _, c := range comps[:len(comps)-1] {
		if _, ok := cur.child[c]; !ok {
			cur.child[c] = newAddNode()
			cur.order = append(cur.order, c)
		}
		cur = cur.child[c]
	}
	last := comps[len(comps)-1]
	cur.leaf[last] = e
	cur.order = append(cur.order, last)
}

// apply overlays this node's additions onto out (the accumulating output, which started as a clone
// of the input). Expressions evaluate against ctx.Root (the original input document, never the
// evolving output); a child descends into the value already present in out (projection_node.cpp
// applyExpressions). A field set to Missing ($$REMOVE) becomes a tombstone, dropped by ToRaw.
func (n *addNode) apply(out *value.Document, ctx *expr.EvalCtx) error {
	for _, f := range n.order {
		if c, ok := n.child[f]; ok {
			cur, _ := out.Get(f)
			nv, err := c.applyToValue(cur, ctx)
			if err != nil {
				return err
			}
			out.Set(f, nv)
			continue
		}
		v, err := n.leaf[f].Eval(ctx)
		if err != nil {
			return err
		}
		out.Set(f, v)
	}
	return nil
}

// applyToValue descends a child subtree into an existing field value (projection_node.cpp
// applyExpressionsToValue): a document is cloned and overlaid; an array maps element-wise (dropping
// any that go Missing); a scalar/missing is replaced by a fresh document of the computed fields
// (every addNode is on a path to a computed field, so this always materializes a document).
func (n *addNode) applyToValue(cur value.Value, ctx *expr.EvalCtx) (value.Value, error) {
	switch x := cur.(type) {
	case *value.Document:
		out := x.Clone()
		if err := n.apply(out, ctx); err != nil {
			return nil, err
		}
		return out, nil
	case value.Array:
		out := make(value.Array, 0, len(x))
		for _, e := range x {
			nv, err := n.applyToValue(e, ctx)
			if err != nil {
				return nil, err
			}
			if !value.IsMissing(nv) {
				out = append(out, nv)
			}
		}
		return out, nil
	default:
		out := value.NewDocument()
		if err := n.apply(out, ctx); err != nil {
			return nil, err
		}
		return out, nil
	}
}

// stage applies the $addFields/$set transformation to each document of the stream. Documents cross
// the stage boundary as BSON (the pipeline's raw-document model); within the stage they are
// value.Documents so tombstones and field order are exact. Re-serialized output equals mongod's
// value-for-value; server-constructed field order is a documented non-contract (testing.md §5).
func (a *addFieldsExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	out := make([]bson.Raw, 0, len(docs))
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		result := doc.Clone()
		if err := a.root.apply(result, &expr.EvalCtx{Root: doc}); err != nil {
			return nil, err
		}
		rb, err := result.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode reshaped document: " + err.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}

// parseAddFields compiles a $addFields/$set spec. Validation runs first (mirroring mongo's
// ProjectionSpecValidator, which executes before the tree is built), so a path conflict or a
// malformed sub-spec outranks an expression parse error.
func parseAddFields(spec bson.Raw) (*addFieldsExec, error) {
	elems, err := spec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $addFields specification")
	}
	var seen [][]string
	for _, e := range elems {
		comps, err := fieldPathComponents(e.Key())
		if err != nil {
			return nil, err
		}
		if err := projValidateElem(e.Value(), comps, &seen); err != nil {
			return nil, err
		}
	}
	root := newAddNode()
	for _, e := range elems {
		comps, _ := fieldPathComponents(e.Key())
		if err := addFieldsBuild(root, comps, e.Value()); err != nil {
			return nil, err
		}
	}
	return &addFieldsExec{root: root}, nil
}

// addFieldsBuild parses one spec element into the tree: a $-prefixed object is an operator
// expression, an empty object is an object-literal expression, any other object recurses as a nested
// sub-specification, and anything else is an operand expression. (Validation already ran.)
func addFieldsBuild(root *addNode, prefix []string, val bson.RawValue) error {
	if doc, ok := val.DocumentOK(); ok {
		sub := bson.Raw(doc)
		sel, _ := sub.Elements()
		if len(sel) > 0 && strings.HasPrefix(sel[0].Key(), "$") {
			e, err := expr.Parse(val) // operator expression
			if err != nil {
				return err
			}
			root.addExpr(prefix, e)
			return nil
		}
		if len(sel) == 0 {
			e, _ := expr.Parse(val) // {} → empty-document object literal
			root.addExpr(prefix, e)
			return nil
		}
		for _, e := range sel {
			child := append(append([]string{}, prefix...), e.Key())
			if err := addFieldsBuild(root, child, e.Value()); err != nil {
				return err
			}
		}
		return nil
	}
	e, err := expr.Parse(val)
	if err != nil {
		return err
	}
	root.addExpr(prefix, e)
	return nil
}

// projValidateElem mirrors ProjectionSpecValidator::parseElement: an object recurses, anything else
// registers its full path (checking for a conflict). path is the fully-qualified component list.
func projValidateElem(val bson.RawValue, path []string, seen *[][]string) error {
	if doc, ok := val.DocumentOK(); ok {
		return projValidateNested(bson.Raw(doc), path, seen)
	}
	return ensureNoConflict(path, seen)
}

// projValidateNested mirrors ProjectionSpecValidator::parseNestedObject: a $-prefixed first field
// makes the object an expression (which must be its only field, else 40181) registered at the
// prefix; a dotted sub-field name is rejected (40183); otherwise the field recurses one level deeper.
func projValidateNested(obj bson.Raw, prefix []string, seen *[][]string) error {
	elems, err := obj.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed sub-specification")
	}
	for _, e := range elems {
		fn := e.Key()
		if strings.HasPrefix(fn, "$") {
			if len(elems) != 1 {
				return mongoerr.Newf(mongoerr.CodeProjectExprOneField,
					"an expression specification must contain exactly one field, the name of the expression. Found %d fields", len(elems))
			}
			return ensureNoConflict(prefix, seen)
		}
		if strings.Contains(fn, ".") {
			return mongoerr.Newf(mongoerr.CodeProjectDottedSubObj, "cannot use a dotted field name '%s' in a sub object", fn)
		}
		child := append(append([]string{}, prefix...), fn)
		if err := projValidateElem(e.Value(), child, seen); err != nil {
			return err
		}
	}
	return nil
}

// ensureNoConflict registers path, erroring (40176) if it duplicates or prefix-overlaps a previously
// seen path (e.g. 'a' and 'a.b', or 'a.b' twice) — mongo's ProjectionSpecValidator path-conflict rule.
func ensureNoConflict(path []string, seen *[][]string) error {
	for _, s := range *seen {
		if componentPrefix(s, path) || componentPrefix(path, s) {
			return mongoerr.Newf(mongoerr.CodeProjectPathConflict,
				"specification contains two conflicting paths. Cannot specify both '%s' and '%s'",
				strings.Join(s, "."), strings.Join(path, "."))
		}
	}
	*seen = append(*seen, path)
	return nil
}

// componentPrefix reports whether a is a (non-strict) component-wise prefix of b ("a" prefixes "a.b"
// and "a", but not "ab"). Equal paths are prefixes of each other (catches duplicates).
func componentPrefix(a, b []string) bool {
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

// fieldPathComponents splits a (possibly dotted) field name into components, rejecting an empty
// component (mongo's FieldPath 15998); a top-level dotted key is allowed (unlike a dotted sub-field).
func fieldPathComponents(key string) ([]string, error) {
	comps := strings.Split(key, ".")
	if slices.Contains(comps, "") {
		return nil, mongoerr.New(mongoerr.CodeFieldPathEmpty, "FieldPath field names may not be empty strings")
	}
	return comps, nil
}
