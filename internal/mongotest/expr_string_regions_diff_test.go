//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// The string-cluster corpus + spec generators TestDiffRegions binds to the "string" (lumped coercing $substr*)
// and "stringStrict" (honest null-propagating $split/$trim*/$replace*/$indexOf*) family runs. genStrCorpusDoc is
// the shared mixed {_id, a?} corpus that feeds the agreement run (TestDiffStringClusterAgreement).

func genStrCorpusDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genStrFieldV(t); !value.IsMissing(v) {
		d.Set("a", v)
	}
	return mustRawDoc(d)
}

// --- the null-propagating string-strict cluster: honest per-outcome region runs ---

// The three region corpora DERIVE the input field "a" from the per-region operand SOURCE (genStringV / genStrNullishV
// / genConcatNonStringV — $concat's sources, the shared three-region Domain), so the corpus cannot drift from the
// region's Domain claim (the generator⊆Domain honesty meta-test asserts over the same source; domain-algebra.md §5).
func genStrictStringDoc(t *rapid.T, id int) bson.Raw { return regionFieldDoc(t, id, genStringV, "a") }
func genStrictNullDoc(t *rapid.T, id int) bson.Raw   { return regionFieldDoc(t, id, genStrNullishV, "a") }
func genStrictErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genConcatNonStringV, "a")
}

// genStrictStringSpec applies one of the eight null-propagating string-strict operators to the input field $a, with
// every OTHER argument (separator / token / find / replacement) a valid constant — so the INPUT operand $a alone
// drives the outcome: a string → byteExact success, nullish → null, non-string → the op's input-type eval error.
// The same spec serves all three region runs (the source decides the outcome). $trim's 'chars' is omitted (the
// default whitespace set); $indexOf*'s optional indices are omitted (arity 2).
func genStrictStringSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 7).Draw(t, "ssop") {
	case 0:
		return bD(bE("r", bD(bE("$split", bson.A{"$a", ","}))))
	case 1:
		return bD(bE("r", bD(bE("$trim", bD(bE("input", "$a"))))))
	case 2:
		return bD(bE("r", bD(bE("$ltrim", bD(bE("input", "$a"))))))
	case 3:
		return bD(bE("r", bD(bE("$rtrim", bD(bE("input", "$a"))))))
	case 4:
		return bD(bE("r", bD(bE("$indexOfBytes", bson.A{"$a", "a"}))))
	case 5:
		return bD(bE("r", bD(bE("$indexOfCP", bson.A{"$a", "a"}))))
	case 6:
		return bD(bE("r", bD(bE("$replaceOne", bD(bE("input", "$a"), bE("find", "x"), bE("replacement", "y"))))))
	default:
		return bD(bE("r", bD(bE("$replaceAll", bD(bE("input", "$a"), bE("find", "x"), bE("replacement", "y"))))))
	}
}

// --- $substr* ---
func genSubstrDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v := genSubstrStr(t); !value.IsMissing(v) {
		d.Set("s", v)
	}
	return mustRawDoc(d)
}
func genSubstrSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$substrBytes", "$substr", "$substrCP"}).Draw(t, "subop")
	strOperand := rapid.SampledFrom([]any{"$s", "héllo", "abcdef", int32(123)}).Draw(t, "sstr")
	return bD(bE("r", bD(bE(op, bson.A{strOperand, genSubstrIdx(t), genSubstrIdx(t)}))))
}

// --- the null-propagating string-strict cluster: the agreement run's mixed spec generators ---
//
// These per-op generators throw the FULL mixed space — non-string / nullish / field-path inputs AND the
// orthogonal positional & arg-shape variations (an empty/non-string/nullish separator, a non-string token, an
// out-of-range index, a missing or unknown object field) — at each operator. They feed the regions-⊥-agreement
// run TestDiffStringClusterAgreement, which asserts only that the two backends AGREE on the outcome (a byteExact
// result or the same rejection code), restoring the order-dependent / positional coverage the per-outcome region
// runs narrow away (domain-algebra.md §6). The region runs alone characterize the input operand; these the rest.

// --- $split ---
func genSplitSpec(t *rapid.T) bson.D {
	input := rapid.SampledFrom([]any{"$a", "a,b,c", "a,,b", ",x,", "héllo", "noSep", ""}).Draw(t, "spin")
	sep := rapid.SampledFrom([]any{",", "l", "x", "", "$a", int32(3), nil}).Draw(t, "spsep")
	return bD(bE("r", bD(bE("$split", bson.A{input, sep}))))
}

// --- $trim/$ltrim/$rtrim ---
func genTrimSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$trim", "$ltrim", "$rtrim"}).Draw(t, "trimop")
	input := rapid.SampledFrom([]any{"$a", "  hi  ", "\t\n x \x00", "  pad  ", "xyaxyx", "ééxéé", "nopad", ""}).Draw(t, "trin")
	var spec bson.D
	switch rapid.IntRange(0, 6).Draw(t, "trshape") {
	case 0:
		spec = bD(bE("input", input))
	case 1:
		spec = bD(bE("input", input), bE("chars", rapid.SampledFrom([]any{"xy", "é", " ", "", "$a", int32(3), nil}).Draw(t, "trchars")))
	case 2:
		spec = bD(bE("chars", "x")) // missing input → 50695
	case 3:
		spec = bD(bE("input", input), bE("bogus", int32(1))) // unknown arg → 50694
	default:
		spec = bD(bE("input", input))
	}
	return bD(bE("r", bD(bE(op, spec))))
}

// --- $indexOfBytes/$indexOfCP ---
func genIndexOfSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$indexOfBytes", "$indexOfCP"}).Draw(t, "ioop")
	input := rapid.SampledFrom([]any{"$a", "héllo", "abcabc", "日本語ab", "", "naïve"}).Draw(t, "ioin")
	token := rapid.SampledFrom([]any{"l", "b", "é", "ab", "", "x", "$a", int32(3)}).Draw(t, "iotok")
	operands := bson.A{input, token}
	for k := 0; k < rapid.IntRange(0, 2).Draw(t, "ionb"); k++ {
		operands = append(operands, rapid.SampledFrom([]any{int32(0), int32(1), int32(3), int32(10), int32(-1), 2.5}).Draw(t, "iob"))
	}
	return bD(bE("r", bD(bE(op, operands))))
}

// --- $replaceOne/$replaceAll ---
func genReplaceSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$replaceOne", "$replaceAll"}).Draw(t, "rpop")
	input := rapid.SampledFrom([]any{"$a", "héllo", "aXaXa", "日本", "abcabc", ""}).Draw(t, "rpin")
	find := rapid.SampledFrom([]any{"a", "X", "", "é", "abc", "$a", int32(3), nil}).Draw(t, "rpfind")
	repl := rapid.SampledFrom([]any{"-", "[r]", "", "$a", nil}).Draw(t, "rprep")
	var spec bson.D
	switch rapid.IntRange(0, 6).Draw(t, "rpshape") {
	case 0:
		spec = bD(bE("find", find), bE("replacement", repl)) // missing input → 51749
	case 1:
		spec = bD(bE("input", input), bE("replacement", repl)) // missing find → 51748
	case 2:
		spec = bD(bE("input", input), bE("find", find)) // missing replacement → 51747
	case 3:
		spec = bD(bE("input", input), bE("find", find), bE("replacement", repl), bE("bogus", int32(1))) // unknown → 51750
	default:
		spec = bD(bE("input", input), bE("find", find), bE("replacement", repl))
	}
	return bD(bE("r", bD(bE(op, spec))))
}

// genStrClusterMixedSpec draws one of the four sub-families' mixed specs — the union of their positional /
// arg-shape spaces over the shared {_id, a?} corpus.
func genStrClusterMixedSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "scm") {
	case 0:
		return genSplitSpec(t)
	case 1:
		return genTrimSpec(t)
	case 2:
		return genIndexOfSpec(t)
	default:
		return genReplaceSpec(t)
	}
}

// TestDiffStringClusterAgreement is the null-propagating string-strict cluster's agreement differential (regions ⊥
// agreement, domain-algebra.md §6): mixed multi-arg $split/$trim*/$indexOf*/$replace* over an arbitrary-kind
// corpus, asserting both backends agree on the outcome (a byteExact success — array / string / int — or the same
// rejection code). It restores the positional / arg-shape coverage (a non-string separator/token, an out-of-range
// index, a missing/unknown object field) that the per-outcome region runs narrow away by holding the other args
// valid. The leading $sort (projectPipeline) fixes the stream so a first-error code is deterministic.
func TestDiffStringClusterAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genStrCorpusDoc, genStrClusterMixedSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
