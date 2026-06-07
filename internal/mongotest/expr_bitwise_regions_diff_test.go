//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genBitwiseDoc builds {_id, a, b, c} where each field is a bitwise corpus value (int/long exercising the
// int∘int→int vs any-long→long rule, double → TypeMismatch, string/bool → error, null/missing → null). The
// corpus generator regionRunGens binds to the bitwise "int/long" run (TestDiffRegions).
func genBitwiseDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genBitFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genBitwiseSpec applies a bitwise op → {r: expr}. $bitNot is unary; $bitAnd/$bitOr/$bitXor are variadic
// (0..3 operands, folding from -1/0/0). A non-integer constant in a variadic run surfaces a merge-time
// TypeMismatch — the error parity rides free through the outcome-aware compareResults.
func genBitwiseSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(bitwiseExprOps).Draw(t, "bitop")
	var expr any
	if op == "$bitNot" {
		expr = bD(bE(op, genBitOperand(t)))
	} else {
		expr = bD(bE(op, bson.A(rapid.SliceOfN(rapid.Custom(genBitOperand), 0, 3).Draw(t, "nops"))))
	}
	return bD(bE("r", expr))
}
