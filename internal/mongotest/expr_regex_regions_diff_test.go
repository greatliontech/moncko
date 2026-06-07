//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRegexFindDoc builds the {_id, s} corpus document for $regexFind/$regexFindAll: s is the input —
// string (the match success), int (non-string → 51104), null, or missing (both → the empty result). The
// corpus generator regionRunGens binds to the regex "find" run (TestDiffRegions); the $regexMatch run reuses
// genRegexMatchDoc/genRegexMatchSpec (aggregate_reshape_diff_test.go).
func genRegexFindDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 4).Draw(t, "sk") {
	case 0:
		// s missing
	case 1:
		d.Set("s", value.Null{})
	case 2:
		d.Set("s", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "sint")))) // non-string → 51104
	default:
		d.Set("s", value.Str(rapid.SampledFrom([]string{"hello", "abc123", "axbxc", "aaa", "héllo", "naïve", "", "a1b2c3", "xyz"}).Draw(t, "sstr")))
	}
	return mustRawDoc(d)
}

// genRegexFindSpec builds the $regexFind/$regexFindAll $project spec, spanning constant patterns, regex
// literals with flags, per-doc field-path input, and a nullish regex (→ null / []).
func genRegexFindSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$regexFind", "$regexFindAll"}).Draw(t, "rfop")
	input := rapid.SampledFrom([]any{"$s", "hello", "abc123", "axbxc", "aaa", "héllo", ""}).Draw(t, "rfin")
	inner := bD(bE("input", input))
	switch rapid.IntRange(0, 4).Draw(t, "rfregexkind") {
	case 0, 1:
		inner = append(inner, bE("regex", rapid.SampledFrom(safeFindPatterns).Draw(t, "rfpat")))
		if o := rapid.SampledFrom([]string{"", "", "i", "s"}).Draw(t, "rfopt"); o != "" {
			inner = append(inner, bE("options", o))
		}
	case 2:
		inner = append(inner, bE("regex", bson.Regex{Pattern: rapid.SampledFrom(safeFindPatterns).Draw(t, "rflpat"), Options: rapid.SampledFrom([]string{"", "i", "s"}).Draw(t, "rflflag")}))
	default:
		inner = append(inner, bE("regex", nil)) // nullish regex → null / []
	}
	return bD(bE("r", bD(bE(op, inner))))
}
