//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $zip corpus + spec generators that regionRunGens binds to the zip "array" run of TestDiffRegions.
// ($sortArray's gens moved to expr_sortarray_regions_diff_test.go when it split into honest per-outcome regions.)

// genZipDoc builds {_id, a, b, c} with $zip corpus values (array of small scalars, or non-array/null/absent).
func genZipDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genSetFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	return mustRawDoc(d)
}

// genZipSpec builds {r: {$zip: {inputs, [useLongestLength], [defaults]}}} — 1..3 inputs, optional
// longest-length, matching/wrong-length/no defaults; the misuse/null/non-array paths ride free.
func genZipSpec(t *rapid.T) bson.D {
	inputs := bson.A(rapid.SliceOfN(rapid.Custom(genZipInput), 1, 3).Draw(t, "ninputs"))
	ninputs := len(inputs)
	spec := bson.D{bE("inputs", inputs)}
	if rapid.Bool().Draw(t, "zHaveLongest") {
		spec = append(spec, bE("useLongestLength", rapid.Bool().Draw(t, "zLongest")))
	}
	switch rapid.IntRange(0, 4).Draw(t, "zdef") {
	case 0:
		defs := bson.A(rapid.SliceOfN(rapid.SampledFrom([]any{int32(0), nil, "d", int64(7)}), ninputs, ninputs).Draw(t, "zd"))
		spec = append(spec, bE("defaults", defs))
	case 1:
		defs := make(bson.A, ninputs+1)
		for i := range defs {
			defs[i] = int32(0)
		}
		spec = append(spec, bE("defaults", defs))
	}
	return bD(bE("r", bD(bE("$zip", spec))))
}
