package pipeline

import (
	"slices"
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// projExec is a compiled single-document reshape — $project / $addFields / $set / $unset. It mirrors
// mongo r8.0.23's projection executors (projection_node.cpp + {inclusion,exclusion,add_fields}_
// projection_executor.cpp), which share one ProjectionNode tree and differ only in a handful of
// per-mode behaviours. The three modes:
//
//   - addition  ($addFields/$set): output = a copy of the input with the computed fields overlaid.
//   - inclusion ($project, e.g. {a:1}): output keeps only the included paths (+ _id by default) and
//     the computed fields; everything else is dropped.
//   - exclusion ($project {a:0} / $unset): output is the input with the excluded paths removed.
//
// Dotted paths build/traverse nested documents, with implicit array traversal (map over elements)
// and — for the computed phase — scalar→document replacement.
type projExec struct {
	root    *projNode
	mode    projMode
	vars    *expr.Vars // correlated $lookup sub-pipeline variables (nil outside one)
	sbeExpr bool
}

type projMode int

const (
	modeAddition projMode = iota
	modeInclusion
	modeExclusion
)

// projNode is one level of the reshape tree. order holds component names in spec order (mongo's
// _orderToProcessAdditionsAndChildren). A component is exactly one of: a path leaf (an inclusion or
// exclusion, per the mode), a computed-expression leaf, or a child subtree. hasComputed marks a node
// whose subtree contains any computed field (mongo's _subtreeContainsComputedFields).
type projNode struct {
	order       []string
	path        map[string]bool      // path leaves (included if mode=inclusion, excluded if exclusion)
	expr        map[string]expr.Expr // computed-expression leaves
	child       map[string]*projNode
	hasComputed bool
}

func newProjNode() *projNode {
	return &projNode{path: map[string]bool{}, expr: map[string]expr.Expr{}, child: map[string]*projNode{}}
}

// insert places a leaf at the dotted path comps, creating intermediate child nodes. isExpr selects a
// computed leaf (e non-nil) versus a path leaf. A path collision — a leaf where a child is needed, or
// a target already occupied — is mongo's 31250 (the $project path-conflict). $addFields reuses this
// after its own validator (40176) has already rejected conflicts, so 31250 cannot fire for addition.
func (n *projNode) insert(comps []string, isExpr bool, e expr.Expr) error {
	cur := n
	for i, c := range comps {
		if i == len(comps)-1 {
			if cur.child[c] != nil || cur.path[c] || cur.expr[c] != nil {
				return mongoerr.Newf(mongoerr.CodeProjectCollision, "Path collision at %s", strings.Join(comps, "."))
			}
			if isExpr {
				cur.expr[c] = e
			} else {
				cur.path[c] = true
			}
			cur.order = append(cur.order, c)
			return nil
		}
		if cur.path[c] || cur.expr[c] != nil {
			return mongoerr.Newf(mongoerr.CodeProjectCollisionTail,
				"Path collision at %s remaining portion %s", strings.Join(comps, "."), strings.Join(comps[i+1:], "."))
		}
		if cur.child[c] == nil {
			cur.child[c] = newProjNode()
			cur.order = append(cur.order, c)
		}
		cur = cur.child[c]
	}
	return nil
}

// markComputed sets hasComputed on every node whose subtree (this node or any descendant) holds a
// computed-expression leaf, bottom-up.
func (n *projNode) markComputed() bool {
	h := len(n.expr) > 0
	for _, c := range n.child {
		if c.markComputed() {
			h = true
		}
	}
	n.hasComputed = h
	return h
}

// apply reshapes one document. Expressions evaluate against the original input (ctx.Root); the input
// is never mutated (overlays go onto a clone or a fresh document). Inclusion builds a fresh output
// keeping the included paths; exclusion clones and removes the excluded paths; addition clones and
// overlays the computed fields. Duplicate field names are generally MongoDB-undefined, but the sourced
// pipeline-update cases depend on projection's raw fast-path vs materialized occurrence semantics.
func (e *projExec) apply(in *value.Document) (*value.Document, error) {
	rawFastPath := in.RawBacked() && !e.root.hasComputed
	switch e.mode {
	case modeInclusion:
		out := value.NewDocument()
		e.root.applyProjections(in, out, true, rawFastPath)
		if rawFastPath {
			out.MarkRawBacked()
		}
		if e.root.hasComputed {
			ctx := (&expr.EvalCtx{Root: in, SBESwitchNoMatchCode: e.sbeExpr}).WithVars(e.vars)
			if err := e.root.applyExpressions(out, ctx); err != nil {
				return nil, err
			}
		}
		return out, nil
	case modeExclusion:
		// exclusion_projection_executor.h / $unset: each excluded field is REMOVED — its slot dropped
		// (unlike a $set-to-missing tombstone, which keeps the field's slot). The difference is observable
		// when a later pipeline stage re-adds the field: it appends at the end rather than reusing the slot.
		out := in.Clone()
		if !rawFastPath {
			out.MarkMaterialized()
		}
		e.root.applyProjections(in, out, false, rawFastPath)
		if e.root.hasComputed {
			ctx := (&expr.EvalCtx{Root: in, SBESwitchNoMatchCode: e.sbeExpr}).WithVars(e.vars)
			if err := e.root.applyExpressions(out, ctx); err != nil {
				return nil, err
			}
		}
		return out, nil
	default: // addition
		out := in.Clone()
		ctx := (&expr.EvalCtx{Root: in, SBESwitchNoMatchCode: e.sbeExpr}).WithVars(e.vars)
		if err := e.root.applyExpressions(out, ctx); err != nil {
			return nil, err
		}
		return out, nil
	}
}

// applyProjections is the path phase (projection_node.cpp applyProjections): iterate the input fields
// in order, keeping included leaves / recursing children (inclusion), or removing excluded leaves /
// recursing children (exclusion). For inclusion, out starts empty; for exclusion, out is a clone of
// the input, so unmentioned fields survive. An excluded leaf is REMOVED (slot dropped). Raw-backed
// projections follow mongo's BSON fast path: a projection node counts matching occurrences and can stop
// before later duplicate groups. Materialized projections keep scanning and cached removals affect every
// duplicate with that name.
func (n *projNode) applyProjections(in *value.Document, out *value.Document, isIncl bool, rawFastPath bool) {
	limit := 0
	if isIncl || rawFastPath {
		limit = len(n.path) + len(n.child)
	}
	projected := 0
	occurrences := map[string]int{}
	cached := map[string]value.Value{}
	for k, v := range in.All() {
		if !rawFastPath {
			if cv, ok := cached[k]; ok {
				v = cv
			} else {
				cached[k] = v
			}
		}
		matched := false
		switch {
		case n.path[k]:
			matched = true
			if isIncl {
				out.Append(k, v)
			} else {
				out.RemoveProjected(k) // remove one raw occurrence, or all materialized duplicates
			}
		case n.child[k] != nil:
			matched = true
			nv := n.child[k].applyProjectionsToValue(v, isIncl, rawFastPath)
			if isIncl {
				out.Append(k, nv)
			} else if rawFastPath {
				out.SetProjectedOccurrence(k, occurrences[k], nv)
			} else {
				out.SetProjected(k, nv)
			}
		}
		if matched {
			occurrences[k]++
			projected++
			if limit > 0 && projected >= limit {
				break
			}
		}
	}
}

// applyProjectionsToValue descends a child subtree into a field value (projection_node.cpp
// applyProjectionsToValue): a document recurses; an array maps element-wise (aggregate's array
// recursion policy is kRecurseNestedArrays, so nested arrays are descended too) dropping any element
// that becomes Missing unless a computed field needs it later; a scalar is dropped (inclusion) or
// kept (exclusion).
func (n *projNode) applyProjectionsToValue(v value.Value, isIncl bool, rawFastPath bool) value.Value {
	switch x := v.(type) {
	case *value.Document:
		var out *value.Document
		if isIncl {
			out = value.NewDocument()
		} else {
			out = x.Clone()
		}
		if !rawFastPath {
			out.MarkMaterialized()
		}
		n.applyProjections(x, out, isIncl, rawFastPath)
		if rawFastPath && isIncl {
			out.MarkRawBacked()
		}
		return out
	case value.Array:
		out := make(value.Array, 0, len(x))
		for _, el := range x {
			ev := n.applyProjectionsToValue(el, isIncl, rawFastPath)
			if !value.IsMissing(ev) || n.hasComputed {
				out = append(out, ev)
			}
		}
		return out
	default:
		if isIncl {
			return value.Missing{}
		}
		return v
	}
}

// applyExpressions is the computed phase (projection_node.cpp applyExpressions): in spec order,
// evaluate each computed leaf and overlay it, and recurse into each child whose subtree contains
// computed fields (a pure-projection child was already handled in the path phase). Path leaves carry
// no computed work. Expressions read the original root (via ctx); children descend into the value
// already present in out.
func (n *projNode) applyExpressions(out *value.Document, ctx *expr.EvalCtx) error {
	for _, f := range n.order {
		switch {
		case n.child[f] != nil:
			if !n.child[f].hasComputed {
				continue
			}
			cur, _ := out.Get(f)
			nv, err := n.child[f].applyExpressionsToValue(cur, ctx)
			if err != nil {
				return err
			}
			out.SetProjected(f, nv)
		case n.expr[f] != nil:
			v, err := n.expr[f].Eval(ctx)
			if err != nil {
				return err
			}
			out.SetProjected(f, v) // a Missing value ($$REMOVE) becomes a tombstone, dropped by ToRaw
		}
	}
	return nil
}

// applyExpressionsToValue overlays a computed subtree onto an existing value (projection_node.cpp
// applyExpressionsToValue): a document is cloned and overlaid; an array maps element-wise (dropping
// Missing); a scalar/missing is replaced by a fresh document of the computed fields (every node here
// has hasComputed, so this always materialises).
func (n *projNode) applyExpressionsToValue(cur value.Value, ctx *expr.EvalCtx) (value.Value, error) {
	switch x := cur.(type) {
	case *value.Document:
		out := x.Clone()
		if err := n.applyExpressions(out, ctx); err != nil {
			return nil, err
		}
		return out, nil
	case value.Array:
		out := make(value.Array, 0, len(x))
		for _, el := range x {
			nv, err := n.applyExpressionsToValue(el, ctx)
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
		if err := n.applyExpressions(out, ctx); err != nil {
			return nil, err
		}
		return out, nil
	}
}

// stage applies the reshape to each document of the pipeline stream. Documents cross the stage
// boundary as BSON; within the stage they are value.Documents so tombstones and field order are
// exact. Re-serialized output equals mongod value-for-value; server-constructed field order is a
// documented non-contract (testing.md §5).
func (e *projExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	out := make([]bson.Raw, 0, len(docs))
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		res, err := e.apply(doc)
		if err != nil {
			return nil, err
		}
		rb, err := res.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode reshaped document: " + err.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}

// ParseFindProjection compiles a find projection into a raw-document stage. Find allows an empty
// projection {} (a no-op exclusion) and has no correlated variables.
func ParseFindProjection(spec bson.Raw) (RawStage, error) {
	exec, err := parseProject(spec, true, true, nil)
	if err != nil {
		return nil, err
	}
	return exec.stage, nil
}

// --- $addFields / $set ---

// parseAddFields compiles a $addFields/$set spec (mode=addition). Validation runs first (mirroring
// mongo's ProjectionSpecValidator, which executes before the tree is built), so a path conflict or a
// malformed sub-spec outranks an expression parse error.
func parseAddFields(spec bson.Raw, vars *expr.Vars) (*projExec, error) {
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
	root := newProjNode()
	for _, e := range elems {
		comps, _ := fieldPathComponents(e.Key())
		if err := addFieldsBuild(root, comps, e.Value(), vars); err != nil {
			return nil, err
		}
	}
	root.markComputed()
	return &projExec{root: root, mode: modeAddition, vars: vars}, nil
}

// addFieldsBuild parses one $addFields spec element into the tree: a $-prefixed object is an operator
// expression, an empty object is an object-literal expression, any other object recurses as a nested
// sub-specification, and anything else is an operand expression. (Validation already ran.) vars (nil
// outside a correlated $lookup sub-pipeline) lets a computed field reference $$var.
func addFieldsBuild(root *projNode, prefix []string, val bson.RawValue, vars *expr.Vars) error {
	if doc, ok := val.DocumentOK(); ok {
		sub := bson.Raw(doc)
		sel, _ := sub.Elements()
		if len(sel) > 0 && strings.HasPrefix(sel[0].Key(), "$") {
			e, err := expr.ParseWith(val, vars) // operator expression
			if err != nil {
				return err
			}
			return root.insert(prefix, true, e)
		}
		if len(sel) == 0 {
			e, _ := expr.ParseWith(val, vars) // {} → empty-document object literal
			return root.insert(prefix, true, e)
		}
		for _, e := range sel {
			child := append(append([]string{}, prefix...), e.Key())
			if err := addFieldsBuild(root, child, e.Value(), vars); err != nil {
				return err
			}
		}
		return nil
	}
	e, err := expr.ParseWith(val, vars)
	if err != nil {
		return err
	}
	return root.insert(prefix, true, e)
}

// --- $addFields spec validator (ProjectionSpecValidator) ---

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

// --- $project ---

// projParseCtx threads the inclusion/exclusion determination across a $project spec (mongo's
// ParseContext): the type is fixed by the first non-_id include/exclude/computed field; _id may be
// included or excluded in either mode and does not fix the type on its own.
type projParseCtx struct {
	typeKnown   bool
	inclusion   bool
	find        bool
	hasMeta     bool
	idSpecified bool
	idIncluded  bool
	idExcluded  bool
}

// parseProject compiles a $project / find-projection spec (projection_parser.cpp parseAndAnalyze,
// aggregate subset: no find-only $slice/$elemMatch/positional). It determines the projection
// type, validates inclusion/exclusion mixing, and applies the _id default rules. allowEmpty selects
// the find policy (an empty spec {} is a valid no-op exclusion) versus the aggregate policy (an empty
// $project is 51272).
func parseProject(spec bson.Raw, allowEmpty bool, find bool, vars *expr.Vars) (*projExec, error) {
	elems, err := spec.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $project specification")
	}
	if len(elems) == 0 && !allowEmpty {
		return nil, mongoerr.New(mongoerr.CodeProjectEmpty, "projection specification must have at least one field")
	}
	pc := &projParseCtx{find: find}
	root := newProjNode()
	for _, e := range elems {
		if k := e.Key(); k == "_id" || strings.HasPrefix(k, "_id.") {
			pc.idSpecified = true
		}
		if err := projParseElement(pc, root, e.Key(), e.Value(), vars); err != nil {
			return nil, err
		}
	}
	// Ambiguous specs (only _id, $meta, and/or no inclusions) fall back to mongo's compatibility rules:
	// aggregate {$meta} defaults to inclusion, while find {$meta} is exclusion unless {_id:1} is present.
	if !pc.typeKnown {
		if pc.hasMeta {
			pc.inclusion = !pc.find || pc.idIncluded
		} else {
			pc.inclusion = pc.idIncluded
		}
	}
	// _id default rules: inclusion keeps _id unless excluded; an explicit {_id:1} in an exclusion is
	// redundant (exclusion keeps _id anyway) so its leaf is dropped, leaving every remaining path leaf
	// consistent with the mode.
	if pc.inclusion {
		if !pc.idSpecified {
			root.path["_id"] = true
			root.order = append([]string{"_id"}, root.order...)
		} else if pc.idExcluded {
			root.removeTopLevel("_id")
		}
	} else if pc.idSpecified && pc.idIncluded {
		root.removeTopLevel("_id")
	}
	root.markComputed()
	mode := modeExclusion
	if pc.inclusion {
		mode = modeInclusion
	}
	return &projExec{root: root, mode: mode, vars: vars}, nil
}

// removeTopLevel deletes a top-level leaf/child from the node (used for _id normalization).
func (n *projNode) removeTopLevel(field string) {
	delete(n.path, field)
	delete(n.expr, field)
	delete(n.child, field)
	n.order = slices.DeleteFunc(n.order, func(s string) bool { return s == field })
}

// projParseElement mirrors projection_parser.cpp parseElement (aggregate subset). It classifies each
// spec element as a sub-object (expression or nested sub-projection), an inclusion/exclusion flag, or
// a computed literal, updating the type and tree.
func projParseElement(pc *projParseCtx, root *projNode, key string, val bson.RawValue, vars *expr.Vars) error {
	comps, err := fieldPathComponents(key)
	if err != nil {
		return err
	}
	isTopLevelID := len(comps) == 1 && comps[0] == "_id"

	if doc, ok := val.DocumentOK(); ok {
		sub := bson.Raw(doc)
		sel, _ := sub.Elements()
		if len(sel) == 1 && strings.HasPrefix(sel[0].Key(), "$") { // an expression (computed field)
			isMeta := sel[0].Key() == "$meta"
			if pc.typeKnown && !pc.inclusion && !isMeta {
				return mongoerr.New(mongoerr.CodeProjectExprInExcl, "Cannot use expression other than $meta in exclusion projection")
			}
			if isMeta {
				pc.hasMeta = true
			} else {
				pc.typeKnown, pc.inclusion = true, true
			}
			e, perr := expr.ParseWith(val, vars)
			if perr != nil {
				return perr
			}
			return root.insert(comps, true, e)
		}
		if len(sel) == 0 {
			return mongoerr.Newf(mongoerr.CodeProjectEmptySubObj, "Invalid empty sub-projection: %s", key)
		}
		for _, se := range sel { // nested sub-projection
			if strings.HasPrefix(se.Key(), "$") {
				return mongoerr.Newf(mongoerr.CodeFieldPathDollar, "FieldPath field names may not start with '$', given '%s'.", se.Key())
			}
			if err := projParseElement(pc, root, key+"."+se.Key(), se.Value(), vars); err != nil {
				return err
			}
		}
		return nil
	}

	v, derr := value.Decode(val)
	if derr != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "invalid projection value")
	}
	if _, isBool := v.(value.Bool); isBool || value.IsNumeric(v) {
		if value.CoerceToBool(v) { // inclusion flag
			if err := root.insert(comps, false, nil); err != nil {
				return err
			}
			if isTopLevelID {
				pc.idIncluded = true
			} else {
				if pc.typeKnown && !pc.inclusion {
					return mongoerr.Newf(mongoerr.CodeProjectInclInExcl, "Cannot do inclusion on field %s in exclusion projection", key)
				}
				pc.typeKnown, pc.inclusion = true, true
			}
			return nil
		}
		// exclusion flag
		if err := root.insert(comps, false, nil); err != nil {
			return err
		}
		if isTopLevelID {
			pc.idExcluded = true
		} else {
			if pc.typeKnown && pc.inclusion {
				return mongoerr.Newf(mongoerr.CodeProjectExclInIncl, "Cannot do exclusion on field %s in inclusion projection", key)
			}
			pc.typeKnown, pc.inclusion = true, false
		}
		return nil
	}

	// A literal value (string/null/date/…) is a computed field — inclusion only.
	if pc.typeKnown && !pc.inclusion {
		return mongoerr.Newf(mongoerr.CodeProjectLiteralInExcl, "Cannot use an expression in an exclusion projection at %s", key)
	}
	pc.typeKnown, pc.inclusion = true, true
	e, perr := expr.ParseWith(val, vars)
	if perr != nil {
		return perr
	}
	return root.insert(comps, true, e)
}

// --- $unset ---

// parseUnset compiles a $unset spec: a string, or an array of strings, naming the (possibly dotted)
// fields to remove. It is sugar for an exclusion projection {field:0,…} (document_source_project.cpp
// buildExclusionProjectionSpecification), so it reuses the exclusion tree and its 31250 collision rule.
func parseUnset(val bson.RawValue) (*projExec, error) {
	var fields []string
	switch val.Type {
	case bson.TypeString:
		s, _ := val.StringValueOK()
		fields = []string{s}
	case bson.TypeArray:
		arr, _ := val.ArrayOK()
		elems, _ := bson.Raw(arr).Elements()
		for _, e := range elems {
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeUnsetNonString, "$unset specification must be a string or an array containing only string values")
			}
			fields = append(fields, s)
		}
	default:
		return nil, mongoerr.New(mongoerr.CodeUnsetType, "$unset specification must be a string or an array")
	}
	if len(fields) == 0 {
		return nil, mongoerr.New(mongoerr.CodeUnsetEmpty, "$unset specification must be a string or an array with at least one field")
	}
	root := newProjNode()
	for _, f := range fields {
		comps, err := fieldPathComponents(f)
		if err != nil {
			return nil, err
		}
		if err := root.insert(comps, false, nil); err != nil {
			return nil, err
		}
	}
	root.markComputed()
	return &projExec{root: root, mode: modeExclusion}, nil
}
