//go:build conformance

package mongotest

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// genGetSetFieldDoc builds the {_id, dd, fn, x} corpus document for the field-access operators: dd is a
// sub-document (the object input "$dd"/"$$ROOT"), fn a field name, and x a scalar of any BSON kind (the
// non-object input "$x", drawn from genValue). A top-level Timestamp(0,0) is server-generated payload, so it
// is bumped to (0,1) to keep the insert byte-faithful. The corpus generator regionRunGens binds to the
// getSetField "object" run (TestDiffRegions).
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
