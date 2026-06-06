//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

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

// TestDiffGetSetFieldRegions drives the field-access operators ($getField/$setField/$unsetField) per region
// from the spine (docs/design/surface.md §11.5): the single byteExact "object" region. It replaces the
// deleted TestDiffGetSetFieldRapid — $getField (literal field read; field may be dynamic, 3041704 if
// non-string; input missing→missing/null→null/non-object→missing), $setField (constant-string field
// set/append, $$REMOVE removes, input nullish→null/non-object→4161105, field validation 4161106-4161108),
// and $unsetField must agree with the oracle byte-for-byte (value/document + error code). $setField output
// preserves field order (in-place update, append, remove), so the comparison is byte-exact.
func TestDiffGetSetFieldRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	region, ok := regionByName(catalogue.GetSetFieldPartitions()["$getField"], "object")
	if !ok {
		t.Fatal("field-access region \"object\" not declared")
	}
	spec := compareSpecForRegion(t, region)
	t.Run("object", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			clearColl(t, b, coll)
			ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
			docs := make([]bson.Raw, ndocs)
			for i := range docs {
				docs[i] = genGetSetFieldDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
			pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", genGetSetFieldSpec(t)))}
			cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), spec)
		})
	})
}
