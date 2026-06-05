package pipeline

import (
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// replaceRootStage is a compiled $replaceRoot / $replaceWith stage (document_source_replace_root.cpp).
// It replaces each document's root with the result of an expression, which must evaluate to a document
// (else 40228). $replaceWith is sugar for {$replaceRoot: {newRoot: <expr>}}; ctxLabel distinguishes
// the two only in the error message.
type replaceRootStage struct {
	newRoot  expr.Expr
	ctxLabel string
	vars     *expr.Vars // correlated $lookup sub-pipeline variables (nil outside one)
	sbeExpr  bool
}

// parseReplaceRoot compiles $replaceRoot ({newRoot: <expr>}) or $replaceWith (<expr>). For
// $replaceRoot the spec must be an object (40229) carrying exactly the required newRoot field
// (missing → 40414, any other field → 40415). vars (nil outside a correlated $lookup sub-pipeline)
// lets the newRoot expression reference $$var.
func parseReplaceRoot(name string, spec bson.RawValue, vars *expr.Vars) (*replaceRootStage, error) {
	if name == "$replaceWith" {
		e, err := expr.ParseWith(spec, vars)
		if err != nil {
			return nil, err
		}
		return &replaceRootStage{newRoot: e, ctxLabel: "'replacement document' ", vars: vars}, nil
	}
	if spec.Type != bson.TypeEmbeddedDocument {
		return nil, mongoerr.Newf(mongoerr.CodeReplaceRootSpecType, "expected an object as specification for $replaceRoot stage, got %s", spec.Type.String())
	}
	elems, _ := bson.Raw(spec.Document()).Elements()
	var newRootRV bson.RawValue
	found := false
	for _, e := range elems {
		if e.Key() != "newRoot" {
			return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$replaceRoot.%s' is an unknown field", e.Key())
		}
		newRootRV = e.Value()
		found = true
	}
	if !found {
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field '$replaceRoot.newRoot' is missing but a required field")
	}
	e, err := expr.ParseWith(newRootRV, vars)
	if err != nil {
		return nil, err
	}
	return &replaceRootStage{newRoot: e, ctxLabel: "'newRoot' expression ", vars: vars}, nil
}

// apply replaces one document's root with the newRoot expression's value (which must be a document).
// It is the Document-level transform shared by stage (the aggregate-pipeline BSON-stream entry) and the
// update pipeline, which chains stages as Documents (preserving tombstone slots — see updatepipeline.go).
func (r *replaceRootStage) apply(doc *value.Document) (*value.Document, error) {
	v, err := r.newRoot.Eval((&expr.EvalCtx{Root: doc, SBESwitchNoMatchCode: r.sbeExpr}).WithVars(r.vars))
	if err != nil {
		return nil, err
	}
	nd, ok := v.(*value.Document)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeReplaceRootNonObject,
			"%smust evaluate to an object, but resulting value was not an object", r.ctxLabel)
	}
	return nd, nil
}

func (r *replaceRootStage) stage(docs []bson.Raw) ([]bson.Raw, error) {
	out := make([]bson.Raw, 0, len(docs))
	for _, raw := range docs {
		doc, err := value.FromRaw(raw)
		if err != nil {
			return nil, mongoerr.Internal("decode stored document: " + err.Error())
		}
		nd, err := r.apply(doc)
		if err != nil {
			return nil, err
		}
		rb, err := nd.ToRaw()
		if err != nil {
			return nil, mongoerr.Internal("encode replaced root: " + err.Error())
		}
		out = append(out, rb)
	}
	return out, nil
}
