//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $substr*: honest per-outcome region runs (string-coercible success / non-coercible error) ---

// The two region corpora DERIVE the input field "a" from the per-region source (genStringCoercibleV — a string /
// number / nullish; genNonStringCoercibleV — a non-coercible non-date value), so the corpus cannot drift from the
// region's Domain claim (domain-algebra.md §5). There is NO null region: a nullish input coerces to "" (a
// success). The index/length args are held valid (0, 1000 — capturing the whole coerced string) so the INPUT
// alone drives the outcome.
func genSubstrSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStringCoercibleV, "a")
}
func genSubstrErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonStringCoercibleV, "a")
}

// genSubstrRegionSpec applies one of the coercing substring operators to the input $a with a VALID constant index
// (0) and a length (1000) large enough to capture the WHOLE coerced string — so $a alone drives the outcome: a
// string-coercible operand → the byteExact coerced string, a non-coercible operand → the 16007 error. Index 0 +
// a length past the string end never splits a UTF-8 character, so $substrBytes/$substr/$substrCP agree. The same
// spec serves both region runs.
func genSubstrRegionSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(substrExprOps).Draw(t, "subRegOp")
	return bD(bE("r", bD(bE(op, bson.A{"$a", int32(0), int32(1000)}))))
}

// --- $substr*: the agreement run's mixed corpus + spec generators ---

// genSubstrDoc / genSubstrSpec feed TestDiffSubstrAgreement (the index/length arg-shape / range / UTF-8-split
// error space the region runs hold at the constants 0, 1000).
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

// TestDiffSubstrAgreement is the coercing substring operators' agreement differential (regions ⊥ agreement,
// domain-algebra.md §6): the full index/length arg-shape / range / UTF-8-split / non-numeric-index error space
// (genSubstrIdx) over a mixed input corpus (genSubstrStr — string / number / nullish / bool), asserting both
// backends agree on the outcome (a byteExact substring or the same rejection code) — restoring the index/length
// coverage the per-outcome region runs hold at the constants 0, 1000. Compared byteExact: the result is a string.
func TestDiffSubstrAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genSubstrDoc, genSubstrSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
