//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- string-case ops: honest per-outcome region runs (string-coercible success / non-coercible error) ---

// The two region corpora DERIVE the input field "a" from the per-region source (genStringCaseCoercibleV — the
// full coercible set incl. double/decimal; genNonStringCoercibleV — a non-coercible non-date value), so the
// corpus cannot drift from the region's Domain claim (domain-algebra.md §5). There is NO null region: a nullish
// input coerces to "" (a success). $strcasecmp's second operand is held at a valid string so $a alone drives the
// outcome (the agreement run roams the second operand / comparison space).
func genStringCaseSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStringCaseCoercibleV, "a")
}
func genStringCaseErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonStringCoercibleV, "a")
}

// genStringCaseRegionSpec applies a string-case op to the input $a — a coercible operand → the byteExact result
// (the ASCII-folded string, or for $strcasecmp the -1/0/1 comparison), a non-coercible operand → the 16007
// error. $strcasecmp's second operand is the valid constant "abc". The same spec serves both region runs.
func genStringCaseRegionSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringCaseExprOps).Draw(t, "scrop")
	if op == "$strcasecmp" {
		return bD(bE("r", bD(bE(op, bson.A{"$a", "abc"}))))
	}
	return bD(bE("r", bD(bE(op, "$a"))))
}

// --- string-case ops: the agreement run's mixed corpus + spec generators ---

// genStringCaseDoc builds {_id, a, b, c} where each field is a case corpus value (strings with mixed case +
// multibyte, int/long/double/decimal that coerce to a string, null/missing → "", and a bool → the 16007
// no-coercion error) — feeding TestDiffStringCaseAgreement.
func genStringCaseDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if v := genCaseFieldV(t); !value.IsMissing(v) {
			d.Set(f, v)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genStringCaseSpec applies a string-case op → {r: expr}. $strcasecmp is binary (two varied operands — the
// second-operand coercion / non-coercion + the comparison value the region runs hold at a constant); $toLower/
// $toUpper are unary.
func genStringCaseSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom(stringCaseExprOps).Draw(t, "caseop")
	var expr any
	if op == "$strcasecmp" {
		expr = bD(bE(op, bson.A{genStrOperand(t), genStrOperand(t)}))
	} else {
		expr = bD(bE(op, genStrOperand(t)))
	}
	return bD(bE("r", expr))
}

// TestDiffStringCaseAgreement is the string-case ops' agreement differential (regions ⊥ agreement,
// domain-algebra.md §6): the $strcasecmp two-operand comparison / second-operand-coercion space (and the unary
// ops over the full mixed corpus) the per-outcome region runs hold at a single operand with a constant second
// argument, asserting both backends agree on the outcome (a byteExact result or the same rejection code).
func TestDiffStringCaseAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genStringCaseDoc, genStringCaseSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
