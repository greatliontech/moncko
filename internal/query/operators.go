package query

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/mongoregex"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// elemMatcher is a leaf operator that can test a single value (its per-element predicate). It lets
// $elemMatch's value form ({$elemMatch:{$gt:5,$lt:10}}) apply path operators directly to an array
// element.
type elemMatcher interface {
	matchesElem(value.Value) bool
}

// --- $size ---

type sizeNode struct {
	pathLeaf
	n int
}

func (s *sizeNode) matchesElem(e value.Value) bool {
	arr, ok := e.(value.Array)
	return ok && len(arr) == s.n
}

func (s *sizeNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return s.matchPath(doc, s.matchesElem, rec), nil
}

func parseSize(path string, rv bson.RawValue) (MatchExpr, error) {
	n, ok := nonNegativeInt(rv)
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$size needs a non-negative integer")
	}
	return &sizeNode{pathLeaf: leafNoTraverse(path), n: n}, nil
}

// --- $mod ---

type modNode struct {
	pathLeaf
	divisor, remainder int64
}

func (m *modNode) matchesElem(e value.Value) bool {
	v, ok := asInt64Trunc(e)
	return ok && v%m.divisor == m.remainder
}

func (m *modNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return m.matchPath(doc, m.matchesElem, rec), nil
}

func parseMod(path string, rv bson.RawValue) (MatchExpr, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed mod, needs to be an array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil || len(elems) != 2 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed mod, needs exactly two elements")
	}
	div, ok1 := asInt64Trunc(mustDecode(elems[0].Value()))
	rem, ok2 := asInt64Trunc(mustDecode(elems[1].Value()))
	if !ok1 || !ok2 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed mod, divisor and remainder must be numbers")
	}
	if div == 0 {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "divisor cannot be 0")
	}
	return &modNode{pathLeaf: leaf(path), divisor: div, remainder: rem}, nil
}

// --- $type ---

type typeNode struct {
	pathLeaf
	types       map[value.Type]bool
	matchNumber bool // the "number" meta-alias
}

func (n *typeNode) matchesElem(e value.Value) bool {
	t := e.Type()
	if n.types[t] {
		return true
	}
	return n.matchNumber && t.IsNumeric()
}

func (n *typeNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return n.matchPath(doc, n.matchesElem, rec), nil
}

func parseType(path string, rv bson.RawValue) (MatchExpr, error) {
	node := &typeNode{pathLeaf: leaf(path), types: map[value.Type]bool{}}
	add := func(spec bson.RawValue) error {
		switch spec.Type {
		case bson.TypeString:
			alias, _ := spec.StringValueOK()
			if alias == "number" {
				node.matchNumber = true
				return nil
			}
			t, ok := value.TypeFromAlias(alias)
			if !ok {
				return mongoerr.Newf(mongoerr.CodeBadValue, "unknown type name alias: %s", alias)
			}
			node.types[t] = true
			return nil
		case bson.TypeInt32, bson.TypeInt64, bson.TypeDouble:
			t, ok := value.TypeFromNumber(intOf(spec))
			if !ok {
				return mongoerr.Newf(mongoerr.CodeBadValue, "invalid numerical type code: %d", intOf(spec))
			}
			node.types[t] = true
			return nil
		default:
			return mongoerr.New(mongoerr.CodeBadValue, "type must be represented as a number or a string")
		}
	}
	if arr, ok := rv.ArrayOK(); ok {
		elems, err := bson.Raw(arr).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $type array")
		}
		for _, e := range elems {
			if err := add(e.Value()); err != nil {
				return nil, err
			}
		}
	} else if err := add(rv); err != nil {
		return nil, err
	}
	return node, nil
}

// --- $bitsAllSet / $bitsAnySet / $bitsAllClear / $bitsAnyClear (integer values only) ---

type bitsMode int

const (
	bitsAllSet bitsMode = iota
	bitsAnySet
	bitsAllClear
	bitsAnyClear
)

type bitsNode struct {
	pathLeaf
	mask uint64
	mode bitsMode
}

func (b *bitsNode) matchesElem(e value.Value) bool {
	v, ok := asUint64Bits(e)
	if !ok {
		return false
	}
	switch b.mode {
	case bitsAllSet:
		return v&b.mask == b.mask
	case bitsAnySet:
		return v&b.mask != 0
	case bitsAllClear:
		return v&b.mask == 0
	case bitsAnyClear:
		return v&b.mask != b.mask
	}
	return false
}

func (b *bitsNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return b.matchPath(doc, b.matchesElem, rec), nil
}

func parseBits(mode bitsMode) pathParser {
	return func(path string, rv bson.RawValue) (MatchExpr, error) {
		var mask uint64
		switch {
		case rv.Type == bson.TypeInt32 || rv.Type == bson.TypeInt64 || rv.Type == bson.TypeDouble:
			n, ok := asInt64Trunc(mustDecode(rv))
			if !ok || n < 0 {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "$bits mask must be a non-negative integer")
			}
			mask = uint64(n)
		case rv.Type == bson.TypeArray:
			arr, _ := rv.ArrayOK()
			elems, err := bson.Raw(arr).Elements()
			if err != nil {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $bits position array")
			}
			for _, e := range elems {
				pos, ok := nonNegativeInt(e.Value())
				if !ok || pos > 63 {
					return nil, mongoerr.New(mongoerr.CodeBadValue, "$bits positions must be in [0, 63]")
				}
				mask |= 1 << uint(pos)
			}
		default:
			return nil, mongoerr.New(mongoerr.CodeBadValue, "$bits requires a numeric bitmask or an array of bit positions")
		}
		return &bitsNode{pathLeaf: leaf(path), mask: mask, mode: mode}, nil
	}
}

// --- $regex (RE2; PCRE-only constructs are opted-partial-loud, architecture.md §6) ---

type regexNode struct {
	pathLeaf
	re *regexp.Regexp
}

func (n *regexNode) matchesElem(e value.Value) bool {
	s, ok := e.(value.Str)
	return ok && n.re.MatchString(string(s))
}

func (n *regexNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	return n.matchPath(doc, n.matchesElem, rec), nil
}

// parseRegex compiles a $regex (string + $options, or a regex literal) into an RE2 matcher. A pattern
// RE2 cannot compile — a PCRE-only construct (backreferences, lookaround) or the x/extended flag — is
// the accepted opted-partial: loud, never a wrong match.
func parseRegex(path string, regexRV, optionsRV bson.RawValue) (MatchExpr, error) {
	var pattern, options string
	switch regexRV.Type {
	case bson.TypeString:
		pattern, _ = regexRV.StringValueOK()
	case bson.TypeRegex:
		pattern, options, _ = regexRV.RegexOK()
	default:
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$regex has to be a string or a regex")
	}
	if optionsRV.Type == bson.TypeString {
		if options != "" {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "options set in both $regex and $options")
		}
		options, _ = optionsRV.StringValueOK()
	}
	re, err := compileRE2(pattern, options)
	if err != nil {
		return nil, err
	}
	return &regexNode{pathLeaf: leaf(path), re: re}, nil
}

// compileRE2 compiles a $regex pattern via the shared mongoregex engine, mapping every failure to the
// matcher's BadValue code (a pattern/flag RE2 cannot do — a PCRE-only construct or the x flag — is the
// accepted opted-partial: loud, never a wrong match, architecture.md §6).
func compileRE2(pattern, options string) (*regexp.Regexp, error) {
	re, err := mongoregex.Compile(pattern, options)
	if err == nil {
		return re, nil
	}
	var re2 *mongoregex.Error
	if errors.As(err, &re2) {
		switch re2.Kind {
		case mongoregex.FailUnsupported:
			return nil, mongoerr.New(mongoerr.CodeBadValue,
				"moncko: the regex 'x' (extended) option is not supported (RE2; architecture.md §6)")
		case mongoregex.FailBadFlag:
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "invalid regex option: %c", re2.Flag)
		default:
			return nil, mongoerr.Newf(mongoerr.CodeBadValue,
				"moncko: regex not compilable by RE2 (PCRE-only constructs — backreferences, lookaround, x — are unsupported, architecture.md §6): %v", re2.Detail)
		}
	}
	return nil, mongoerr.Newf(mongoerr.CodeBadValue, "moncko: regex compile failed: %v", err)
}

// --- $all (the AND of its element predicates: equality / regex / $elemMatch) ---

// allNode is mongo's representation of $all: an AND of one conjunct per array element, each a leaf
// predicate over the same path (expression_parser.cpp:1508 builds an AndMatchExpression). An empty
// list ({$all:[]}) matches nothing (mongo: AlwaysFalseMatchExpression).
type allNode struct {
	conjuncts []MatchExpr
}

func (*allNode) isMatchExpr() {}

func (a *allNode) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	if len(a.conjuncts) == 0 {
		return false, nil // {$all: []} matches nothing
	}
	for _, c := range a.conjuncts {
		ok, err := c.Matches(doc, rec)
		if err != nil {
			return false, err
		}
		if !ok {
			if rec != nil { // a failed conjunct resets the positional offset (as in $and)
				rec.reset()
			}
			return false, nil
		}
	}
	return true, nil
}

// allForbiddenKeywords is mongo's path-accepting-keyword table (expression_parser.cpp:2293, the
// user-facing subset): in $all's non-$elemMatch mode, an object element whose FIRST field is one of
// these is the "no $ expressions in $all" error. $not is deliberately absent — mongo routes it outside
// that table (parseSubField), so a {$not:…} object element is matched as a literal equality, not
// rejected.
var allForbiddenKeywords = map[string]bool{
	"$all": true, "$bitsAllClear": true, "$bitsAllSet": true, "$bitsAnyClear": true,
	"$bitsAnySet": true, "$elemMatch": true, "$eq": true, "$exists": true,
	"$geoIntersects": true, "$geoNear": true, "$geoWithin": true, "$gt": true, "$gte": true,
	"$in": true, "$lt": true, "$lte": true, "$mod": true, "$ne": true, "$near": true,
	"$nearSphere": true, "$nin": true, "$options": true, "$regex": true, "$size": true,
	"$type": true, "$within": true,
}

func parseAll(path string, rv bson.RawValue) (MatchExpr, error) {
	arr, ok := rv.ArrayOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$all needs an array")
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $all array")
	}

	// $elemMatch mode is keyed off the FIRST element being {$elemMatch: …}; every element must then be
	// {$elemMatch: …}, else "$all/$elemMatch has to be consistent" (expression_parser.cpp:1521).
	if len(elems) > 0 && firstFieldIs(elems[0].Value(), "$elemMatch") {
		conjuncts := make([]MatchExpr, 0, len(elems))
		for _, e := range elems {
			sub, ok := e.Value().DocumentOK()
			if !ok {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "$all/$elemMatch has to be consistent")
			}
			first, err := bson.Raw(sub).IndexErr(0)
			if err != nil || first.Key() != "$elemMatch" {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "$all/$elemMatch has to be consistent")
			}
			em, err := parseElemMatch(path, first.Value())
			if err != nil {
				return nil, err
			}
			conjuncts = append(conjuncts, em)
		}
		return &allNode{conjuncts: conjuncts}, nil
	}

	// Value/regex mode: a regex literal → a regex predicate; an object whose first field is a
	// path-accepting keyword → "no $ expressions in $all"; anything else (scalar or bare {k:v}) →
	// equality (expression_parser.cpp:1555).
	conjuncts := make([]MatchExpr, 0, len(elems))
	for _, e := range elems {
		switch {
		case e.Value().Type == bson.TypeRegex:
			rn, err := parseRegex(path, e.Value(), bson.RawValue{})
			if err != nil {
				return nil, err
			}
			conjuncts = append(conjuncts, rn)
		case isForbiddenAllObject(e.Value()):
			return nil, mongoerr.New(mongoerr.CodeBadValue, "no $ expressions in $all")
		default:
			v, err := decodeVal(e.Value())
			if err != nil {
				return nil, err
			}
			conjuncts = append(conjuncts, &comparison{pathLeaf: leaf(path), op: opEQ, rhs: v})
		}
	}
	return &allNode{conjuncts: conjuncts}, nil
}

// firstFieldIs reports whether rv is an embedded document whose first field has the given key.
func firstFieldIs(rv bson.RawValue, key string) bool {
	d, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	first, err := bson.Raw(d).IndexErr(0)
	return err == nil && first.Key() == key
}

// isForbiddenAllObject reports whether a $all value/regex-mode element is an object whose first field
// is a path-accepting keyword — the "no $ expressions in $all" error (expression_parser.cpp:1562). An
// empty object {} (no first field) and a bare {k:v} are not forbidden — they are equality operands.
func isForbiddenAllObject(rv bson.RawValue) bool {
	d, ok := rv.DocumentOK()
	if !ok {
		return false
	}
	first, err := bson.Raw(d).IndexErr(0)
	if err != nil {
		return false
	}
	return allForbiddenKeywords[first.Key()]
}

// --- $elemMatch (object form: a sub-filter on array elements; value form: predicates on elements) ---

type elemMatchObject struct {
	pathLeaf
	sub MatchExpr
}

func (n *elemMatchObject) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	for _, c := range candidates(doc, n.path, false) {
		arr, ok := c.v.(value.Array)
		if !ok {
			continue
		}
		for i, e := range arr {
			// mongo evaluates the sub-filter against every element that is itself an object or array
			// (BSONElement::isABSONObj); a scalar element is skipped. An array element is viewed as a
			// document with numeric-string keys (BSONElement::Obj()), so a non-numeric sub-path resolves
			// to Missing rather than array-traversing (expression_array.cpp ElemMatchObject::matchesArray).
			var root *value.Document
			switch x := e.(type) {
			case *value.Document:
				root = x
			case value.Array:
				root = arrayAsDocument(x)
			default:
				continue
			}
			m, err := n.sub.Matches(root, nil) // the sub-filter's own offsets do not escape $elemMatch
			if err != nil {
				return false, err
			}
			if m {
				if rec != nil { // $elemMatch records the matching element's index (expression_array.cpp)
					rec.record(i)
				}
				return true, nil
			}
		}
	}
	return false, nil
}

// arrayAsDocument views an array as a document with numeric-string field names ("0","1",…) — how
// mongo exposes a non-document array element to an $elemMatch object sub-filter (BSONElement::Obj()).
func arrayAsDocument(a value.Array) *value.Document {
	d := value.NewDocument()
	for i, e := range a {
		d.Append(strconv.Itoa(i), e)
	}
	return d
}

type elemMatchValue struct {
	pathLeaf
	preds []func(value.Value) bool
}

func (n *elemMatchValue) Matches(doc *value.Document, rec *posRecorder) (bool, error) {
	for _, c := range candidates(doc, n.path, false) {
		arr, ok := c.v.(value.Array)
		if !ok {
			continue
		}
		for i, e := range arr {
			all := true
			for _, p := range n.preds {
				if !p(e) {
					all = false
					break
				}
			}
			if all {
				if rec != nil { // $elemMatch records the matching element's index
					rec.record(i)
				}
				return true, nil
			}
		}
	}
	return false, nil
}

func parseElemMatch(path string, rv bson.RawValue) (MatchExpr, error) {
	sub, ok := rv.DocumentOK()
	if !ok {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "$elemMatch needs an object")
	}
	elems, err := bson.Raw(sub).Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $elemMatch")
	}
	// Value form when the first field is a path operator (not $and/$or/$nor); else object form.
	if len(elems) > 0 && isElemValueForm(elems[0].Key()) {
		preds := make([]func(value.Value) bool, 0, len(elems))
		for _, e := range elems {
			if !strings.HasPrefix(e.Key(), "$") {
				return nil, mongoerr.New(mongoerr.CodeBadValue, "$elemMatch value form mixes operators and fields")
			}
			node, err := parsePathOp(e.Key(), "", e.Value())
			if err != nil {
				return nil, err
			}
			pred, ok := elemPred(node)
			if !ok {
				return nil, mongoerr.Unimplemented(e.Key() + " inside $elemMatch")
			}
			preds = append(preds, pred)
		}
		return &elemMatchValue{pathLeaf: leafNoTraverse(path), preds: preds}, nil
	}
	inner, err := Parse(bson.Raw(sub))
	if err != nil {
		return nil, err
	}
	return &elemMatchObject{pathLeaf: leafNoTraverse(path), sub: inner}, nil
}

func isElemValueForm(firstKey string) bool {
	return strings.HasPrefix(firstKey, "$") &&
		firstKey != "$and" && firstKey != "$or" && firstKey != "$nor"
}

// elemPred extracts the per-element predicate for a $elemMatch value-form operator node, reporting
// false when the node cannot apply per-element. mongo runs each value-form sub-expression's
// matchesSingleElement against every array element (expression_array.cpp:166): leaf operators are
// elemMatchers; $not negates its child's per-element result (NotMatchExpression::matchesSingleElement,
// expression_tree.h:292) — including a multi-operator body, which parseSub builds as an AND whose
// per-element result is the conjunction of its children (AndMatchExpression::matchesSingleElement,
// expression_tree.cpp:542). $or/$nor are MONGO_UNREACHABLE per-element (expression_tree.cpp:589) and
// cannot reach here ($and/$or/$nor are excluded from the value form, and parseSub admits neither under
// $not). Operators with no per-element form ($all, nested $elemMatch) yield false → loud Unimplemented.
func elemPred(node MatchExpr) (func(value.Value) bool, bool) {
	switch n := node.(type) {
	case elemMatcher:
		return n.matchesElem, true
	case *notNode:
		child, ok := elemPred(n.child)
		if !ok {
			return nil, false
		}
		return func(e value.Value) bool { return !child(e) }, true
	case *logical:
		if n.kind != kindAnd {
			return nil, false
		}
		preds := make([]func(value.Value) bool, len(n.children))
		for i, c := range n.children {
			p, ok := elemPred(c)
			if !ok {
				return nil, false
			}
			preds[i] = p
		}
		return func(e value.Value) bool {
			for _, p := range preds {
				if !p(e) {
					return false
				}
			}
			return true
		}, true
	default:
		return nil, false
	}
}

// --- numeric helpers ---

func mustDecode(rv bson.RawValue) value.Value {
	v, err := value.Decode(rv)
	if err != nil {
		return value.Missing{}
	}
	return v
}

func intOf(rv bson.RawValue) int64 {
	switch rv.Type {
	case bson.TypeInt32:
		return int64(rv.Int32())
	case bson.TypeInt64:
		return rv.Int64()
	case bson.TypeDouble:
		return int64(rv.Double())
	default:
		return 0
	}
}

func nonNegativeInt(rv bson.RawValue) (int, bool) {
	switch rv.Type {
	case bson.TypeInt32:
		if rv.Int32() >= 0 {
			return int(rv.Int32()), true
		}
	case bson.TypeInt64:
		if v := rv.Int64(); v >= 0 {
			return int(v), true
		}
	case bson.TypeDouble:
		if v := rv.Double(); v >= 0 && v == math.Trunc(v) {
			return int(v), true
		}
	}
	return 0, false
}

// asInt64Trunc returns the integer part of a numeric value (truncated toward zero), and whether v is
// numeric (and, for Decimal, representable as int64 — mongo's $mod representAs check).
func asInt64Trunc(v value.Value) (int64, bool) {
	switch x := v.(type) {
	case value.Int32:
		return int64(x), true
	case value.Int64:
		return int64(x), true
	case value.Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		tf := math.Trunc(f)
		if tf >= 9223372036854775808.0 || tf < -9223372036854775808.0 { // outside int64 range (mongo's representAs)
			return 0, false
		}
		return int64(tf), true
	case value.Decimal:
		return x.Int64Trunc()
	default:
		return 0, false
	}
}

// asUint64Bits returns the low-64-bit pattern of a $bits target value, and whether v is a target at
// all (matcher/expression_leaf.cpp BitTestMatchExpression::matchesSingleElement). Targets: integers;
// integral, in-int64-range double/decimal (NaN/±Inf, non-integral, or out-of-range yield no match);
// and BinData (its first 8 bytes, little-endian — byte b, bit p%8). The generator stays within bit
// positions [0,63] and ≤8-byte BinData, so the low 64 bits are exactly the testable surface.
func asUint64Bits(v value.Value) (uint64, bool) {
	switch x := v.(type) {
	case value.Int32:
		return uint64(int64(x)), true
	case value.Int64:
		return uint64(int64(x)), true
	case value.Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		if f >= 9223372036854775808.0 || f < -9223372036854775808.0 { // outside int64 range
			return 0, false
		}
		if f != math.Trunc(f) { // non-integral
			return 0, false
		}
		return uint64(int64(f)), true
	case value.Decimal:
		n, ok := x.Int64Exact()
		if !ok {
			return 0, false
		}
		return uint64(n), true
	case value.Binary:
		var bits uint64
		for i := 0; i < len(x.Data) && i < 8; i++ {
			bits |= uint64(x.Data[i]) << (8 * i)
		}
		return bits, true
	default:
		return 0, false
	}
}
