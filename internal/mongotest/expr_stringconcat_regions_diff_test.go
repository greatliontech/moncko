//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genStringConcatDoc builds {_id, a, b, c} where each field is a string corpus value (string incl. multibyte
// UTF-8, int/bool → non-string error, null/missing → null). The corpus generator regionRunGens binds to the
// stringConcat "string" run (TestDiffRegions).
func genStringConcatDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genStrFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genStringConcatSpec applies a string-required op → {r: expr}. $concat is variadic (0..3 operands); $strLen*
// are unary. A non-string operand or nullish rides free through the outcome-aware compareResults.
func genStringConcatSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringConcatExprOps).Draw(t, "strop")
	var expr any
	if op == "$concat" {
		expr = bD(bE(op, bson.A(rapid.SliceOfN(rapid.Custom(genStrOperand), 0, 3).Draw(t, "nops"))))
	} else {
		expr = bD(bE(op, genStrOperand(t)))
	}
	return bD(bE("r", expr))
}
