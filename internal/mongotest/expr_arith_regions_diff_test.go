//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genDecArithDoc builds {_id, a, b} where a roams decimal/int/long (genDecArithNum) and b is always a
// decimal, so every op promotes to a byte-comparable decimal result — the byteExact region's widened
// boundary (doubles are excluded; see genDecArithNum). The corpus generator regionRunGens binds to the
// arith "decimal byte-exact" run (TestDiffRegions).
func genDecArithDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", genDecArithNum(t))
	d.Set("b", rapid.SampledFrom(decimalSamples).Draw(t, "bdec"))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genDecArithSpec applies a decimal arithmetic op (byte-exact set) to [$a, $b] → {r: {op: [$a,$b]}}.
func genDecArithSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(exprDecimalArithByteExactOps).Draw(t, "dop")
	return bD(bE("r", bD(bE(op, bson.A{"$a", "$b"}))))
}
