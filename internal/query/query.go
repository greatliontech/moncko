package query

import (
	"strings"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Parse compiles a filter document into a MatchExpr, validating it as it parses (parse = validation,
// architecture §3): a malformed or unknown operator errors here, before any document is examined, so
// it errors even over an empty collection. A nil or empty filter matches everything.
func Parse(filter bson.Raw) (MatchExpr, error) { return parseInScope(filter, nil) }

// ParseInScope is Parse with correlated variables (a $lookup sub-pipeline's 'let' names) in scope, so
// a $expr referencing $$name validates at parse and resolves the per-input-document binding at match
// time. ParseInScope(filter, nil) is identical to Parse(filter); only the $expr seam consults vars,
// so the variable-free path is byte-identical.
func ParseInScope(filter bson.Raw, vars *expr.Vars) (MatchExpr, error) {
	return parseInScopeMode(filter, vars, false)
}

// ParseInScopeSBE parses a match expression whose $expr comparisons run in the SBE CountDocuments
// context. MongoDB's CountDocuments $match->$group path orders SBE Nothing below MinKey; classic paths
// keep the documented BSON order.
func ParseInScopeSBE(filter bson.Raw, vars *expr.Vars) (MatchExpr, error) {
	return parseInScopeMode(filter, vars, true)
}

func parseInScope(filter bson.Raw, vars *expr.Vars) (MatchExpr, error) {
	return parseInScopeMode(filter, vars, false)
}

func parseInScopeMode(filter bson.Raw, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
	if len(filter) == 0 {
		return matchAll(), nil
	}
	elems, err := filter.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed filter document")
	}
	clauses := make([]MatchExpr, 0, len(elems))
	for _, e := range elems {
		var m MatchExpr
		if strings.HasPrefix(e.Key(), "$") {
			m, err = parsePathless(e.Key(), e.Value(), vars, sbeExpr)
		} else {
			m, err = parseField(e.Key(), e.Value())
		}
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, m)
	}
	if len(clauses) == 1 {
		return clauses[0], nil
	}
	return &logical{kind: kindAnd, children: clauses}, nil
}

func matchAll() MatchExpr { return &logical{kind: kindAnd} }

func leaf(path string) pathLeaf {
	return pathLeaf{path: strings.Split(path, "."), leafTraverse: true}
}

// leafNoTraverse is for operators that act on a leaf array as a whole, not its elements ($size,
// $elemMatch).
func leafNoTraverse(path string) pathLeaf {
	return pathLeaf{path: strings.Split(path, "."), leafTraverse: false}
}

// parseField parses a `path: value` clause: an operator document ({$gt:5}) → its operators on the
// path; a bare regex → $regex (stub); anything else → equality to that value (including equality to a
// non-operator sub-document).
func parseField(path string, rv bson.RawValue) (MatchExpr, error) {
	if rv.Type == bson.TypeRegex {
		return parseRegex(path, rv, bson.RawValue{}) // bare regex on a field: {f: /pat/opts}
	}
	if isOperatorDoc(rv) {
		sub, _ := rv.DocumentOK()
		return parseSub(path, bson.Raw(sub))
	}
	v, err := decodeVal(rv)
	if err != nil {
		return nil, err
	}
	return &comparison{pathLeaf: leaf(path), op: opEQ, rhs: v}, nil
}

// parseSub parses an operator document {$gt:5, $lt:10} into the AND of its path operators. It is only
// called when the first field starts with '$'; a non-'$' field among them is an error.
func parseSub(path string, sub bson.Raw) (MatchExpr, error) {
	elems, err := sub.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed operator document")
	}
	ops := make([]MatchExpr, 0, len(elems))
	// $regex pairs with a sibling $options; handle them together and skip both in the loop.
	regexRV, hasRegex := lookupRV(elems, "$regex")
	optionsRV, hasOptions := lookupRV(elems, "$options")
	if hasOptions && !hasRegex {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$options needs a $regex")
	}
	if hasRegex {
		rn, err := parseRegex(path, regexRV, optionsRV)
		if err != nil {
			return nil, err
		}
		ops = append(ops, rn)
	}
	for _, e := range elems {
		op := e.Key()
		if op == "$regex" || op == "$options" {
			continue // handled above
		}
		if !strings.HasPrefix(op, "$") {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "unknown operator: %s", op)
		}
		m, err := parsePathOp(op, path, e.Value())
		if err != nil {
			return nil, err
		}
		ops = append(ops, m)
	}
	if len(ops) == 1 {
		return ops[0], nil
	}
	return &logical{kind: kindAnd, children: ops}, nil
}

func lookupRV(elems []bson.RawElement, key string) (bson.RawValue, bool) {
	for _, e := range elems {
		if e.Key() == key {
			return e.Value(), true
		}
	}
	return bson.RawValue{}, false
}

func isOperatorDoc(rv bson.RawValue) bool {
	d, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	e, err := bson.Raw(d).IndexErr(0)
	if err != nil {
		return false // empty document → equality to {}, not an operator document
	}
	return strings.HasPrefix(e.Key(), "$")
}

func decodeVal(rv bson.RawValue) (value.Value, error) {
	v, err := value.Decode(rv)
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed value in filter")
	}
	return v, nil
}

// --- path-accepting operator dispatch ---

type pathParser func(path string, rv bson.RawValue) (MatchExpr, error)

// parsePathOp dispatches a path operator ({path: {$op: arg}}). Implemented operators build a node;
// recognized-but-unimplemented operators are loud (define fully, implement incrementally); an unknown
// $op is the "unknown operator" error. This switch is the path-operator surface (the eventual
// scope-ledger source).
func parsePathOp(op, path string, rv bson.RawValue) (MatchExpr, error) {
	switch op {
	case "$eq":
		return cmpParser(opEQ)(path, rv)
	case "$gt":
		return cmpParser(opGT)(path, rv)
	case "$gte":
		return cmpParser(opGTE)(path, rv)
	case "$lt":
		return cmpParser(opLT)(path, rv)
	case "$lte":
		return cmpParser(opLTE)(path, rv)
	case "$ne":
		return neParser(path, rv)
	case "$in":
		return inParser(false)(path, rv)
	case "$nin":
		return inParser(true)(path, rv)
	case "$exists":
		return existsParser(path, rv)
	case "$not":
		return notParser(path, rv)
	case "$size":
		return parseSize(path, rv)
	case "$mod":
		return parseMod(path, rv)
	case "$type":
		return parseType(path, rv)
	case "$all":
		return parseAll(path, rv)
	case "$elemMatch":
		return parseElemMatch(path, rv)
	case "$bitsAllSet":
		return parseBits(bitsAllSet)(path, rv)
	case "$bitsAnySet":
		return parseBits(bitsAnySet)(path, rv)
	case "$bitsAllClear":
		return parseBits(bitsAllClear)(path, rv)
	case "$bitsAnyClear":
		return parseBits(bitsAnyClear)(path, rv)
	case "$regex":
		return parseRegex(path, rv, bson.RawValue{}) // a lone $regex; $regex+$options is paired in parseSub
	case "$options":
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$options needs a $regex")
	case "$geoWithin", "$geoIntersects", "$geoNear", "$near", "$nearSphere", "$within",
		"$_internalEqHash", "$_internalExprEq", "$_internalExprGt", "$_internalExprGte",
		"$_internalExprLt", "$_internalExprLte", "$_internalSchemaAllElemMatchFromIndex",
		"$_internalSchemaBinDataEncryptedType", "$_internalSchemaBinDataSubType",
		"$_internalSchemaEq", "$_internalSchemaFmod", "$_internalSchemaMatchArrayIndex",
		"$_internalSchemaMaxItems", "$_internalSchemaMaxLength", "$_internalSchemaMinItems",
		"$_internalSchemaMinLength", "$_internalSchemaObjectMatch", "$_internalSchemaType",
		"$_internalSchemaUniqueItems":
		return nil, mongoerr.Unimplemented(op)
	default:
		return nil, mongoerr.Newf(mongoerr.CodeBadValue, "unknown operator: %s", op)
	}
}

func cmpParser(op cmpOp) pathParser {
	return func(path string, rv bson.RawValue) (MatchExpr, error) {
		if op != opEQ && rv.Type == bson.TypeRegex {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue,
				"Can't have RegEx as arg to non-equality predicate over field '%s'", path)
		}
		v, err := decodeVal(rv)
		if err != nil {
			return nil, err
		}
		return &comparison{pathLeaf: leaf(path), op: op, rhs: v}, nil
	}
}

// $ne is the negation of $eq (so array-traversal semantics fall out correctly: {a:{$ne:5}} matches a
// document where no element of a equals 5, and where a is missing).
func neParser(path string, rv bson.RawValue) (MatchExpr, error) {
	eq, err := cmpParser(opEQ)(path, rv)
	if err != nil {
		return nil, err
	}
	return &notNode{child: eq}, nil
}

func inParser(negate bool) pathParser {
	return func(path string, rv bson.RawValue) (MatchExpr, error) {
		arr, ok := rv.ArrayOK()
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "$in needs an array")
		}
		elems, err := bson.Raw(arr).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $in array")
		}
		vals := make([]value.Value, 0, len(elems))
		var regexes []*regexNode
		for _, e := range elems {
			if e.Value().Type == bson.TypeRegex {
				// A regex literal in the $in list contributes a regex predicate, not an equality
				// (mongo: parseInExpression collects RegexMatchExpressions, expression_parser.cpp:773).
				rn, err := parseRegex(path, e.Value(), bson.RawValue{})
				if err != nil {
					return nil, err
				}
				regexes = append(regexes, rn.(*regexNode))
				continue
			}
			v, err := decodeVal(e.Value())
			if err != nil {
				return nil, err
			}
			vals = append(vals, v)
		}
		return &inNode{pathLeaf: leaf(path), values: vals, regexes: regexes, negate: negate}, nil
	}
}

func existsParser(path string, rv bson.RawValue) (MatchExpr, error) {
	return &existsNode{pathLeaf: leaf(path), want: truthy(rv)}, nil
}

// truthy is mongo's coercion of a $exists argument to a boolean: false/0/null/undefined are false,
// everything else is true.
func truthy(rv bson.RawValue) bool {
	switch rv.Type {
	case bson.TypeBoolean:
		b, _ := rv.BooleanOK()
		return b
	case bson.TypeNull, bson.TypeUndefined:
		return false
	case bson.TypeInt32:
		return rv.Int32() != 0
	case bson.TypeInt64:
		return rv.Int64() != 0
	case bson.TypeDouble:
		return rv.Double() != 0
	default:
		return true
	}
}

// $not wraps an operator document (or a regex) and negates its whole-document match. A regex argument
// negates the regex match (mongo: parseNot wraps a RegexMatchExpression in a NotMatchExpression,
// expression_parser.cpp:1638).
func notParser(path string, rv bson.RawValue) (MatchExpr, error) {
	if rv.Type == bson.TypeRegex {
		rn, err := parseRegex(path, rv, bson.RawValue{})
		if err != nil {
			return nil, err
		}
		return &notNode{child: rn}, nil
	}
	sub, ok := rv.DocumentOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$not argument must be a regex or an object")
	}
	inner, err := parseSub(path, bson.Raw(sub))
	if err != nil {
		return nil, err
	}
	return &notNode{child: inner}, nil
}

// --- pathless (top-level) operator dispatch ---

// parsePathless dispatches a top-level operator ({$op: ...}). Same three-way shape as path operators.
// vars (nil at top level) carries a $lookup sub-pipeline's correlated variables down to the $expr
// seam and through the $and/$or/$nor recursion, so a nested {$expr: …$$v…} resolves the binding.
func parsePathless(op string, rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
	switch op {
	case "$and":
		return listParser(kindAnd, rv, vars, sbeExpr)
	case "$or":
		return listParser(kindOr, rv, vars, sbeExpr)
	case "$nor":
		return listParser(kindNor, rv, vars, sbeExpr)
	case "$comment":
		return matchAll(), nil // no-op
	case "$expr":
		e, err := expr.ParseWith(rv, vars)
		if err != nil {
			return nil, err
		}
		return &exprMatch{e: e, vars: vars, sbeExpr: sbeExpr}, nil
	case "$alwaysFalse", "$alwaysTrue", "$sampleRate", "$where", "$text", "$jsonSchema",
		"$db", "$id", "$ref", "$_internalBucketGeoWithin", "$_internalPath",
		"$_internalSchemaAllowedProperties", "$_internalSchemaCond", "$_internalSchemaMaxProperties",
		"$_internalSchemaMinProperties", "$_internalSchemaRootDocEq", "$_internalSchemaXor":
		return nil, mongoerr.Unimplemented(op)
	default:
		return nil, mongoerr.Newf(mongoerr.CodeBadValue, "unknown top level operator: %s", op)
	}
}

// exprMatch is the $expr seam into the aggregation-expression engine (architecture §3.3): it
// evaluates an expr.Expr against the document and coerces the result to a bool (value.CoerceToBool —
// mongo's MatchExpression for $expr does exactly this). It is the only matcher node whose evaluation
// can fail at runtime (e.g. $switch with no matching branch and no default). vars (nil outside a
// correlated $lookup sub-pipeline) supplies the per-input-document $$var bindings at match time.
type exprMatch struct {
	e       expr.Expr
	vars    *expr.Vars
	sbeExpr bool
}

func (*exprMatch) isMatchExpr() {}

func (m *exprMatch) Matches(doc *value.Document, _ *posRecorder) (bool, error) {
	v, err := m.e.Eval((&expr.EvalCtx{Root: doc, SBEMissingBeforeMinKey: m.sbeExpr, SBESwitchNoMatchCode: m.sbeExpr}).WithVars(m.vars))
	if err != nil {
		return false, err
	}
	return value.CoerceToBool(v), nil
}

func listParser(kind logicalKind, rv bson.RawValue, vars *expr.Vars, sbeExpr bool) (MatchExpr, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$and/$or/$nor must be an array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $and/$or/$nor array")
	}
	if len(elems) == 0 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$and/$or/$nor argument must be a nonempty array")
	}
	children := make([]MatchExpr, 0, len(elems))
	for _, e := range elems {
		sub, ok := e.Value().DocumentOK()
		if !ok {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "$or/$and/$nor entries need to be full objects")
		}
		m, err := parseInScopeMode(bson.Raw(sub), vars, sbeExpr)
		if err != nil {
			return nil, err
		}
		children = append(children, m)
	}
	return &logical{kind: kind, children: children}, nil
}
