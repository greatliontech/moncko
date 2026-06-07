//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genStringCaseDoc builds {_id, a, b, c} where each field is a case corpus value (strings with mixed case +
// multibyte, int/long/double/decimal that coerce to a string, null/missing → "", and a bool → the 16007
// no-coercion error). The corpus generator regionRunGens binds to the stringCase "string-coercible" run.
func genStringCaseDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genCaseFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genStringCaseSpec applies a string-case op → {r: expr}. $strcasecmp is binary; $toLower/$toUpper are
// unary. A bool operand errors (16007); numbers/decimal coerce; null/missing → "" — all riding free through
// the outcome-aware compareResults.
func genStringCaseSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringCaseExprOps).Draw(t, "caseop")
	var expr any
	if op == "$strcasecmp" {
		expr = bD(bE(op, bson.A{genStrOperand(t), genStrOperand(t)}))
	} else {
		expr = bD(bE(op, genStrOperand(t)))
	}
	return bD(bE("r", expr))
}
