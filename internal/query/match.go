// Package query is moncko's match-expression AST (architecture §3.3, query.md): the filter language
// for find/update/delete and the pipeline's $match. Parsing is validation (a parsed MatchExpr is, by
// construction, structurally valid); evaluation answers whether a document matches.
//
// The model is path-based and boolean, with implicit array traversal (a leaf predicate over a path
// matches an array element OR the array as a whole) and type-bracketed comparison (a comparison
// matches only within the same canonical type). It runs over the decoded value.Document.
package query

import (
	"math"

	"github.com/greatliontech/moncko/internal/value"
)

// MatchExpr is a parsed match expression. Implemented operators evaluate; the interface is sealed to
// this package (isMatchExpr) so the operator set is closed (architecture §3.2).
type MatchExpr interface {
	// Matches reports whether doc satisfies the expression. The error carries runtime failures
	// (only $expr can produce one; the core operators never do).
	Matches(doc *value.Document) (bool, error)
	isMatchExpr()
}

// cmpOp is a comparison kind.
type cmpOp int

const (
	opEQ cmpOp = iota
	opLT
	opLTE
	opGT
	opGTE
)

// --- path traversal (ElementPath) ---

// candidates resolves a dotted path against root and returns the values a leaf predicate is tested
// against (query.md §5): descending non-leaf arrays element-wise, and at the leaf yielding the field
// value plus — when leafTraverse is set — each element of a leaf array. leafTraverse is false for
// operators that act on the array as a whole ($size, $elemMatch). An absent leaf yields a single
// Missing.
func candidates(root *value.Document, path []string, leafTraverse bool) []value.Value {
	var out []value.Value
	collect(root, path, leafTraverse, &out)
	return out
}

func collect(v value.Value, path []string, leafTraverse bool, out *[]value.Value) {
	switch x := v.(type) {
	case *value.Document:
		fv, ok := x.Get(path[0])
		if !ok {
			fv = value.Missing{}
		}
		if len(path) == 1 { // leaf
			*out = append(*out, fv)
			if leafTraverse {
				if arr, isArr := fv.(value.Array); isArr {
					*out = append(*out, arr...)
				}
			}
			return
		}
		// Descend. A missing or scalar intermediate means the dotted path cannot continue here; mongo's
		// ElementPath yields a single Missing leaf for that (so {a.x: null} and {a.x: {$exists:false}}
		// match a document whose a is absent or non-traversable), not zero candidates.
		switch fv.(type) {
		case *value.Document, value.Array:
			collect(fv, path[1:], leafTraverse, out)
		default:
			*out = append(*out, value.Missing{})
		}
	case value.Array:
		// non-leaf array: map the remaining path over each element
		for _, e := range x {
			collect(e, path, leafTraverse, out)
		}
	default:
		// scalar / Missing with path remaining (reached only via array-element traversal): no candidate
	}
}

// --- leaf base ---

// pathLeaf is embedded by path-predicate operators: it owns the field path and turns a per-element
// predicate into a whole-document Matches by OR-ing over the path's candidates.
type pathLeaf struct {
	path         []string
	leafTraverse bool
}

func (pathLeaf) isMatchExpr() {}

func (l pathLeaf) matchPath(doc *value.Document, pred func(value.Value) bool) bool {
	for _, c := range candidates(doc, l.path, l.leafTraverse) {
		if pred(c) {
			return true
		}
	}
	return false
}

// --- comparison ---

type comparison struct {
	pathLeaf
	op  cmpOp
	rhs value.Value
}

func (c *comparison) matchesElem(e value.Value) bool { return compareMatch(c.op, e, c.rhs) }

func (c *comparison) Matches(doc *value.Document) (bool, error) {
	return c.matchPath(doc, c.matchesElem), nil
}

// compareMatch is mongo's ComparisonMatchExpression::matchesSingleElement: type-bracketed, with the
// null/missing, MinKey/MaxKey, and NaN special cases (expression_leaf.cpp).
func compareMatch(op cmpOp, e, rhs value.Value) bool {
	if e.Type().CanonicalRank() != rhs.Type().CanonicalRank() {
		// null (rhs) vs missing (e): treated the same for EQ/LTE/GTE.
		if rhs.Type() == value.TypeNull {
			if _, missing := e.(value.Missing); missing {
				return op == opEQ || op == opLTE || op == opGTE
			}
		}
		switch rhs.Type() {
		case value.TypeMaxKey:
			return op == opLT || op == opLTE
		case value.TypeMinKey:
			return op == opGT || op == opGTE
		}
		return false
	}
	if op != opEQ && (isNaN(e) || isNaN(rhs)) {
		switch op {
		case opLT, opGT:
			return false
		case opLTE, opGTE:
			return isNaN(e) && isNaN(rhs)
		}
	}
	x := value.Compare(e, rhs)
	switch op {
	case opEQ:
		return x == 0
	case opLT:
		return x < 0
	case opLTE:
		return x <= 0
	case opGT:
		return x > 0
	case opGTE:
		return x >= 0
	}
	return false
}

// isNaN reports whether v is a numeric NaN (double or decimal) — mongo's comparison NaN rules apply
// to any numeric NaN, not just doubles.
func isNaN(v value.Value) bool {
	switch x := v.(type) {
	case value.Double:
		return math.IsNaN(float64(x))
	case value.Decimal:
		return x.IsNaN()
	}
	return false
}

// --- $in / $nin ---

type inNode struct {
	pathLeaf
	values []value.Value
	negate bool // $nin
}

func (n *inNode) matchesElem(e value.Value) bool {
	for _, v := range n.values {
		if compareMatch(opEQ, e, v) {
			return true
		}
	}
	return false
}

func (n *inNode) Matches(doc *value.Document) (bool, error) {
	return n.matchPath(doc, n.matchesElem) != n.negate, nil
}

// --- $exists ---

type existsNode struct {
	pathLeaf
	want bool
}

func (n *existsNode) Matches(doc *value.Document) (bool, error) {
	present := false
	for _, c := range candidates(doc, n.path, n.leafTraverse) {
		if _, missing := c.(value.Missing); !missing {
			present = true
			break
		}
	}
	return present == n.want, nil
}

// --- logical ---

type logical struct {
	kind     logicalKind
	children []MatchExpr
}

type logicalKind int

const (
	kindAnd logicalKind = iota
	kindOr
	kindNor
)

func (*logical) isMatchExpr() {}

func (l *logical) Matches(doc *value.Document) (bool, error) {
	switch l.kind {
	case kindAnd:
		for _, c := range l.children {
			ok, err := c.Matches(doc)
			if err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	case kindOr, kindNor:
		any := false
		for _, c := range l.children {
			ok, err := c.Matches(doc)
			if err != nil {
				return false, err
			}
			if ok {
				any = true
				break
			}
		}
		if l.kind == kindNor {
			return !any, nil
		}
		return any, nil
	}
	return false, nil
}

// --- $not ---

type notNode struct {
	child MatchExpr
}

func (*notNode) isMatchExpr() {}

func (n *notNode) Matches(doc *value.Document) (bool, error) {
	ok, err := n.child.Matches(doc)
	if err != nil {
		return false, err
	}
	return !ok, nil
}
