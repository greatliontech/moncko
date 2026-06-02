package expr

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// field.go — the document field-manipulation operators (expression.cpp). The 'field' argument names a
// field LITERALLY (a single field name, never a dotted path): $getField reads it, $setField sets/removes
// it, $unsetField removes it. $getField's field may be a dynamic expression (checked to be a string at
// runtime, 3041704); $setField/$unsetField require a constant-string field at parse (4161106-4161108).

// getFieldExpr is $getField (ExpressionGetField). input defaults to $$CURRENT.
type getFieldExpr struct {
	field Expr
	input Expr
}

func (*getFieldExpr) isExpr() {}

func (e *getFieldExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	fv, err := e.field.Eval(ctx)
	if err != nil {
		return nil, err
	}
	fs, ok := fv.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeGetFieldFieldType, "$getField requires 'field' to evaluate to type String, but got %s", typeName(fv))
	}
	iv, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if value.IsMissing(iv) {
		return value.Missing{}, nil // a missing input yields a missing result
	}
	if isNullish(iv) {
		return value.Null{}, nil // null/undefined input → null
	}
	doc, ok := iv.(*value.Document)
	if !ok {
		return value.Missing{}, nil // a non-document input yields a missing result
	}
	v, found := doc.Get(string(fs))
	if !found {
		return value.Missing{}, nil
	}
	return v, nil
}

func (e *getFieldExpr) Optimize() (Expr, error) {
	f, err := e.field.Optimize()
	if err != nil {
		return nil, err
	}
	e.field = f
	i, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = i
	return e, nil
}

func parseGetField(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	var fieldExpr, inputExpr Expr
	if rv.Type == bson.TypeEmbeddedDocument {
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.New(mongoerr.CodeBadValue, "malformed $getField object")
		}
		for _, el := range elems {
			key := el.Key()
			if fieldExpr == nil && inputExpr == nil && strings.HasPrefix(key, "$") {
				// The object is itself an expression (e.g. {$literal: "x"}) → it is the 'field'.
				if fieldExpr, err = parseOperand(rv, pc); err != nil {
					return nil, err
				}
				inputExpr = &fieldPath{variable: "CURRENT"}
				break
			}
			switch key {
			case "field":
				if fieldExpr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case "input":
				if inputExpr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			default:
				return nil, mongoerr.Newf(mongoerr.CodeGetFieldUnknownArg, "$getField found an unknown argument: %s", key)
			}
		}
	} else {
		f, err := parseOperand(rv, pc)
		if err != nil {
			return nil, err
		}
		fieldExpr = f
		inputExpr = &fieldPath{variable: "CURRENT"}
	}
	if fieldExpr == nil {
		return nil, mongoerr.New(mongoerr.CodeGetFieldMissingField, "$getField requires 'field' to be specified")
	}
	if inputExpr == nil {
		return nil, mongoerr.New(mongoerr.CodeGetFieldMissingInput, "$getField requires 'input' to be specified")
	}
	return &getFieldExpr{field: fieldExpr, input: inputExpr}, nil
}

// setFieldExpr is $setField / $unsetField (ExpressionSetField). The field name is a constant resolved at
// parse; a copy of input has it set to value, or removed when value evaluates to missing ($$REMOVE).
type setFieldExpr struct {
	op        string
	fieldName string
	input     Expr
	value     Expr
}

func (*setFieldExpr) isExpr() {}

func (e *setFieldExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	in, err := e.input.Eval(ctx)
	if err != nil {
		return nil, err
	}
	if isNullish(in) {
		return value.Null{}, nil // a nullish input (incl. missing) → null
	}
	doc, ok := in.(*value.Document)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeSetFieldInputType, "%s requires 'input' to evaluate to type Object", e.op)
	}
	val, err := e.value.Eval(ctx)
	if err != nil {
		return nil, err
	}
	out := doc.Clone()
	if value.IsMissing(val) {
		out.Remove(e.fieldName) // a missing value ($$REMOVE) removes the field
	} else {
		out.Set(e.fieldName, val) // in place if present, else appended
	}
	return out, nil
}

func (e *setFieldExpr) Optimize() (Expr, error) {
	i, err := e.input.Optimize()
	if err != nil {
		return nil, err
	}
	e.input = i
	v, err := e.value.Optimize()
	if err != nil {
		return nil, err
	}
	e.value = v
	return e, nil
}

// validSetFieldName resolves $setField/$unsetField's 'field' to a constant string at parse — a field-path
// reference (4161108), a non-constant (4161106), a non-string constant (4161107), or an embedded null
// (9534700) are rejected.
func validSetFieldName(fieldExpr Expr) (string, error) {
	if _, ok := fieldExpr.(*fieldPath); ok {
		return "", mongoerr.New(mongoerr.CodeSetFieldFieldPath,
			"a field path reference is not allowed in this context. Did you mean to wrap it in {$literal: ...}?")
	}
	c, ok := fieldExpr.(*constant)
	if !ok {
		return "", mongoerr.New(mongoerr.CodeSetFieldFieldNonConst,
			"$setField requires 'field' to evaluate to a constant, but got a non-constant argument")
	}
	s, ok := c.v.(value.Str)
	if !ok {
		return "", mongoerr.Newf(mongoerr.CodeSetFieldFieldType, "$setField requires 'field' to evaluate to type String, but got %s", typeName(c.v))
	}
	if strings.IndexByte(string(s), 0) >= 0 {
		return "", mongoerr.New(mongoerr.CodeSetFieldFieldNul, "$setField: 'field' cannot contain an embedded null byte")
	}
	return string(s), nil
}

func parseSetField(op string, unset bool) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		if rv.Type != bson.TypeEmbeddedDocument {
			return nil, mongoerr.Newf(mongoerr.CodeSetFieldNotObject, "%s only supports an object as its argument", op)
		}
		doc, _ := rv.DocumentOK()
		elems, err := bson.Raw(doc).Elements()
		if err != nil {
			return nil, mongoerr.Newf(mongoerr.CodeBadValue, "malformed %s object", op)
		}
		var fieldExpr, inputExpr, valueExpr Expr
		for _, el := range elems {
			switch key := el.Key(); {
			case key == "field":
				if fieldExpr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case key == "input":
				if inputExpr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			case !unset && key == "value":
				if valueExpr, err = parseOperand(el.Value(), pc); err != nil {
					return nil, err
				}
			default:
				return nil, mongoerr.Newf(mongoerr.CodeSetFieldUnknownArg, "%s found an unknown argument: %s", op, key)
			}
		}
		if unset {
			valueExpr = &fieldPath{variable: "REMOVE"} // $unsetField ≡ value: $$REMOVE
		}
		if fieldExpr == nil {
			return nil, mongoerr.Newf(mongoerr.CodeSetFieldMissingField, "%s requires 'field' to be specified", op)
		}
		if valueExpr == nil {
			return nil, mongoerr.Newf(mongoerr.CodeSetFieldMissingValue, "%s requires 'value' to be specified", op)
		}
		if inputExpr == nil {
			return nil, mongoerr.Newf(mongoerr.CodeSetFieldMissingInput, "%s requires 'input' to be specified", op)
		}
		name, err := validSetFieldName(fieldExpr)
		if err != nil {
			return nil, err
		}
		return &setFieldExpr{op: op, fieldName: name, input: inputExpr, value: valueExpr}, nil
	}
}
