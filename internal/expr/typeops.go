package expr

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// typeops.go — the type-inspection / size expression operators (expression.cpp). All take a single
// argument: $type reports the BSON type name (a missing field → "missing"); $isArray / $isNumber are
// booleans; $binarySize is the byte length of a string or BinData (nullish → null, else 51276); $bsonSize
// is the serialized size of a document (nullish → null, else 31393). None of $type/$isArray/$isNumber
// special-case nullish — they classify the value as-is.

// singleArgExpr is a fixed-arity-1 operator whose result is fn(arg).
type singleArgExpr struct {
	op   string
	fn   func(value.Value) (value.Value, error)
	args []Expr
}

func (*singleArgExpr) isExpr() {}

func (e *singleArgExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	return e.fn(v)
}

func (e *singleArgExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseSingleArg(op string, fn func(value.Value) (value.Value, error)) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, arityErr(op, 1, len(args))
		}
		return &singleArgExpr{op: op, fn: fn, args: args}, nil
	}
}

// typeOf is $type (ExpressionType): the BSON type name of the argument (typeName — a missing field is
// "missing"). It never errors and does not special-case nullish.
func typeOf(v value.Value) (value.Value, error) { return value.Str(typeName(v)), nil }

// isArrayOf is $isArray (ExpressionIsArray): true iff the argument is an array.
func isArrayOf(v value.Value) (value.Value, error) {
	_, ok := v.(value.Array)
	return value.Bool(ok), nil
}

// isNumberOf is $isNumber (ExpressionIsNumber): true iff the argument is a numeric type (int/long/double/
// decimal). A nullish or non-numeric value is false.
func isNumberOf(v value.Value) (value.Value, error) { return value.Bool(value.IsNumeric(v)), nil }

// binarySizeOf is $binarySize (ExpressionBinarySize): the byte length of a string or the data length of a
// BinData. A nullish argument is null; any other type errors (51276).
func binarySizeOf(v value.Value) (value.Value, error) {
	if isNullish(v) {
		return value.Null{}, nil
	}
	switch x := v.(type) {
	case value.Str:
		return value.Int32(int32(len(x))), nil
	case value.Binary:
		return value.Int32(int32(len(x.Data))), nil
	default:
		return nil, mongoerr.Newf(mongoerr.CodeBinarySizeType, "$binarySize requires a string or BinData argument, found: %s", typeName(v))
	}
}

// tsSecondOf is $tsSecond (ExpressionTsSecond): the seconds (T) field of a BSON Timestamp as a NumberLong;
// a nullish argument is null, any non-timestamp errors (5687301).
func tsSecondOf(v value.Value) (value.Value, error) {
	if isNullish(v) {
		return value.Null{}, nil
	}
	ts, ok := v.(value.Timestamp)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeTsSecondType, " Argument to $tsSecond must be a timestamp, but is %s", typeName(v))
	}
	return value.Int64(int64(ts.T)), nil
}

// tsIncrementOf is $tsIncrement (ExpressionTsIncrement): the increment (I) field of a BSON Timestamp as a
// NumberLong; a nullish argument is null, any non-timestamp errors (5687302).
func tsIncrementOf(v value.Value) (value.Value, error) {
	if isNullish(v) {
		return value.Null{}, nil
	}
	ts, ok := v.(value.Timestamp)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeTsIncrementType, " Argument to $tsIncrement must be a timestamp, but is %s", typeName(v))
	}
	return value.Int64(int64(ts.I)), nil
}

// bsonSizeOf is $bsonSize (ExpressionBsonSize): the serialized BSON size of a document. A nullish argument
// is null; any non-document errors (31393).
func bsonSizeOf(v value.Value) (value.Value, error) {
	if isNullish(v) {
		return value.Null{}, nil
	}
	doc, ok := v.(*value.Document)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeBsonSizeType, "$bsonSize requires a document input, found: %s", typeName(v))
	}
	raw, err := doc.ToRaw()
	if err != nil {
		return nil, mongoerr.Internal("$bsonSize encode document: " + err.Error())
	}
	return value.Int32(int32(len(raw))), nil
}
