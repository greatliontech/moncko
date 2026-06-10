//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- dateExtract: honest per-outcome region runs (date success / null / non-date error) ---

// The three region corpora DERIVE the operand field "a" from the per-region source (genDateCoercibleV — a
// Datetime/Timestamp/ObjectID; genStrNullishV — null/missing; genNonDateV — a non-date non-nullish value), so the
// corpus cannot drift from the region's Domain claim (domain-algebra.md §5). The extractor is applied to the bare
// operand $a (no timezone → the UTC default), so $a alone drives the outcome.
func genDateExtractSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genDateCoercibleV, "a")
}
func genDateExtractNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genDateExtractErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonDateV, "a")
}

// genDateExtractRegionSpec applies one of the UTC date-component extractors to the bare operand $a (no timezone
// argument → the UTC default), so $a alone drives the outcome: a date-coercible operand → the byteExact component,
// nullish → null, a non-date → the CodeConvertToDate (16006) error. The same spec serves all three region runs.
func genDateExtractRegionSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(dateExtractExprOps).Draw(t, "dRegionOp")
	return bD(bE("r", bD(bE(op, "$a"))))
}

// --- dateExtract: the agreement run's mixed corpus + spec generators ---

// genDateExtractDoc builds {_id, a, b, c} with ~83% field presence (so a missing operand is exercised), each
// field a date corpus value (Date/Timestamp/ObjectID coerce to a date; non-date → 16006; null → null). It feeds
// the agreement run TestDiffDateExtractAgreement (the timezone arg-shape / parse-error space the region runs hold
// at the bare-operand UTC default).
func genDateExtractDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present
			d.Set(f, genDateFieldV(t))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genDateExtractSpec applies a date extractor to an operand wrapped in one of the no-timezone argument shapes
// (incl. the 40535/40539/40536 parse-error shapes) → {r: {op: arg}}. The op is drawn from dateExtractExprOps. It
// feeds the agreement run TestDiffDateExtractAgreement, which asserts both backends agree on the outcome (a
// byteExact component or the same rejection code) — restoring the timezone arg-shape / parse-error coverage the
// per-outcome region runs hold at the bare-operand UTC default (regions ⊥ agreement, domain-algebra.md §6).
func genDateExtractSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(dateExtractExprOps).Draw(t, "dop")
	operand := rapid.SampledFrom([]string{"$a", "$b", "$c", "$nope", "$$ROOT"}).Draw(t, "doperand")
	return bD(bE("r", bD(bE(op, genDateArg(t, operand)))))
}

// TestDiffDateExtractAgreement is the date-component extractors' agreement differential (regions ⊥ agreement,
// domain-algebra.md §6): the full timezone arg-shape / parse-error space (genDateArg) over a mixed
// date/non-date/null corpus (genDateFieldV), asserting both backends agree on the outcome (a byteExact int
// component or the same rejection code) — restoring the timezone coverage the per-outcome region runs hold at the
// bare operand. Compared byteExact: a component is an int, never a constructed document.
func TestDiffDateExtractAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genDateExtractDoc, genDateExtractSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
