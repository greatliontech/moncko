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
	"strconv"

	"github.com/greatliontech/moncko/internal/value"
)

// MatchExpr is a parsed match expression. Implemented operators evaluate; the interface is sealed to
// this package (isMatchExpr) so the operator set is closed (architecture §3.2).
type MatchExpr interface {
	// Matches reports whether doc satisfies the expression. The error carries runtime failures
	// (only $expr can produce one; the core operators never do). rec, when non-nil, records the
	// positional-$ array offset (mongo's MatchDetails elemMatchKey) during the match; callers that
	// don't need it pass nil and use the bool result alone.
	Matches(doc *value.Document, rec *posRecorder) (bool, error)
	isMatchExpr()
}

// posRecorder captures the positional-$ array offset during a match run — the index of the first
// array element a leaf predicate matched (mongo's MatchDetails::elemMatchKey, expression_path.h). The
// last leaf to record wins (so within an AND a later array predicate overrides an earlier one), an
// $or/$nor subtree never records (mongo passes nullptr details to their children), and a failing AND
// child resets it.
type posRecorder struct {
	key   string
	found bool
}

func (r *posRecorder) record(idx int) { r.key, r.found = strconv.Itoa(idx), true }
func (r *posRecorder) reset()         { r.key, r.found = "", false }

// FirstArrayMatch runs m against doc recording the positional-$ array offset, and returns it as a
// string (mongo re-runs the query with requestElemMatchKey in update_stage.cpp to resolve '$'). found
// is false when the match did not bind to any array element (e.g. it matched the array as a whole or a
// scalar field); the update layer turns that into the "positional operator did not find a match" error.
// doc is expected to already match m (callers run this only for a matched document).
func FirstArrayMatch(m MatchExpr, doc *value.Document) (key string, found bool, err error) {
	rec := &posRecorder{}
	ok, err := m.Matches(doc, rec)
	if err != nil || !ok {
		return "", false, err
	}
	return rec.key, rec.found, nil
}

// candidate is a leaf value a predicate is tested against, with the array offset it carries for the
// positional $ (the index in the outermost array traversed to reach it, or -1 if it came from a plain
// field or the array-as-a-whole at top level).
type candidate struct {
	v   value.Value
	idx int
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
func candidates(root *value.Document, path []string, leafTraverse bool) []candidate {
	var out []candidate
	collect(root, path, leafTraverse, -1, &out)
	return out
}

// collect appends the leaf candidates for path under v, in mongo's ElementIterator order: a traversed
// leaf array yields its ELEMENTS FIRST (each carrying the outermost-array offset) and the array as a
// whole LAST (path.cpp). off is the offset of the outermost array traversed so far (-1 = none yet);
// once set by the first implicit array traversal it propagates unchanged, which is the offset the
// positional $ resolves to (mongo's "use our array offset if we have one, otherwise the subcursor's").
func collect(v value.Value, path []string, leafTraverse bool, off int, out *[]candidate) {
	switch x := v.(type) {
	case *value.Document:
		fv, ok := x.Get(path[0])
		if !ok {
			fv = value.Missing{}
		}
		if len(path) == 1 { // leaf
			if arr, isArr := fv.(value.Array); isArr && leafTraverse {
				for i, e := range arr {
					*out = append(*out, candidate{e, offsetFor(off, i)})
				}
				*out = append(*out, candidate{fv, off}) // the array as a whole, after its elements
				return
			}
			*out = append(*out, candidate{fv, off})
			return
		}
		// Descend. A missing or scalar intermediate means the dotted path cannot continue here; mongo's
		// ElementPath yields a single Missing leaf for that (so {a.x: null} and {a.x: {$exists:false}}
		// match a document whose a is absent or non-traversable), not zero candidates.
		switch fv.(type) {
		case *value.Document, value.Array:
			collect(fv, path[1:], leafTraverse, off, out)
		default:
			*out = append(*out, candidate{value.Missing{}, off})
		}
	case value.Array:
		// Non-leaf array descent, mirroring mongo's BSONElementIterator (path.cpp). Per element:
		//   • a sub-DOCUMENT is traversed with the full remaining path (implicit field traversal),
		//     recording the outermost implicit-array offset for positional-$;
		//   • the element whose INDEX equals an all-digits component is an array-offset match, for ANY
		//     element type (mongo's isArrayOffsetMatch) — a terminal offset yields the element as-is
		//     (mongo's _next.reset(element, EOO): no leaf expansion, no positional offset), a non-terminal
		//     offset descends into it with the rest of the path.
		// A non-object element that is NOT the offset index yields nothing: mongo does not field-descend
		// into array/scalar elements. (This is why {arr.0: 1} over [[1,2],[3]] does NOT match 1 — arr.0
		// is the whole [1,2], not its elements.)
		numIdx, isNum := arrayOffset(path[0])
		for i, e := range x {
			if _, isDoc := e.(*value.Document); isDoc {
				collect(e, path, leafTraverse, offsetFor(off, i), out)
			}
			if isNum && i == numIdx {
				if len(path) == 1 {
					*out = append(*out, candidate{e, off})
				} else {
					collect(e, path[1:], leafTraverse, off, out)
				}
			}
		}
	default:
		// scalar / Missing with path remaining (reached only via array-element traversal): no candidate
	}
}

// arrayOffset reports whether s is a canonical array index — all digits with no redundant leading
// zeros — and returns it. mongo's isArrayOffsetMatch compares the path component by string equality
// with the element's BSON fieldName ("0","1",…), so "01" is all-digits yet matches no element; the
// strconv.Itoa round-trip enforces that canonical form (rejecting "01", "00", and "" while accepting
// "0" and "10").
func arrayOffset(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || strconv.Itoa(n) != s {
		return 0, false
	}
	return n, true
}

// offsetFor returns the inherited outermost-array offset if one is already set, else this array's index
// (the outermost implicit array traversal owns the positional-$ offset).
func offsetFor(inherited, i int) int {
	if inherited >= 0 {
		return inherited
	}
	return i
}

// --- leaf base ---

// pathLeaf is embedded by path-predicate operators: it owns the field path and turns a per-element
// predicate into a whole-document Matches by OR-ing over the path's candidates.
type pathLeaf struct {
	path         []string
	leafTraverse bool
}

func (pathLeaf) isMatchExpr() {}

func (l pathLeaf) matchPath(doc *value.Document, pred func(value.Value) bool, rec *posRecorder) bool {
	for _, c := range candidates(doc, l.path, l.leafTraverse) {
		if pred(c.v) {
			if rec != nil && c.idx >= 0 { // record the offset of the first matching array element
				rec.record(c.idx)
			}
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

func (c *comparison) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return c.matchPath(doc, c.matchesElem, rec), nil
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
	values  []value.Value
	regexes []*regexNode // $in/$nin may list regex literals (mongo: InMatchExpression::_regexes)
	negate  bool         // $nin
}

func (n *inNode) matchesElem(e value.Value) bool {
	for _, v := range n.values {
		if compareMatch(opEQ, e, v) {
			return true
		}
	}
	// An element also matches if it matches any listed regex (mongo: InMatchExpression::
	// matchesSingleElement ORs _equalities with _regexes, expression_leaf.cpp:493).
	for _, r := range n.regexes {
		if r.matchesElem(e) {
			return true
		}
	}
	return false
}

func (n *inNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	// $nin negates the membership test: when it matches (no member found) nothing was recorded, and
	// when a member is found the node returns false so an enclosing AND resets any recording.
	return n.matchPath(doc, n.matchesElem, rec) != n.negate, nil
}

// --- $exists ---

type existsNode struct {
	pathLeaf
	want bool
}

// matchesElem is the per-element form used inside $elemMatch's value form. mongo's
// ExistsMatchExpression::matchesSingleElement is `!eoo` (the element is present), and {$exists:false}
// is NOT(exists) (expression_parser.cpp:1843); an array element is never Missing, so $exists:true
// matches every element and $exists:false matches none. want folds both: present iff want.
func (n *existsNode) matchesElem(e value.Value) bool {
	_, missing := e.(value.Missing)
	return n.want != missing
}

func (n *existsNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	for _, c := range candidates(doc, n.path, n.leafTraverse) {
		if _, missing := c.v.(value.Missing); !missing {
			if rec != nil && n.want && c.idx >= 0 { // $exists:true binds to the first present array element
				rec.record(c.idx)
			}
			return n.want, nil
		}
	}
	return !n.want, nil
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

func (l *logical) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	switch l.kind {
	case kindAnd:
		// $and threads the recorder so an array predicate sets the positional offset; a failing child
		// resets it (mongo's AndMatchExpression::resetOutput).
		for _, c := range l.children {
			ok, err := c.Matches(doc, rec)
			if err != nil {
				return false, err
			}
			if !ok {
				if rec != nil {
					rec.reset()
				}
				return false, nil
			}
		}
		return true, nil
	case kindOr, kindNor:
		// $or/$nor never record a positional offset (mongo passes nullptr details to their children).
		any := false
		for _, c := range l.children {
			ok, err := c.Matches(doc, nil)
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

func (n *notNode) Matches(doc *value.Document, _ *posRecorder) (bool, error) {
	// A $not / $ne match means the child did NOT match, so it never contributes a positional offset
	// (mongo passes nullptr details to the child).
	ok, err := n.child.Matches(doc, nil)
	if err != nil {
		return false, err
	}
	return !ok, nil
}
