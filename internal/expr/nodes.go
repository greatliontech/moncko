package expr

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
)

// --- constant ---

type constant struct{ v value.Value }

func (*constant) isExpr()                              {}
func (c *constant) Eval(*EvalCtx) (value.Value, error) { return c.v, nil }
func (c *constant) Optimize() (Expr, error)            { return c, nil }

// --- field path / variable ($a.b, $$ROOT, $$x.y, $$REMOVE, $$NOW) ---

type fieldPath struct {
	variable string // "" or "CURRENT"/"ROOT" → the root doc; "REMOVE"/"NOW" special; else a user var
	path     []string
}

func (*fieldPath) isExpr() {}

var systemVars = map[string]bool{
	"ROOT": true, "CURRENT": true, "REMOVE": true, "NOW": true, "CLUSTER_TIME": true,
}

func parseFieldPath(s string, pc *parseCtx) (Expr, error) {
	if strings.HasPrefix(s, "$$") {
		rest := s[2:]
		if rest == "" {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "empty variable name")
		}
		parts := strings.Split(rest, ".")
		name := parts[0]
		if !systemVars[name] && !pc.vars[name] {
			return nil, mongoerr.Newf(mongoerr.CodeExprUndefinedVar, "Use of undefined variable: %s", name)
		}
		return &fieldPath{variable: name, path: parts[1:]}, nil
	}
	rest := s[1:]
	if rest == "" {
		return nil, mongoerr.New(mongoerr.CodeBadValue, "'$' by itself is not a valid field path")
	}
	return &fieldPath{variable: "", path: strings.Split(rest, ".")}, nil
}

func (f *fieldPath) Optimize() (Expr, error) {
	if f.variable == "REMOVE" {
		return &constant{value.Missing{}}, nil // $$REMOVE folds to a constant missing
	}
	return f, nil // field paths and other variables depend on the document/context
}

func (f *fieldPath) Eval(c *EvalCtx) (value.Value, error) {
	var base value.Value
	switch f.variable {
	case "", "CURRENT":
		base = c.current()
	case "ROOT":
		base = c.Root
	case "REMOVE":
		return value.Missing{}, nil
	case "NOW", "CLUSTER_TIME":
		base = c.Now
	default:
		v, ok := c.vars.lookup(f.variable)
		if !ok {
			return value.Missing{}, nil // parse validated the name; defensively yield missing
		}
		base = v
	}
	if len(f.path) == 0 {
		return base, nil
	}
	return evalPathFrom(base, f.path, 0), nil
}

// evalPathFrom resolves a dotted path against a value, with mongo's aggregation array semantics
// (expression.cpp evaluatePath/evaluatePathArray): descending an array maps over its document
// elements and COLLECTS the non-missing results into a new array (distinct from the matcher's
// traversal). A scalar/missing mid-path yields Missing.
func evalPathFrom(v value.Value, path []string, i int) value.Value {
	switch x := v.(type) {
	case *value.Document:
		fv, _ := x.Get(path[i])
		if i == len(path)-1 {
			return fv
		}
		switch fc := fv.(type) {
		case *value.Document:
			return evalPathFrom(fc, path, i+1)
		case value.Array:
			return evalPathArray(fc, path, i+1)
		default:
			return value.Missing{}
		}
	case value.Array:
		return evalPathArray(x, path, i)
	default:
		return value.Missing{}
	}
}

func evalPathArray(arr value.Array, path []string, i int) value.Value {
	out := value.Array{}
	for _, e := range arr {
		ed, ok := e.(*value.Document)
		if !ok {
			continue // skip non-objects
		}
		nested := evalPathFrom(ed, path, i)
		if _, missing := nested.(value.Missing); !missing {
			out = append(out, nested)
		}
	}
	return out
}

// --- object literal {a: <expr>, b: <expr>} ---

type objField struct {
	key string
	val Expr
}

type objectExpr struct{ fields []objField }

func (*objectExpr) isExpr() {}

func (o *objectExpr) Eval(c *EvalCtx) (value.Value, error) {
	d := value.NewDocument()
	for _, f := range o.fields {
		v, err := f.val.Eval(c)
		if err != nil {
			return nil, err
		}
		d.Set(f.key, v) // a Missing value is a tombstone (omitted on serialization)
	}
	return d, nil
}

func (o *objectExpr) Optimize() (Expr, error) {
	allConst := true
	for i := range o.fields {
		ov, err := o.fields[i].val.Optimize()
		if err != nil {
			return nil, err
		}
		o.fields[i].val = ov
		if !isConst(ov) {
			allConst = false
		}
	}
	if allConst {
		v, err := o.Eval(&EvalCtx{Root: value.NewDocument()})
		if err != nil {
			return nil, err
		}
		return &constant{v}, nil
	}
	return o, nil
}

// --- array literal [<expr>, ...] ---

type arrayExpr struct{ elems []Expr }

func (*arrayExpr) isExpr() {}

func (a *arrayExpr) Eval(c *EvalCtx) (value.Value, error) {
	out := make(value.Array, 0, len(a.elems))
	for _, e := range a.elems {
		v, err := e.Eval(c)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *arrayExpr) Optimize() (Expr, error) {
	if err := optimizeKids(a.elems); err != nil {
		return nil, err
	}
	if folded, err := foldIfConst(a, a.elems); err != nil || folded != nil {
		return folded, err
	}
	return a, nil
}
