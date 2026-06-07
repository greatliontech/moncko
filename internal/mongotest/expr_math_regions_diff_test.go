//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genDecMathDoc builds {_id, n} with a decimal operand for the math "decimal" region — the corpus generator
// the regionRunGens registry binds to the math "exact decimal" run (TestDiffRegions).
func genDecMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", genDecMathNum(t))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}
