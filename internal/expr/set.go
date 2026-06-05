package expr

import (
	"sort"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Set expressions ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset), grounded in
// expression.cpp r8.0.23. Set membership and dedup use the default value comparator — value.Compare /
// value.Equal, which is cross-type numeric (1 == 1.0 == NumberLong(1)) and the same order $sort uses.
// $setUnion and $setIntersection return their result SORTED (mongod builds a std::set<Value> ordered by
// that comparator); $setDifference preserves first-occurrence order from its left operand. All argument
// error codes are probe-verified identical on the SBE aggregate path.

// orderedSet sorts elems by the canonical value order and drops value-equal duplicates, keeping the
// FIRST inserted among equals — mongod's makeOrderedValueSet() (a std::set keyed on the value
// comparator). A stable sort keeps equal elements in insertion order, so adjacent-dedup keeps the
// first-inserted representation (e.g. NumberLong(1) survives over a later 1.0).
func orderedSet(elems value.Array) value.Array {
	out := make(value.Array, len(elems))
	copy(out, elems)
	sort.SliceStable(out, func(i, j int) bool { return value.Compare(out[i], out[j]) < 0 })
	w := 0
	for i := range out {
		if i == 0 || value.Compare(out[w-1], out[i]) != 0 {
			out[w] = out[i]
			w++
		}
	}
	return out[:w]
}

// containsValue reports whether s holds a value equal to x under the value comparator.
func containsValue(s value.Array, x value.Value) bool {
	for _, e := range s {
		if value.Equal(e, x) {
			return true
		}
	}
	return false
}

// optimizeNaryCommutative replicates mongod's ExpressionNary::optimize for a full-associative, commutative
// operator ($setUnion without a collator, $setIntersection). It is observable because among value-equal
// cross-type elements the FIRST inserted survives, so the operand order after optimize decides which
// representation a constant-vs-dynamic clash keeps:
//   - all operands constant → fold the whole expression to one constant (in original order);
//   - otherwise dynamic operands keep their order at the FRONT and the constants go to the BACK, where
//     ≥2 constants are MERGED by evaluating the operator over them now (which surfaces a non-array
//     constant as its error at optimize, before any runtime nullish short-circuit can hide it), while a
//     single constant is appended as-is (its non-array error is deferred to runtime).
//
// makeNode builds a node of the same operator over a given operand list.
//
// optimizeNaryAssociative is the same fold for an associative but NON-commutative operator (e.g. $concat):
// operand order cannot change, so only each run of ≥2 CONSECUTIVE constants is merged in place. This can
// surface a constant-operand error at parse even when an earlier dynamic operand would short-circuit at
// runtime, exactly as ExpressionNary::optimize does. An all-constant expression collapses to one constant.
func optimizeNaryAssociative(args []Expr, makeNode func([]Expr) Expr) (Expr, error) {
	allConst := true
	for _, a := range args {
		if !isConst(a) {
			allConst = false
			break
		}
	}
	if allConst { // ExpressionNary::optimize folds when constOperandCount == size — even a single operand
		v, err := makeNode(args).Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	var out, run []Expr
	flush := func() error {
		switch len(run) {
		case 0:
		case 1:
			out = append(out, run[0]) // a lone constant is kept (its error, if any, defers to runtime)
		default:
			v, err := makeNode(run).Eval(&EvalCtx{Root: value.NewDocument()}) // merge the constant run now
			if err != nil {
				return err
			}
			out = append(out, &constant{v})
		}
		run = nil
		return nil
	}
	for _, a := range args {
		if isConst(a) {
			run = append(run, a)
			continue
		}
		if err := flush(); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return makeNode(out), nil
}

func optimizeNaryCommutative(args []Expr, makeNode func([]Expr) Expr) (Expr, error) {
	var dyn, consts []Expr
	for _, a := range args {
		if isConst(a) {
			consts = append(consts, a)
		} else {
			dyn = append(dyn, a)
		}
	}
	if len(dyn) == 0 { // all constant → fold to a single constant
		v, err := makeNode(args).Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	out := append([]Expr{}, dyn...)
	switch len(consts) {
	case 0:
	case 1:
		out = append(out, consts[0]) // single constant: appended unchanged (error, if any, deferred to runtime)
	default:
		v, err := makeNode(consts).Eval(&EvalCtx{Root: value.NewDocument()}) // merge ≥2 constants now
		if err != nil {
			return nil, err
		}
		out = append(out, &constant{v})
	}
	return makeNode(out), nil
}

// --- $setUnion (variadic) ---

type setUnionExpr struct{ args []Expr }

func (*setUnionExpr) isExpr() {}

func (e *setUnionExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	all := value.Array{}
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil // any nullish operand → null (left-to-right)
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeSetUnionNonArray,
				"All operands of $setUnion must be arrays. One argument is of type: %s", typeName(v))
		}
		all = append(all, arr...)
	}
	return orderedSet(all), nil
}

func (e *setUnionExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	return optimizeNaryCommutative(e.args, func(a []Expr) Expr { return &setUnionExpr{args: a} })
}

// --- $setIntersection (variadic) ---

type setIntersectionExpr struct{ args []Expr }

func (*setIntersectionExpr) isExpr() {}

func (e *setIntersectionExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	inter := value.Array{}
	seeded := false
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeSetIntersectionNonArray,
				"All operands of $setIntersection must be arrays. One argument is of type: %s", typeName(v))
		}
		next := orderedSet(arr) // this operand's set (sorted+deduped)
		switch {
		case !seeded:
			inter = next // seed = first operand's set
			seeded = true
		case len(inter) == 0:
			// empty running intersection short-circuits (mongod: !currentIntersection.empty())
		default:
			// mongod iterates the SMALLER of the two sets and keeps elements present in the larger; the
			// surviving representation among value-equal cross-type elements comes from that smaller set.
			base, other := inter, next
			if len(base) > len(other) {
				base, other = other, base
			}
			kept := base[:0]
			for _, x := range base {
				if containsValue(other, x) {
					kept = append(kept, x)
				}
			}
			inter = kept
		}
	}
	return inter, nil
}

func (e *setIntersectionExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	return optimizeNaryCommutative(e.args, func(a []Expr) Expr { return &setIntersectionExpr{args: a} })
}

// --- $setDifference (arity 2) ---

type setDifferenceExpr struct{ args []Expr }

func (*setDifferenceExpr) isExpr() {}

func (e *setDifferenceExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	lhs, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	rhs, err := e.args[1].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(lhs) || isNullish(rhs) {
		return value.Null{}, nil // nullish either operand → null (before the array checks)
	}
	la, ok := lhs.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetDifferenceArg1,
			"both operands of $setDifference must be arrays. First argument is of type: %s", typeName(lhs))
	}
	ra, ok := rhs.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetDifferenceArg2,
			"both operands of $setDifference must be arrays. Second argument is of type: %s", typeName(rhs))
	}
	out := value.Array{}
	for _, x := range la { // lhs order, minus rhs members, deduped
		if !containsValue(ra, x) && !containsValue(out, x) {
			out = append(out, x)
		}
	}
	return out, nil
}

func (e *setDifferenceExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// --- $setEquals (variadic, >=2) ---

// setEqualsExpr mirrors mongod's ExpressionSetEquals, including its optimize()-time constant caching: the
// FIRST constant operand becomes the lhs (lhsIndex), and every other operand is compared against it,
// returning false on the first mismatch. That short-circuit means a non-array operand AFTER a mismatch is
// never reached, so it does NOT raise 17044 — mongod returns false instead. A constant non-array operand
// is the optimize-time 5887502 (every constant is validated); a non-constant non-array is the runtime
// 17044. There is no nullish→null handling.
type setEqualsExpr struct {
	args     []Expr
	lhsIndex int // first constant operand's index (the cached lhs), or 0 when there is no constant
}

func (*setEqualsExpr) isExpr() {}

func (e *setEqualsExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	lhsVal, err := e.args[e.lhsIndex].Eval(ctx)
	if err != nil {
		return nil, err
	}
	lhsArr, ok := lhsVal.(value.Array) // a constant lhs was already array-validated at optimize (5887502)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetEqualsNonArray,
			"All operands of $setEquals must be arrays. %d-th argument is of type: %s", e.lhsIndex+1, typeName(lhsVal))
	}
	lhs := orderedSet(lhsArr)
	for i, a := range e.args {
		if i == e.lhsIndex {
			continue
		}
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		arr, ok := v.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeSetEqualsNonArray,
				"All operands of $setEquals must be arrays. %d-th argument is of type: %s", i+1, typeName(v))
		}
		if !setEqual(lhs, orderedSet(arr)) {
			return value.Bool(false), nil // short-circuit: later operands (incl. non-arrays) are not reached
		}
	}
	return value.Bool(true), nil
}

// Optimize validates every constant operand (a non-array constant is 5887502, expression.cpp:5211) and
// records the first constant's index as the cached lhs (expression.cpp:5216).
func (e *setEqualsExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	foundConst := false
	for i, a := range e.args {
		if c, ok := a.(*constant); ok {
			if _, isArr := c.v.(value.Array); !isArr {
				return nil, mongoerr.Newf(mongoerr.CodeSetEqualsConstNonArray,
					"All operands of $setEquals must be arrays. %d-th argument is of type: %s", i+1, typeName(c.v))
			}
			if !foundConst {
				e.lhsIndex = i
				foundConst = true
			}
		}
	}
	return e, nil
}

// setEqual reports whether two ordered (sorted+deduped) value sets are equal.
func setEqual(a, b value.Array) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !value.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// --- $setIsSubset (arity 2) ---

// setIsSubsetExpr mirrors mongod's ExpressionSetIsSubset and its constant-RHS optimization. When the
// second operand is a constant (and the whole expression is not all-constant), mongod caches the RHS set
// at optimize() and a non-array constant RHS is 17311 there; in that RHS-cached form a non-array LHS is
// 17310 (not the base runtime 17046). An all-constant expression folds to the base runtime codes
// (17046/17042). A non-constant RHS uses the base runtime codes. There is NO nullish→null handling
// (null operands are non-arrays and raise the code).
type setIsSubsetExpr struct {
	args      []Expr
	rhsCached bool // RHS validated+cached at optimize (mongod's ExpressionSetIsSubset::Optimized)
}

func (*setIsSubsetExpr) isExpr() {}

func (e *setIsSubsetExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	lhs, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	if e.rhsCached {
		// RHS is a known constant array (validated at optimize); only the LHS is checked — code 17310.
		la, ok := lhs.(value.Array)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeSetIsSubsetCachedLhs,
				"both operands of $setIsSubset must be arrays. First argument is of type: %s", typeName(lhs))
		}
		rhs, _ := e.args[1].Eval(ctx) // constant array — cannot error
		return setSubset(la, rhs.(value.Array)), nil
	}
	rhs, err := e.args[1].Eval(ctx) // mongod evaluates both operands before the isArray asserts
	if err != nil {
		return nil, err
	}
	la, ok := lhs.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetIsSubsetArg1,
			"both operands of $setIsSubset must be arrays. First argument is of type: %s", typeName(lhs))
	}
	ra, ok := rhs.(value.Array)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetIsSubsetArg2,
			"both operands of $setIsSubset must be arrays. Second argument is of type: %s", typeName(rhs))
	}
	return setSubset(la, ra), nil
}

func setSubset(la, ra value.Array) value.Value {
	for _, x := range la {
		if !containsValue(ra, x) {
			return value.Bool(false)
		}
	}
	return value.Bool(true)
}

// Optimize replicates ExpressionSetIsSubset::optimize: fold when all-constant (base codes), else if the
// RHS is constant validate it now (17311 if non-array) and switch to the RHS-cached form.
func (e *setIsSubsetExpr) Optimize() (Expr, error) {
	if err := optimizeKids(e.args); err != nil {
		return nil, err
	}
	folded, err := foldIfConst(e, e.args)
	if err != nil || folded != nil {
		return folded, err
	}
	if c, ok := e.args[1].(*constant); ok {
		if _, isArr := c.v.(value.Array); !isArr {
			return nil, mongoerr.Newf(mongoerr.CodeSetIsSubsetConstRhs,
				"both operands of $setIsSubset must be arrays. Second argument is of type: %s", typeName(c.v))
		}
		return &setIsSubsetExpr{args: e.args, rhsCached: true}, nil
	}
	return e, nil
}

// --- parsing (dispatched from parseExprOp) ---

func parseSetUnion(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &setUnionExpr{args: args}, nil // variadic; 0 args → empty set
}

func parseSetIntersection(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &setIntersectionExpr{args: args}, nil // variadic; 0 args → empty set
}

func parseSetDifference(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$setDifference", 2, len(args))
	}
	return &setDifferenceExpr{args: args}, nil
}

func parseSetEquals(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) < 2 {
		return nil, mongoerr.Newf(mongoerr.CodeSetEqualsArity,
			"$setEquals needs at least two arguments had: %d", len(args))
	}
	return &setEqualsExpr{args: args}, nil
}

func parseSetIsSubset(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	if len(args) != 2 {
		return nil, arityErr("$setIsSubset", 2, len(args))
	}
	return &setIsSubsetExpr{args: args}, nil
}
