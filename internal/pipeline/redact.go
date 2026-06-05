package pipeline

import (
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// parseRedact compiles $redact (document_source_redact.cpp / redact_processor.cpp): an expression that,
// per (sub-)document, must return one of the system variables $$DESCEND / $$PRUNE / $$KEEP — which are
// the string sentinels "descend" / "prune" / "keep". $$KEEP keeps the current sub-document as-is (no
// recursion), $$PRUNE removes it, $$DESCEND keeps it but re-applies the expression to every nested
// sub-document (and array-of-sub-documents element); scalars are kept. The expression sees $$CURRENT
// (the current sub-document, which a bare field path also resolves against) descending per level while
// $$ROOT stays the top-level input document — modeled by EvalCtx.Current vs Root.
//
// mongod registers $$DESCEND/$$PRUNE/$$KEEP in $redact's VariablesParseState (not globally); moncko's
// faithful collapse is an expr.Vars cell declaring those three names bound to the sentinels, so they
// validate at parse only inside the redact expression. When $redact runs inside a correlated $lookup
// sub-pipeline, that sentinel cell is a child of the outer lookup cell, matching mongod's nested variable
// scope. An expression returning anything else is 17053.
func parseRedact(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	r, err := parseRedactStage(spec, pc.vars)
	if err != nil {
		return nil, err
	}
	return r.stage, nil
}

func parseRedactStage(spec bson.RawValue, outer *expr.Vars) (*redactStage, error) {
	cell := expr.NewNestedVars(outer, []string{"DESCEND", "PRUNE", "KEEP"})
	cell.Bind([]value.Value{value.Str("descend"), value.Str("prune"), value.Str("keep")})
	e, err := expr.ParseWith(spec, cell)
	if err != nil {
		return nil, err
	}
	return &redactStage{expr: e, cell: cell}, nil
}

type redactStage struct {
	expr expr.Expr
	cell *expr.Vars
}

func (r *redactStage) stage(docs []bson.Raw) ([]bson.Raw, error) {
	out := make([]bson.Raw, 0, len(docs))
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode $redact input: " + err.Error())
		}
		red, keep, err := r.redactObject(doc, doc)
		if err != nil {
			return nil, err
		}
		if !keep { // a top-level $$PRUNE drops the whole document
			continue
		}
		rb, eerr := red.ToRaw()
		if eerr != nil {
			return nil, mongoerr.Internal("encode $redact output: " + eerr.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}

// redactObject evaluates the expression with $$ROOT=root and $$CURRENT=current and applies the verdict:
// it returns the (possibly descended) document and whether to keep it (false ⇒ $$PRUNE).
func (r *redactStage) redactObject(root, current *value.Document) (*value.Document, bool, error) {
	ctx := (&expr.EvalCtx{Root: root, Current: current}).WithVars(r.cell)
	res, err := r.expr.Eval(ctx)
	if err != nil {
		return nil, false, err
	}
	s, ok := res.(value.Str)
	if ok {
		switch string(s) {
		case "keep":
			return current, true, nil
		case "prune":
			return nil, false, nil
		case "descend":
			out := value.NewDocument()
			for k, v := range current.All() {
				nv, present, verr := r.redactValue(v, root)
				if verr != nil {
					return nil, false, verr
				}
				if present {
					out.Set(k, nv)
				}
			}
			return out, true, nil
		}
	}
	return nil, false, mongoerr.Newf(mongoerr.CodeRedactBadReturn,
		"$redact's expression should not return anything aside from the variables $$KEEP, $$DESCEND, and $$PRUNE, but returned %v", res)
}

// redactValue recurses $$DESCEND into a value: a sub-document re-enters redactObject (with $$CURRENT set
// to it); an array recurses into its object/array elements (dropping pruned ones) and keeps scalars; a
// scalar is returned unchanged. The bool is false when the value was pruned away.
func (r *redactStage) redactValue(v value.Value, root *value.Document) (value.Value, bool, error) {
	switch x := v.(type) {
	case *value.Document:
		rd, keep, err := r.redactObject(root, x)
		if err != nil {
			return nil, false, err
		}
		if !keep {
			return nil, false, nil
		}
		return rd, true, nil
	case value.Array:
		out := value.Array{}
		for _, elem := range x {
			switch elem.(type) {
			case *value.Document, value.Array:
				nv, present, err := r.redactValue(elem, root)
				if err != nil {
					return nil, false, err
				}
				if present {
					out = append(out, nv)
				}
			default:
				out = append(out, elem) // scalars are kept
			}
		}
		return out, true, nil
	default:
		return v, true, nil
	}
}
