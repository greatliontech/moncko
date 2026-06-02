package expr

import (
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// string.go — string-manipulation expression operators (expression.cpp). This file holds the
// coercion-free, string-strict ops: $concat (any nullish arg → null; any non-string non-nullish → 16702)
// and $strLenBytes / $strLenCP (a non-string argument — INCLUDING nullish — errors, 34473 / 34471). The
// codes are classic and verified identical on the SBE aggregate path (probe). $strLenBytes is the byte
// length; $strLenCP counts UTF-8 code points (non-continuation bytes), matching str::lengthInUTF8CodePoints.

// concatExpr is $concat (ExpressionConcat): it concatenates its string arguments left to right, returns
// null if ANY argument is nullish, and errors (16702) on a non-string non-nullish argument. Zero args
// yields the empty string.
type concatExpr struct {
	args []Expr
}

func (*concatExpr) isExpr() {}

func (e *concatExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	var sb strings.Builder
	for _, a := range e.args {
		v, err := a.Eval(ctx)
		if err != nil {
			return nil, err
		}
		if isNullish(v) {
			return value.Null{}, nil
		}
		s, ok := v.(value.Str)
		if !ok {
			return nil, mongoerr.Newf(mongoerr.CodeConcatNonString, "$concat only supports strings, not %s", typeName(v))
		}
		sb.WriteString(string(s))
	}
	return value.Str(sb.String()), nil
}

func (e *concatExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

func parseConcat(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	args, err := parseArgs(rv, pc)
	if err != nil {
		return nil, err
	}
	return &concatExpr{args: args}, nil
}

// strLenExpr is $strLenBytes (cp=false) or $strLenCP (cp=true). The argument must be a string; any other
// type, including a nullish value, errors. $strLenBytes returns the byte length, $strLenCP the number of
// UTF-8 code points (bytes whose high bits are not the 10xxxxxx continuation marker).
type strLenExpr struct {
	op   string
	cp   bool
	code mongoerr.Code
	args []Expr
}

func (*strLenExpr) isExpr() {}

func (e *strLenExpr) Eval(ctx *EvalCtx) (value.Value, error) {
	v, err := e.args[0].Eval(ctx)
	if err != nil {
		return nil, err
	}
	s, ok := v.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(e.code, "%s requires a string argument, found: %s", e.op, typeName(v))
	}
	if e.cp {
		return value.Int32(int32(codePointLen(string(s)))), nil
	}
	return value.Int32(int32(len(s))), nil
}

func (e *strLenExpr) Optimize() (Expr, error) { return optFold(e, e.args) }

// codePointLen counts UTF-8 code points the way mongod does (str::lengthInUTF8CodePoints): one per byte
// that is not a 10xxxxxx continuation byte. For valid UTF-8 this is the rune count.
func codePointLen(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i]&0xC0 != 0x80 {
			n++
		}
	}
	return n
}

func parseStrLen(op string, cp bool, code mongoerr.Code) func(bson.RawValue, *parseCtx) (Expr, error) {
	return func(rv bson.RawValue, pc *parseCtx) (Expr, error) {
		args, err := parseArgs(rv, pc)
		if err != nil {
			return nil, err
		}
		if len(args) != 1 {
			return nil, arityErr(op, 1, len(args))
		}
		return &strLenExpr{op: op, cp: cp, code: code, args: args}, nil
	}
}
