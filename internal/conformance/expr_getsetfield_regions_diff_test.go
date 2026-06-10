//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- field-access ops: honest per-outcome region runs ---

// $getField is TOTAL on its input (non-object → missing, never an error), so its run roams object / nullish /
// non-object via genObjectInputV under one "any type" region. $setField/$unsetField split — object success /
// null / non-object error (4161105) — each corpus DERIVED from a per-region source (regionFieldDoc), so the
// corpus cannot drift from the region's Domain claim (domain-algebra.md §5). The field is held at the constant
// "a" and the $setField value at a constant, so the INPUT operand $a alone drives the outcome (the field-arg /
// value space is the agreement run).

func genGetFieldDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genObjectInputV, "a")
}
func genGetFieldRegionSpec(t *rapid.T) bson.D {
	return bD(bE("r", bD(bE("$getField", bD(bE("field", "a"), bE("input", "$a"))))))
}

func genSetFieldSuccessDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genObjectV, "a")
}
func genSetFieldNullDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genStrNullishV, "a")
}
func genSetFieldErrorDoc(t *rapid.T, id int) bson.Raw {
	return regionFieldDoc(t, id, genNonObjectV, "a")
}

// genSetFieldRegionSpec applies $setField (with a held value) or $unsetField to the input $a, field held at "a".
func genSetFieldRegionSpec(t *rapid.T) bson.D {
	if rapid.Bool().Draw(t, "sfop") {
		return bD(bE("r", bD(bE("$setField", bD(bE("field", "a"), bE("input", "$a"), bE("value", int32(9)))))))
	}
	return bD(bE("r", bD(bE("$unsetField", bD(bE("field", "a"), bE("input", "$a"))))))
}

// --- field-access ops: the agreement run's mixed corpus + spec generators ---

// genGetSetFieldDoc builds the {_id, dd, fn, x} corpus document for the field-access operators: dd is a
// sub-document (the object input "$dd"/"$$ROOT"), fn a field name, and x a scalar of any BSON kind (the
// non-object input "$x", drawn from genValue). A top-level Timestamp(0,0) is server-generated payload, so it
// is bumped to (0,1) to keep the insert byte-faithful.
func genGetSetFieldDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	sub := value.NewDocument()
	for _, k := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 3).Draw(t, "sp_"+k) != 0 {
			sub.Set(k, genValue(1).Draw(t, "sv_"+k))
		}
	}
	d.Set("dd", sub)
	d.Set("fn", value.Str(rapid.SampledFrom([]string{"a", "b", "c", "z"}).Draw(t, "fn")))
	x := genValue(0).Draw(t, "x") // a scalar (used as a non-object input / a set value)
	if ts, ok := x.(value.Timestamp); ok && ts.T == 0 && ts.I == 0 {
		x = value.Timestamp{T: 0, I: 1} // top-level Timestamp(0,0) is server-generated payload.
	}
	d.Set("x", x)
	return mustRawDoc(d)
}

// genGetSetFieldSpec builds the $project body for one field-access operator: $getField (shorthand or
// {field,input}), $setField ({field,input,value} — value may be $$REMOVE), or $unsetField ({field,input}).
// The field arg roams genFieldArg (literal / dynamic / non-string / non-constant), the input roams object /
// null / missing / scalar / $$ROOT.
func genGetSetFieldSpec(t *rapid.T) bson.D {
	input := rapid.SampledFrom([]any{"$dd", nil, "$nope", "$x", "$$ROOT"}).Draw(t, "inp")
	var expr any
	switch rapid.SampledFrom([]string{"$getField", "$setField", "$unsetField"}).Draw(t, "fop") {
	case "$getField":
		if rapid.Bool().Draw(t, "shorthand") {
			expr = bD(bE("$getField", genFieldArg(t)))
		} else {
			expr = bD(bE("$getField", bD(bE("field", genFieldArg(t)), bE("input", input))))
		}
	case "$setField":
		val := rapid.SampledFrom([]any{int32(9), "hello", "$$REMOVE", "$x", "$dd", nil}).Draw(t, "sval")
		expr = bD(bE("$setField", bD(bE("field", genFieldArg(t)), bE("input", input), bE("value", val))))
	default:
		expr = bD(bE("$unsetField", bD(bE("field", genFieldArg(t)), bE("input", input))))
	}
	return bD(bE("r", expr))
}

// TestDiffGetSetFieldAgreement is the field-access ops' agreement differential (regions ⊥ agreement,
// domain-algebra.md §6): the field-arg validation (3041704/4161106-4161108), the $setField value / $$REMOVE
// space, the $getField shorthand, and the full input roam the per-outcome region runs hold at a single operand
// with constant field/value, asserting both backends agree on the outcome.
func TestDiffGetSetFieldAgreement(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	trial := projectTrial(6, false, genGetSetFieldDoc, genGetSetFieldSpec, bsoncompare.ByteExact())
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, trial)
	})
}
