//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genRegexFindDoc builds the {_id, s} corpus document for $regexFind/$regexFindAll: s is the input —
// string (the match success), int (non-string → 51104), null, or missing (both → the empty result).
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

// TestDiffRegexFindRegions drives the regex find operators ($regexFind/$regexFindAll) per region from the
// spine (docs/design/surface.md §11.5): the single logicalOrdered "string" region. It replaces the deleted
// TestDiffRegexFindRapid — a random find over a random corpus must agree with the oracle on the match
// document / array (logical compare — the match-document field order is server-constructed) or on the
// argument-error code (51104, 51105-51111). The corpus size includes 0 so a constant pattern's parse-time
// precompile is exercised over an empty collection. A leading $sort fixes the stream.
func TestDiffRegexFindRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.RegexPartitions()["$regexFind"], "string")
	if !ok {
		t.Fatal("regex region \"string\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("string", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(0, 8).Draw(t, "ndocs")
			if n > 0 {
				docs := make([]bson.Raw, n)
				for i := range docs {
					docs[i] = genRegexFindDoc(t, i)
				}
				insertBoth(t, b, coll, docs)
			}
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genRegexFindSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}

// TestDiffRegexMatchRegions drives $regexMatch per region from the spine (§11.5): the same single
// logicalOrdered "string" region as the find operators, with its own spec shape (genRegexMatchDoc /
// genRegexMatchSpec, kept in aggregate_reshape_diff_test.go). It replaces the deleted TestDiffRegexMatchRapid
// — a random $regexMatch over a random corpus must agree on the boolean result (nullish input/regex → false)
// or on the argument-error code (51103-51111, 31022-31024).
func TestDiffRegexMatchRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.RegexPartitions()["$regexMatch"], "string")
	if !ok {
		t.Fatal("regex region \"string\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("string", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			n := rapid.IntRange(0, 8).Draw(t, "ndocs")
			if n > 0 {
				docs := make([]bson.Raw, n)
				for i := range docs {
					docs[i] = genRegexMatchDoc(t, i)
				}
				insertBoth(t, b, coll, docs)
			}
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genRegexMatchSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
