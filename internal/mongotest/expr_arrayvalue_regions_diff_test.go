//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The $sortArray / $zip corpus + spec generators that regionRunGens binds to the sortArray / zip "array" runs
// of TestDiffRegions.

// genSortArrayDoc builds {_id, a} with a $sortArray corpus value (array of mixed scalar/document, or a
// non-array scalar/null/absent to exercise the error/null paths).
func genSortArrayDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genSortArrayFieldV(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	return mustRawDoc(d)
}

func genSortArraySpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$sortArray", bD(bE("input", "$a"), bE("sortBy", genSortBy(t)))))))
}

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
