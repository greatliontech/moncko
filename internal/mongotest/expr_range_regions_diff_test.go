//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRangeDoc builds {_id, a, b} with $range corpus values (a number, a string/null/absent to exercise the
// non-numeric/null arg paths via a field-path argument). The corpus generator regionRunGens binds to the
// range "int/long" run (TestDiffRegions).
func genRangeDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b"} {
		if v := genRangeField(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genRangeSpec applies $range to 2 or 3 args (start/end[/step]) → {r: {$range: [...]}}. Non-integral/non-
// numeric/null args ride free through the outcome-aware compareResults.
func genRangeSpec(t *rapid.T) bson.D {
	args := bson.A{genRangeArg(t), genRangeArg(t)}
	if rapid.Bool().Draw(t, "range3") {
		args = append(args, genRangeArg(t))
	}
	return bD(bE("r", bD(bE("$range", args))))
}
