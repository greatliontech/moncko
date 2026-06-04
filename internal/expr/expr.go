// Package expr is moncko's aggregation-expression AST (architecture §3, expr.md): the value language
// of $project/$group/$addFields and the query layer's $expr. Parsing a node IS its validation (arity,
// shape, unknown operator, undefined variable are parse errors); Optimize constant-folds (surfacing
// constant errors at parse time); Eval runs the node over an EvalCtx. One Go type per operator,
// dispatched by a switch; the interface is sealed to this package.
package expr

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// Expr is a parsed aggregation-expression node.
type Expr interface {
	Eval(*EvalCtx) (value.Value, error)
	Optimize() (Expr, error)
	isExpr()
}

// EvalCtx is the evaluation environment: the root document ($$ROOT), the current document ($$CURRENT
// and bare field paths), $$NOW, and the user-variable scope chain. Current is nil for every ordinary
// stage (where $$CURRENT ≡ $$ROOT ≡ the input document); only $redact rebinds it, descending $$CURRENT
// through sub-documents while $$ROOT stays the top-level document.
type EvalCtx struct {
	Root                   *value.Document
	Current                *value.Document
	Now                    value.Value
	SBEMissingBeforeMinKey bool // CountDocuments' SBE $match->$group path orders Nothing below MinKey
	SBESwitchNoMatchCode   bool // SBE $group path reports 7158303 for no-default $switch
	vars                   *scope
}

// current is the document a bare field path / $$CURRENT resolves against — Current when $redact has
// rebound it, else Root.
func (c *EvalCtx) current() *value.Document {
	if c.Current != nil {
		return c.Current
	}
	return c.Root
}

type scope struct {
	name   string
	val    value.Value
	parent *scope
}

func (s *scope) lookup(name string) (value.Value, bool) {
	for ; s != nil; s = s.parent {
		if s.name == name {
			return s.val, true
		}
	}
	return nil, false
}

// withVar returns a child EvalCtx with name bound to v (for $let / $map).
func (c *EvalCtx) withVar(name string, v value.Value) *EvalCtx {
	nc := *c
	nc.vars = &scope{name: name, val: v, parent: c.vars}
	return &nc
}

// parseCtx tracks the user variables in lexical scope at parse time, for $$var validation (17276).
type parseCtx struct {
	vars map[string]bool
}

func (p *parseCtx) withVar(name string) *parseCtx {
	m := make(map[string]bool, len(p.vars)+1)
	for k := range p.vars {
		m[k] = true
	}
	m[name] = true
	return &parseCtx{vars: m}
}

// Vars is the per-run correlated-variable cell for a $lookup sub-pipeline — moncko's collapse of
// mongod's mutable Variables in the shared ExpressionContext (variables.cpp copyToExpCtx +
// setConstantValue): the declared names are fixed at parse (so $$name validates, 17276) and the
// values are re-bound per input document (Bind) before each sub-pipeline run. A nil *Vars means "no
// correlated variables"; every top-level (variable-free) call passes nil and is byte-identical to
// the variable-free path. moncko aggregates single-threaded, so the single mutable cell read by
// WithVars during one sequential sub-pipeline run is sound (the faithful collapse — no finer
// concurrency than mongod's per-document re-set).
type Vars struct {
	parent *Vars           // enclosing correlated/nested scope; nil at the top level
	order  []string        // declared names, in declaration order
	names  map[string]bool // same set, for parse-time $$name validation
	vals   []value.Value   // current per-input-document bindings (nil until Bind)
}

// NewVars declares the correlated variable names (a $lookup 'let' block's names, already validated
// via ValidateVarName), in declaration order.
func NewVars(names []string) *Vars {
	return NewNestedVars(nil, names)
}

// NewNestedVars declares a scope whose variables shadow names from parent while still leaving all parent
// bindings visible to parsing and evaluation. This models nested $lookup scopes and $redact's local
// sentinels over an enclosing correlated $lookup scope.
func NewNestedVars(parent *Vars, names []string) *Vars {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return &Vars{parent: parent, order: append([]string(nil), names...), names: set}
}

// Bind sets the current values of the declared variables (vals aligned with the NewVars order), read
// by WithVars during the sub-pipeline run for one input document. It rebuilds the scope chain, so a
// later Bind fully replaces the previous document's bindings.
func (v *Vars) Bind(vals []value.Value) {
	v.vals = append(v.vals[:0], vals...)
}

// Parse compiles a BSON expression value into an Expr and constant-folds it, so a constant type error
// surfaces here (at parse). The top-level caller starts with no user variables in scope.
func Parse(rv bson.RawValue) (Expr, error) { return ParseWith(rv, nil) }

// ParseWith is Parse with a set of correlated variables pre-declared in scope (a $lookup
// sub-pipeline's 'let' names), so an expression referencing $$name validates here instead of erroring
// 17276. ParseWith(rv, nil) is identical to Parse(rv).
func ParseWith(rv bson.RawValue, v *Vars) (Expr, error) {
	pc := &parseCtx{vars: map[string]bool{}}
	if v != nil {
		v.addNames(pc.vars)
	}
	e, err := parseOperand(rv, pc)
	if err != nil {
		return nil, err
	}
	return e.Optimize()
}

// WithVars returns a child EvalCtx whose user-variable scope is v's current per-document bindings (the
// base on which $let/$map then chain). WithVars(nil) returns the receiver unchanged, so every
// variable-free call path is untouched.
func (c *EvalCtx) WithVars(v *Vars) *EvalCtx {
	if v == nil {
		return c
	}
	nc := *c
	nc.vars = v.scope()
	return &nc
}

func (v *Vars) addNames(out map[string]bool) {
	if v.parent != nil {
		v.parent.addNames(out)
	}
	for n := range v.names {
		out[n] = true
	}
}

func (v *Vars) scope() *scope {
	var sc *scope
	if v.parent != nil {
		sc = v.parent.scope()
	}
	for i, n := range v.order {
		if i >= len(v.vals) {
			break
		}
		sc = &scope{name: n, val: v.vals[i], parent: sc}
	}
	return sc
}

// ValidateVarName exposes validateVarName (variableValidation::validateNameForUserWrite) for the
// command layer's $lookup 'let' name check; an invalid name is FailedToParse (9).
func ValidateVarName(name string) error { return validateVarName(name) }

// ConstValue reports the constant value of e if it is a constant after Optimize (a literal, or any
// subtree the optimizer folded to one), as mongod's dynamic_cast<ExpressionConstant*> does after
// optimize(). It lets the command layer apply mongod's parse-time constant checks — the
// $setWindowFields partitionBy array reject (TypeMismatch) and the window-bound constant requirement
// — without re-deriving constness. A non-constant Expr returns (nil, false).
func ConstValue(e Expr) (value.Value, bool) {
	if c, ok := e.(*constant); ok {
		return c.v, true
	}
	return nil, false
}

// parseOperand dispatches a BSON value to a node kind (expression.cpp:parseOperand): a $-prefixed
// string is a field path / variable; a single-$-field object is an operator; another object is an
// object literal; an array is an array literal; anything else is a constant.
func parseOperand(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	switch rv.Type {
	case bson.TypeString:
		if s, _ := rv.StringValueOK(); strings.HasPrefix(s, "$") {
			return parseFieldPath(s, pc)
		}
		v, _ := value.Decode(rv)
		return &constant{v}, nil
	case bson.TypeEmbeddedDocument:
		doc, _ := rv.DocumentOK()
		return parseObjectOrExpr(bson.Raw(doc), pc)
	case bson.TypeArray:
		arr, _ := rv.ArrayOK()
		return parseArrayLiteral(bson.Raw(arr), pc)
	default:
		v, err := value.Decode(rv)
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "invalid constant in expression")
		}
		return &constant{v}, nil
	}
}

// parseObjectOrExpr: an object whose first field starts with $ is an operator expression (which must
// have exactly one field, 15983); otherwise it is an object literal.
func parseObjectOrExpr(doc bson.Raw, pc *parseCtx) (Expr, error) {
	elems, err := doc.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed expression object")
	}
	if len(elems) == 0 {
		return &constant{value.NewDocument()}, nil // {} → empty-document constant
	}
	if strings.HasPrefix(elems[0].Key(), "$") {
		if len(elems) != 1 {
			return nil, mongoerr.New(mongoerr.CodeExprWrongFieldCount,
				"an expression specification must contain exactly one field")
		}
		return parseExprOp(elems[0].Key(), elems[0].Value(), pc)
	}
	o := &objectExpr{}
	for _, e := range elems {
		if strings.HasPrefix(e.Key(), "$") {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "field names in an object literal may not start with '$'")
		}
		sub, err := parseOperand(e.Value(), pc)
		if err != nil {
			return nil, err
		}
		o.fields = append(o.fields, objField{e.Key(), sub})
	}
	return o, nil
}

func parseArrayLiteral(arr bson.Raw, pc *parseCtx) (Expr, error) {
	elems, err := arr.Elements()
	if err != nil {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed array expression")
	}
	a := &arrayExpr{elems: make([]Expr, 0, len(elems))}
	for _, e := range elems {
		sub, err := parseOperand(e.Value(), pc)
		if err != nil {
			return nil, err
		}
		a.elems = append(a.elems, sub)
	}
	return a, nil
}

// parseArgs parses an operator's argument(s): an array yields one Expr per element; a non-array is a
// single argument (expression.cpp:parseArguments).
func parseArgs(rv bson.RawValue, pc *parseCtx) ([]Expr, error) {
	if rv.Type == bson.TypeArray {
		arr, _ := rv.ArrayOK()
		elems, err := bson.Raw(arr).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed argument array")
		}
		args := make([]Expr, 0, len(elems))
		for _, e := range elems {
			a, err := parseOperand(e.Value(), pc)
			if err != nil {
				return nil, err
			}
			args = append(args, a)
		}
		return args, nil
	}
	a, err := parseOperand(rv, pc)
	if err != nil {
		return nil, err
	}
	return []Expr{a}, nil
}

// --- constant-fold helpers ---

func isConst(e Expr) bool { _, ok := e.(*constant); return ok }

func optimizeKids(args []Expr) error {
	for i, a := range args {
		oa, err := a.Optimize()
		if err != nil {
			return err
		}
		args[i] = oa
	}
	return nil
}

// foldIfConst returns a folded Constant if every child is constant (evaluating node against an empty
// context — a constant subtree touches no document or variable), surfacing any eval error at parse.
// It returns (nil, nil) when the node is not foldable.
func foldIfConst(node Expr, children []Expr) (Expr, error) {
	for _, c := range children {
		if !isConst(c) {
			return nil, nil
		}
	}
	v, err := node.Eval(&EvalCtx{Root: value.NewDocument()})
	if err != nil {
		return nil, err
	}
	return &constant{v}, nil
}
