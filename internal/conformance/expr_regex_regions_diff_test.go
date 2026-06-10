//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- regex: honest per-outcome region runs (success / non-string error) ---

// The two region corpora DERIVE the input field "s" from the per-region operand SOURCE (genRegexDefinedV — a
// string OR nullish, the success Domain; genConcatNonStringV — a non-string non-nullish, the 51104 error Domain),
// so the corpus cannot drift from the region's Domain claim (domain-algebra.md §5). The pattern is held at a
// valid constant so the INPUT operand alone drives the outcome.
func genRegexSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genRegexDefinedV, "s")
}
func genRegexErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genConcatNonStringV, "s")
}

// genRegexRegionSpec applies one of the three regex operators to the input field $s with a valid constant
// pattern — so $s alone drives the outcome: a string → the match result, nullish → the defined no-match result
// (both logicalOrdered-comparable success), a non-string → 51104. The same spec serves both region runs.
func genRegexRegionSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$regexFind", "$regexFindAll", "$regexMatch"}).Draw(t, "rrop")
	pat := rapid.SampledFrom([]any{"a", "[0-9]", "x.*", "ell", "H.*"}).Draw(t, "rrpat")
	return bD(bE("r", bD(bE(op, bD(bE("input", "$s"), bE("regex", pat))))))
}

// --- regex: the agreement runs' mixed corpus + spec generators ---

// genRegexFindDoc builds the {_id, s} mixed corpus for $regexFind/$regexFindAll: s is the input —
// string (the match success), int (non-string → 51104), null, or missing (both → the empty result). It feeds
// the agreement run TestDiffRegexFindAgreement (the pattern / options / arg-shape space the region runs hold
// constant); $regexMatch's mixed space is TestDiffRegexMatchAgreement (genRegexMatchDoc/Spec,
// aggregate_reshape_diff_test.go).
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

// TestDiffRegexFindAgreement / TestDiffRegexMatchAgreement are the regex cluster's agreement differentials
// (regions ⊥ agreement, domain-algebra.md §6): the full mixed pattern / options / regex-literal / arg-shape
// space the per-outcome region runs hold at a valid constant, asserting both backends agree on the outcome (a
// logicalOrdered match result, the defined no-match, or the same rejection code — incl. the constant-pattern
// parse errors, which fail even on an empty collection, hence emptyOK). The leading $sort (projectPipeline)
// fixes the stream so a first-error code is deterministic.
func TestDiffRegexFindAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, true, genRegexFindDoc, genRegexFindSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}

func TestDiffRegexMatchAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(8, true, genRegexMatchDoc, genRegexMatchSpec, bsoncompare.Logical())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
