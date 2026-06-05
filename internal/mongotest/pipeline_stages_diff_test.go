//go:build conformance

package mongotest

import (
	"math"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $unionWith differential. $unionWith appends a foreign collection (optionally run through a
// sub-pipeline) after the input stream — a union-ALL, no dedup. Two reused collections are seeded with
// DISJOINT _id ranges (main 0.., foreign 1000..) so a trailing $sort {_id:1} gives a total order; the
// sub-pipeline uses only non-modifying, _id-preserving stages so duplicates from a nested $unionWith
// stay byte-identical (harmless sort ties). Covers the string form, the object form (with/without a
// sub-pipeline), recursion, and the parse errors (non-object/string → FailedToParse, unknown field →
// 40415, coll-less without $documents → FailedToParse). ---

func genUnionDoc(t *rapid.T, id int, tag string) bson.Raw {
	d := bD(bE("_id", int32(id)), bE("a", int32(rapid.IntRange(0, 5).Draw(t, "ua"))), bE("tag", tag))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genUnionSub draws a $unionWith sub-pipeline of non-modifying, _id-preserving stages (or none).
func genUnionSub(t *rapid.T) bson.A {
	switch rapid.IntRange(0, 5).Draw(t, "usub") {
	case 0:
		return nil
	case 1:
		return bson.A{bD(bE("$match", bD(bE("a", bD(bE("$gte", int32(rapid.IntRange(0, 5).Draw(t, "usm"))))))))}
	case 2:
		return bson.A{bD(bE("$limit", int32(rapid.IntRange(1, 4).Draw(t, "usl"))))}
	case 3:
		return bson.A{bD(bE("$skip", int32(rapid.IntRange(0, 3).Draw(t, "uss"))))}
	case 4:
		return bson.A{bD(bE("$match", bD(bE("tag", "f")))), bD(bE("$sort", bD(bE("_id", int32(-1)))))}
	default:
		return bson.A{bD(bE("$sort", bD(bE("a", int32(1)))))}
	}
}

func genUnionPipeline(t *rapid.T, foreign string) bson.A {
	p := bson.A{}
	if rapid.Bool().Draw(t, "uleadmatch") {
		p = append(p, bD(bE("$match", bD(bE("a", bD(bE("$lte", int32(rapid.IntRange(0, 5).Draw(t, "ulm")))))))))
	}
	if rapid.IntRange(0, 6).Draw(t, "uinvalid") == 0 {
		p = append(p, rapid.SampledFrom([]any{
			bD(bE("$unionWith", int32(123))),                                         // non-object/string → FailedToParse (9)
			bD(bE("$unionWith", bD(bE("coll", foreign), bE("bad", int32(1))))),       // unknown field → 40415
			bD(bE("$unionWith", bD(bE("pipeline", bson.A{bD(bE("$match", bD()))})))), // coll-less, no $documents → FailedToParse (9)
		}).Draw(t, "ubad"))
		return p // parse fails; no trailing sort needed
	}
	switch rapid.IntRange(0, 3).Draw(t, "uform") {
	case 0:
		p = append(p, bD(bE("$unionWith", foreign))) // string form
	case 1:
		p = append(p, bD(bE("$unionWith", bD(bE("coll", foreign))))) // object, no sub-pipeline
	case 2:
		inner := bD(bE("coll", foreign))
		if sub := genUnionSub(t); sub != nil {
			inner = append(inner, bE("pipeline", sub))
		}
		p = append(p, bD(bE("$unionWith", inner)))
	default: // nested $unionWith (recursion) over the foreign collection
		p = append(p, bD(bE("$unionWith", bD(bE("coll", foreign), bE("pipeline", bson.A{bD(bE("$unionWith", foreign))})))))
	}
	p = append(p, bD(bE("$sort", bD(bE("_id", int32(1)))))) // total order (disjoint _ids; identical dupes tie harmlessly)
	return p
}

// TestDiffUnionWithRapid: a random $unionWith pipeline over two reused collections must agree with the
// oracle on the unioned result (after a deterministic trailing sort) and on the parse-error codes.
func TestDiffUnionWithRapid(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, main)
		clearColl(t, b, foreign)
		if nMain := rapid.IntRange(0, 5).Draw(t, "nmain"); nMain > 0 {
			docs := make([]bson.Raw, nMain)
			for i := range docs {
				docs[i] = genUnionDoc(t, i, "m")
			}
			insertBoth(t, b, main, docs)
		}
		if nForeign := rapid.IntRange(0, 5).Draw(t, "nfor"); nForeign > 0 {
			docs := make([]bson.Raw, nForeign)
			for i := range docs {
				docs[i] = genUnionDoc(t, 1000+i, "f")
			}
			insertBoth(t, b, foreign, docs)
		}
		cmd := bD(bE("aggregate", main), bE("pipeline", genUnionPipeline(t, foreign)), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $facet differential. $facet runs N named sub-pipelines over the SAME input and emits one document
// {name: [results], ...}. A leading $sort {_id:1} fixes the input order; each sub-pipeline is built to
// produce a deterministic order (scan order preserved by $match/$project, or an explicit total $sort,
// or $group-then-$sort on the distinct group key) so the order-sensitive array compare is stable.
// Covers valid specs and the parse errors (non-empty-object 40169, arg-not-array 40170, elem-not-object
// 40171, facet-disallowed stage 40600, and the field-path name rules 16410/16412). ---

func genFacetDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)), bE("a", int32(rapid.IntRange(0, 5).Draw(t, "fa"))), bE("b", int32(rapid.IntRange(0, 5).Draw(t, "fb"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genFacetSub draws a deterministic-order sub-pipeline for one facet.
func genFacetSub(t *rapid.T) bson.A {
	switch rapid.IntRange(0, 5).Draw(t, "fsub") {
	case 0:
		return bson.A{bD(bE("$match", bD(bE("a", bD(bE("$gte", int32(rapid.IntRange(0, 5).Draw(t, "fsm"))))))))}
	case 1:
		return bson.A{bD(bE("$sort", bD(bE("a", int32(1)), bE("_id", int32(1)))))}
	case 2:
		return bson.A{bD(bE("$count", "cnt"))}
	case 3:
		return bson.A{bD(bE("$sort", bD(bE("a", int32(-1)), bE("_id", int32(1))))), bD(bE("$limit", int32(rapid.IntRange(1, 4).Draw(t, "fsl"))))}
	case 4:
		return bson.A{bD(bE("$group", bD(bE("_id", "$a"), bE("n", bD(bE("$sum", int32(1))))))), bD(bE("$sort", bD(bE("_id", int32(1)))))}
	default:
		return bson.A{bD(bE("$match", bD(bE("b", bD(bE("$lte", int32(rapid.IntRange(0, 5).Draw(t, "fsmb")))))))), bD(bE("$project", bD(bE("a", int32(1)))))}
	}
}

func genFacetSpec(t *rapid.T) any {
	if rapid.IntRange(0, 5).Draw(t, "finvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("$facet", bD())),                                                         // empty → 40169
			bD(bE("$facet", int32(5))),                                                     // non-object → 40169
			bD(bE("$facet", bD(bE("f", int32(5))))),                                        // arg not array → 40170
			bD(bE("$facet", bD(bE("f", bson.A{int32(5)})))),                                // elem not object → 40171
			bD(bE("$facet", bD(bE("f", bson.A{bD(bE("$facet", bD(bE("g", bson.A{}))))})))), // nested $facet → 40600
			bD(bE("$facet", bD(bE("f", bson.A{bD(bE("$out", "x"))})))),                     // $out disallowed → 40600
			bD(bE("$facet", bD(bE("a.b", bson.A{bD(bE("$match", bD()))})))),                // dotted name → 16412
			bD(bE("$facet", bD(bE("$x", bson.A{bD(bE("$match", bD()))})))),                 // $-prefixed name → 16410
		}).Draw(t, "fbad")
	}
	names := []string{"f1", "f2", "f3", "counts", "matched"}
	k := rapid.IntRange(1, 3).Draw(t, "fn")
	spec := bD()
	for i := 0; i < k; i++ {
		spec = append(spec, bE(names[i], genFacetSub(t)))
	}
	return bD(bE("$facet", spec))
}

// TestDiffFacetRapid: a random $facet over a corpus must agree with the oracle on the single output
// document (each facet's result array, value-exact and order-sensitive) and the parse-error codes.
func TestDiffFacetRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genFacetDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genFacetSpec(t)}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $lookup (equality form) differential. For each main document, the foreign documents whose b
// equals its a are collected into the array field "joined" (a left outer equi-join). The join keys a/b
// range over scalar / null / missing / array values to exercise the null-join (missing→null), the local
// array flattening, and the foreign $in array semantics. Two reused collections with disjoint _id
// ranges; a leading+trailing $sort {_id:1} makes the output order (and the foreign-scan order of each
// joined array) deterministic. Covers the parse errors (all FailedToParse: non-object, missing
// from/as, only-one-of-local/foreign, unknown arg, non-string from). ---

func genLookupKeyField(t *rapid.T, d bson.D, field, tag string) bson.D {
	switch rapid.IntRange(0, 4).Draw(t, "lk"+tag) {
	case 0:
		// field absent (missing → joins on null)
	case 1:
		d = append(d, bE(field, nil)) // null
	case 2:
		d = append(d, bE(field, bson.A{int32(rapid.IntRange(0, 4).Draw(t, "lka"+tag)), int32(rapid.IntRange(0, 4).Draw(t, "lkb"+tag))}))
	default:
		d = append(d, bE(field, int32(rapid.IntRange(0, 4).Draw(t, "lkv"+tag))))
	}
	return d
}

func genLookupMainDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	d = genLookupKeyField(t, d, "a", "m")
	d = append(d, bE("x", int32(rapid.IntRange(0, 9).Draw(t, "lmx"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genLookupForeignDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	d = genLookupKeyField(t, d, "b", "f")
	d = append(d, bE("y", int32(rapid.IntRange(0, 9).Draw(t, "lfy"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genLookupStage(t *rapid.T, foreign string) bson.D {
	if rapid.IntRange(0, 6).Draw(t, "linvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("$lookup", int32(5))), // not object → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("as", "j")))),                                               // missing foreignField → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("foreignField", "b"), bE("as", "j")))),                                             // missing localField → 9
			bD(bE("$lookup", bD(bE("localField", "a"), bE("foreignField", "b"), bE("as", "j")))),                                           // missing from → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "b")))),                                     // missing as → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "b"), bE("as", "j"), bE("bad", int32(1))))), // unknown arg → 9
			bD(bE("$lookup", bD(bE("from", int32(5)), bE("localField", "a"), bE("foreignField", "b"), bE("as", "j")))),                     // from not string → 9
		}).Draw(t, "lbad")
	}
	return bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "b"), bE("as", "joined"))))
}

// TestDiffLookupRapid: a random equality-form $lookup over two reused collections must agree with the
// oracle on the joined output (the matched foreign documents per input document) and the parse errors.
func TestDiffLookupRapid(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, main)
		clearColl(t, b, foreign)
		if nMain := rapid.IntRange(0, 5).Draw(t, "nmain"); nMain > 0 {
			docs := make([]bson.Raw, nMain)
			for i := range docs {
				docs[i] = genLookupMainDoc(t, i)
			}
			insertBoth(t, b, main, docs)
		}
		if nForeign := rapid.IntRange(0, 5).Draw(t, "nfor"); nForeign > 0 {
			docs := make([]bson.Raw, nForeign)
			for i := range docs {
				docs[i] = genLookupForeignDoc(t, 1000+i)
			}
			insertBoth(t, b, foreign, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genLookupStage(t, foreign), bD(bE("$sort", bD(bE("_id", int32(1)))))}
		cmd := bD(bE("aggregate", main), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $lookup correlated sub-pipeline (let/pipeline) differential. For each input document the 'let'
// variables are bound to expressions over that document, and the sub-pipeline runs over the foreign
// collection with $$vars in scope; its output collects into "joined". Forms exercised: a correlated
// $match/$expr, $project, and $addFields over $$v; a correlated $group accumulator ($sum:"$$v"); a
// non-correlated pure pipeline; and the combined localField/foreignField+pipeline+let form (equi-join
// pre-filter + reshape). Every multi-document sub-pipeline ends with $sort {_id:1} so the joined-array
// order is deterministic ($group uses a single null key, so it is order-free). Parse errors (all
// FailedToParse=9): let-without-pipeline, localField-without-foreignField (with a pipeline), non-object
// let, and missing 'as'. Reuses the {_id,a,x}/{_id,b,y} corpora of the equality-form test. ---

func genLookupPipelineStage(t *rapid.T, foreign string) bson.D {
	sortStage := bD(bE("$sort", bD(bE("_id", int32(1)))))
	if rapid.IntRange(0, 7).Draw(t, "lpinvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			// let without pipeline → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "b"), bE("as", "joined"), bE("let", bD(bE("v", "$a")))))),
			// localField without foreignField (with a pipeline) → 9 (both-or-neither)
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("as", "joined"), bE("pipeline", bson.A{sortStage})))),
			// let not an object → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("as", "joined"), bE("pipeline", bson.A{sortStage}), bE("let", int32(5))))),
			// missing as → 9
			bD(bE("$lookup", bD(bE("from", foreign), bE("pipeline", bson.A{sortStage})))),
		}).Draw(t, "lpbad")
	}
	switch rapid.IntRange(0, 5).Draw(t, "lpform") {
	case 0: // correlated $match/$expr over $$v (v = the input document's a)
		cmp := rapid.SampledFrom([]string{"$eq", "$gte", "$lt"}).Draw(t, "lpcmp")
		pipe := bson.A{bD(bE("$match", bD(bE("$expr", bD(bE(cmp, bson.A{"$b", "$$v"})))))), sortStage}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("v", "$a"))), bE("pipeline", pipe), bE("as", "joined"))))
	case 1: // non-correlated pure pipeline (no let / no localField)
		pipe := bson.A{bD(bE("$match", bD(bE("$expr", bD(bE("$lt", bson.A{"$b", int32(3)})))))), sortStage}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("pipeline", pipe), bE("as", "joined"))))
	case 2: // combined localField/foreignField + pipeline + let (equi-join pre-filter, then reshape with $$w)
		pipe := bson.A{bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1)), bE("s", bD(bE("$add", bson.A{"$y", "$$w"})))))), sortStage}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "b"), bE("let", bD(bE("w", "$x"))), bE("pipeline", pipe), bE("as", "joined"))))
	case 3: // correlated $project over $$v
		pipe := bson.A{bD(bE("$project", bD(bE("_id", int32(1)), bE("eq", bD(bE("$eq", bson.A{"$b", "$$v"})))))), sortStage}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("v", "$a"))), bE("pipeline", pipe), bE("as", "joined"))))
	case 4: // correlated $group accumulator over $$v (v = the input's x; single null key → order-free)
		pipe := bson.A{bD(bE("$group", bD(bE("_id", nil), bE("s", bD(bE("$sum", "$$v"))), bE("c", bD(bE("$sum", int32(1)))))))}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("v", "$x"))), bE("pipeline", pipe), bE("as", "joined"))))
	default: // correlated $addFields over $$v (a missing $$v drops the field, in both engines)
		pipe := bson.A{bD(bE("$addFields", bD(bE("fromVar", "$$v")))), sortStage}
		return bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("v", "$a"))), bE("pipeline", pipe), bE("as", "joined"))))
	}
}

// TestDiffLookupPipelineRapid: a random correlated-sub-pipeline $lookup over two reused collections
// must agree with the oracle on the joined output and the parse errors.
func TestDiffLookupPipelineRapid(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, main)
		clearColl(t, b, foreign)
		if nMain := rapid.IntRange(0, 5).Draw(t, "nmain"); nMain > 0 {
			docs := make([]bson.Raw, nMain)
			for i := range docs {
				docs[i] = genLookupMainDoc(t, i)
			}
			insertBoth(t, b, main, docs)
		}
		if nForeign := rapid.IntRange(0, 5).Draw(t, "nfor"); nForeign > 0 {
			docs := make([]bson.Raw, nForeign)
			for i := range docs {
				docs[i] = genLookupForeignDoc(t, 1000+i)
			}
			insertBoth(t, b, foreign, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genLookupPipelineStage(t, foreign), bD(bE("$sort", bD(bE("_id", int32(1)))))}
		cmd := bD(bE("aggregate", main), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func TestDiffLookupCorrelatedNestedAndDesugaredStages(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	extra := freshColl()
	graph := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	defer dropColl(b, extra)
	defer dropColl(b, graph)
	rawDocs := func(docs ...bson.D) []bson.Raw {
		t.Helper()
		out := make([]bson.Raw, len(docs))
		for i, doc := range docs {
			raw, err := bson.Marshal(doc)
			if err != nil {
				t.Fatalf("marshal test doc: %v", err)
			}
			out[i] = bson.Raw(raw)
		}
		return out
	}
	insertBoth(t, b, main, rawDocs(
		bD(bE("_id", int32(1)), bE("a", int32(1)), bE("ok", true)),
		bD(bE("_id", int32(2)), bE("a", int32(6)), bE("ok", false)),
	))
	insertBoth(t, b, foreign, rawDocs(
		bD(bE("_id", int32(10)), bE("b", int32(1)), bE("y", nil)),
		bD(bE("_id", int32(11)), bE("b", int32(6)), bE("y", int32(2))),
	))
	insertBoth(t, b, extra, rawDocs(
		bD(bE("_id", int32(20)), bE("main", int32(1)), bE("foreign", int32(1))),
		bD(bE("_id", int32(21)), bE("main", int32(6)), bE("foreign", int32(6))),
		bD(bE("_id", int32(22)), bE("main", int32(1)), bE("foreign", int32(6))),
	))
	insertBoth(t, b, graph, rawDocs(
		bD(bE("_id", int32(30)), bE("v", int32(1)), bE("ok", true)),
		bD(bE("_id", int32(31)), bE("v", int32(6)), bE("ok", false)),
	))
	sortID := bD(bE("$sort", bD(bE("_id", int32(1)))))
	cases := []struct {
		name     string
		pipeline bson.A
	}{
		{
			name: "bucket",
			pipeline: bson.A{
				bD(bE("$bucket", bD(
					bE("groupBy", "$$v"),
					bE("boundaries", bson.A{int32(0), int32(5), int32(10)}),
					bE("output", bD(bE("total", bD(bE("$sum", "$$v"))), bE("n", bD(bE("$sum", int32(1)))))),
				))),
			},
		},
		{
			name: "bucketAuto",
			pipeline: bson.A{
				bD(bE("$bucketAuto", bD(
					bE("groupBy", "$$v"),
					bE("buckets", int32(1)),
					bE("output", bD(bE("total", bD(bE("$sum", "$$v"))), bE("vals", bD(bE("$push", "$b"))))),
				))),
			},
		},
		{
			name: "sortByCount",
			pipeline: bson.A{
				bD(bE("$sortByCount", "$$v")),
			},
		},
		{
			name: "setWindowFields",
			pipeline: bson.A{
				bD(bE("$setWindowFields", bD(
					bE("sortBy", bD(bE("_id", int32(1)))),
					bE("partitionBy", "$$v"),
					bE("output", bD(
						bE("sumV", bD(bE("$sum", "$$v"), bE("window", bD(bE("documents", bson.A{"unbounded", "current"}))))),
						bE("shifted", bD(bE("$shift", bD(bE("output", "$$v"), bE("by", int32(0)))))),
					)),
				))),
				bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1)), bE("sumV", int32(1)), bE("shifted", int32(1))))),
				sortID,
			},
		},
		{
			name: "fill",
			pipeline: bson.A{
				bD(bE("$fill", bD(
					bE("sortBy", bD(bE("_id", int32(1)))),
					bE("partitionBy", "$$v"),
					bE("output", bD(bE("y", bD(bE("method", "locf"))), bE("z", bD(bE("value", "$$v"))))),
				))),
				bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1)), bE("y", int32(1)), bE("z", int32(1))))),
				sortID,
			},
		},
		{
			name: "redact",
			pipeline: bson.A{
				bD(bE("$redact", bD(bE("$cond", bson.A{bD(bE("$eq", bson.A{"$$v", int32(1)})), "$$KEEP", "$$PRUNE"})))),
				sortID,
			},
		},
		{
			name: "unionWith-documents",
			pipeline: bson.A{
				bD(bE("$unionWith", bD(bE("pipeline", bson.A{bD(bE("$documents", bson.A{bD(bE("_id", int32(900)), bE("b", "$$v"))}))})))),
				sortID,
			},
		},
		{
			name: "facet",
			pipeline: bson.A{
				bD(bE("$facet", bD(
					bE("hits", bson.A{bD(bE("$match", bD(bE("$expr", bD(bE("$eq", bson.A{"$b", "$$v"})))))), bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1))))), sortID}),
					bE("grouped", bson.A{bD(bE("$group", bD(bE("_id", "$$v"), bE("n", bD(bE("$sum", int32(1)))))))}),
				))),
			},
		},
		{
			name: "nestedLookup",
			pipeline: bson.A{
				bD(bE("$lookup", bD(
					bE("from", extra),
					bE("let", bD(bE("outerCopy", "$$v"), bE("v", "$b"))),
					bE("pipeline", bson.A{
						bD(bE("$match", bD(bE("$expr", bD(bE("$and", bson.A{bD(bE("$eq", bson.A{"$main", "$$outerCopy"})), bD(bE("$eq", bson.A{"$foreign", "$$v"}))})))))),
						bD(bE("$project", bD(bE("_id", int32(1)), bE("main", int32(1)), bE("foreign", int32(1))))),
						sortID,
					}),
					bE("as", "nested"),
				))),
				bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1)), bE("nested", int32(1))))),
				sortID,
			},
		},
		{
			name: "graphLookup",
			pipeline: bson.A{
				bD(bE("$graphLookup", bD(
					bE("from", graph),
					bE("startWith", "$$v"),
					bE("connectFromField", "link"),
					bE("connectToField", "v"),
					bE("restrictSearchWithMatch", bD(bE("$expr", bD(bE("$eq", bson.A{"$ok", "$$ok"}))))),
					bE("as", "g"),
				))),
				bD(bE("$project", bD(bE("_id", int32(1)), bE("b", int32(1)), bE("g", int32(1))))),
				sortID,
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lookup := bD(bE("$lookup", bD(
				bE("from", foreign),
				bE("let", bD(bE("v", "$a"), bE("ok", "$ok"))),
				bE("pipeline", c.pipeline),
				bE("as", "joined"),
			)))
			cmd := bD(bE("aggregate", main), bE("pipeline", bson.A{sortID, lookup, sortID}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
		})
	}
}

// --- $graphLookup differential. Per input document, a breadth-first transitive closure over a foreign
// "graph" collection: startWith ("$start") seeds the frontier, each round matches foreign docs whose
// connectToField "v" is in the frontier, and their connectFromField "link" (possibly an array →
// multi-edge) seeds the next round; visited docs (dedup by _id) collect into "g". v/link/start range
// over int / array / null / absent, over a small label space (0..3) so small collections form dense
// graphs with cycles and diamonds. Exercises maxDepth (incl. 0), depthField, and restrictSearchWithMatch.
// mongod assembles "g" from an unordered map, so its element ORDER is unspecified (testing.md §5): both
// results are normalized by sorting "g" by element _id before comparison (the first-discovery depth is
// order-independent, so depthField stays exact). Parse errors: spec non-object (9), maxDepth
// non-numeric/negative/non-integral (40100/40101/40102), non-string field (40103), unknown arg (40104),
// missing required (40105), restrict non-object (40185). ---

func genGraphForeignDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)), bE("v", int32(rapid.IntRange(0, 3).Draw(t, "gfv"))))
	switch rapid.IntRange(0, 4).Draw(t, "gflk") { // link = connectFromField (the out-edges)
	case 0:
		// absent
	case 1:
		d = append(d, bE("link", nil))
	case 2:
		d = append(d, bE("link", bson.A{int32(rapid.IntRange(0, 3).Draw(t, "gfla")), int32(rapid.IntRange(0, 3).Draw(t, "gflb"))}))
	default:
		d = append(d, bE("link", int32(rapid.IntRange(0, 3).Draw(t, "gflv"))))
	}
	d = append(d, bE("flag", rapid.Bool().Draw(t, "gff"))) // for restrictSearchWithMatch
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genGraphMainDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 4).Draw(t, "gms") { // start = the startWith seed
	case 0:
		// absent → startWith "$start" yields missing
	case 1:
		d = append(d, bE("start", nil))
	case 2:
		d = append(d, bE("start", bson.A{int32(rapid.IntRange(0, 3).Draw(t, "gmsa")), int32(rapid.IntRange(0, 3).Draw(t, "gmsb"))}))
	default:
		d = append(d, bE("start", int32(rapid.IntRange(0, 3).Draw(t, "gmsv"))))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genGraphLookupStage(t *rapid.T, foreign string) bson.D {
	if rapid.IntRange(0, 7).Draw(t, "ginvalid") == 0 {
		base := func(extra ...bson.E) bson.D {
			d := bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("connectToField", "v"), bE("as", "g"))
			return append(d, extra...)
		}
		return rapid.SampledFrom([]bson.D{
			bD(bE("$graphLookup", int32(5))), // not object → 9
			bD(bE("$graphLookup", bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("as", "g")))),                                 // missing connectToField → 40105
			bD(bE("$graphLookup", base(bE("maxDepth", "x")))),                                                                                                         // maxDepth non-numeric → 40100
			bD(bE("$graphLookup", base(bE("maxDepth", int32(-1))))),                                                                                                   // maxDepth negative → 40101
			bD(bE("$graphLookup", base(bE("maxDepth", 1.5)))),                                                                                                         // maxDepth non-integral → 40102
			bD(bE("$graphLookup", bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("connectToField", int32(5)), bE("as", "g")))), // connectToField not string → 40103
			bD(bE("$graphLookup", base(bE("bad", int32(1))))),                                                                                                         // unknown arg → 40104
			bD(bE("$graphLookup", base(bE("restrictSearchWithMatch", int32(5))))),                                                                                     // restrict non-object → 40185
		}).Draw(t, "gbad")
	}
	gl := bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("connectToField", "v"), bE("as", "g"))
	if rapid.Bool().Draw(t, "gmaxdepth") {
		gl = append(gl, bE("maxDepth", int64(rapid.IntRange(0, 3).Draw(t, "gmd"))))
	}
	if rapid.Bool().Draw(t, "gdepthfield") {
		gl = append(gl, bE("depthField", "d"))
	}
	switch rapid.IntRange(0, 2).Draw(t, "grestrict") {
	case 1:
		gl = append(gl, bE("restrictSearchWithMatch", bD(bE("flag", bD(bE("$ne", true))))))
	case 2:
		gl = append(gl, bE("restrictSearchWithMatch", bD(bE("v", bD(bE("$lt", int32(rapid.IntRange(0, 3).Draw(t, "grv"))))))))
	}
	return bD(bE("$graphLookup", gl))
}

// graphElemID returns a "g" element's _id for normalization (all foreign _ids are int32 here).
func graphElemID(v value.Value) value.Value {
	if doc, ok := v.(*value.Document); ok {
		if id, ok := doc.Get("_id"); ok {
			return id
		}
	}
	return value.Null{}
}

// normalizeGraphResults sorts each result document's asField array by element _id, so the comparison
// is order-insensitive over the array mongod assembles in unspecified order.
func normalizeGraphResults(r findResult, asField string) {
	if r.failed {
		return
	}
	for i, raw := range r.docs {
		d, err := value.FromRaw(raw)
		if err != nil {
			continue
		}
		av, ok := d.Get(asField)
		arr, isArr := av.(value.Array)
		if !ok || !isArr {
			continue
		}
		sorted := append(value.Array{}, arr...)
		slices.SortStableFunc(sorted, func(x, y value.Value) int { return value.Compare(graphElemID(x), graphElemID(y)) })
		d.Set(asField, sorted)
		if out, err := d.ToRaw(); err == nil {
			r.docs[i] = out
		}
	}
}

// TestDiffGraphLookupRapid: a random $graphLookup over two reused collections must agree with the
// oracle on the transitive-closure output (sorted by _id for the unspecified array order) and the
// parse errors.
func TestDiffGraphLookupRapid(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, main)
		clearColl(t, b, foreign)
		if nMain := rapid.IntRange(0, 4).Draw(t, "nmain"); nMain > 0 {
			docs := make([]bson.Raw, nMain)
			for i := range docs {
				docs[i] = genGraphMainDoc(t, i)
			}
			insertBoth(t, b, main, docs)
		}
		if nForeign := rapid.IntRange(0, 6).Draw(t, "nfor"); nForeign > 0 {
			docs := make([]bson.Raw, nForeign)
			for i := range docs {
				docs[i] = genGraphForeignDoc(t, 1000+i)
			}
			insertBoth(t, b, foreign, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genGraphLookupStage(t, foreign), bD(bE("$sort", bD(bE("_id", int32(1)))))}
		cmd := bD(bE("aggregate", main), bE("pipeline", pipeline), bE("cursor", bD()))
		o := runAggregate(t, b.oracle, cmd)
		m := runAggregate(t, b.moncko, cmd)
		normalizeGraphResults(o, "g")
		normalizeGraphResults(m, "g")
		compareResults(t, o, m, logicalSpec())
	})
}

// --- $sortByCount differential. Desugars to {$group:{_id:<arg>,count:{$sum:1}}} then {$sort:{count:-1}}.
// Documents carry a low-cardinality group field 'g' (so counts tie) and a value 'n'; the stage groups
// by g (a field path) or by an expression ($mod). The {count:-1} sort leaves tied counts in an
// unspecified order in both engines, so the test appends {count:-1,_id:1} for a total order. Parse
// errors: object whose first field is not $-prefixed (40147), non-$ string (40148), non-string/object
// (40149). ---

func genSortByCountDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)),
		bE("g", int32(rapid.IntRange(0, 3).Draw(t, "scg"))),
		bE("n", int32(rapid.IntRange(0, 9).Draw(t, "scn"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genSortByCountStage(t *rapid.T) bson.D {
	if rapid.IntRange(0, 5).Draw(t, "scinvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("$sortByCount", bD(bE("x", int32(1))))), // object, first field not $ → 40147
			bD(bE("$sortByCount", "g")),                   // string not $-prefixed → 40148
			bD(bE("$sortByCount", "$")),                   // bare "$" → 40148
			bD(bE("$sortByCount", int32(5))),              // number → 40149
			bD(bE("$sortByCount", bson.A{int32(1)})),      // array → 40149
		}).Draw(t, "scbad")
	}
	if rapid.Bool().Draw(t, "scform") {
		return bD(bE("$sortByCount", "$g")) // field path
	}
	return bD(bE("$sortByCount", bD(bE("$mod", bson.A{"$n", int32(3)})))) // expression
}

// TestDiffSortByCountRapid: a random $sortByCount must agree with the oracle (group keys and counts,
// with a deterministic tie-break sort applied).
func TestDiffSortByCountRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		if n := rapid.IntRange(0, 8).Draw(t, "ndocs"); n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genSortByCountDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		pipeline := bson.A{genSortByCountStage(t), bD(bE("$sort", bD(bE("count", int32(-1)), bE("_id", int32(1)))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $sample differential. {size:N} returns a random sample of min(N,|coll|) DISTINCT documents.
// Being non-deterministic, the differential checks the CONTRACT on each side independently — result
// size = min(N,n), every result _id drawn from the input, no duplicates — rather than comparing which
// documents (moncko and the oracle draw independently). A fractional size truncates (safeNumberLong),
// it does not reject. Parse errors share exact codes: spec non-object (28745), size non-numeric (28746),
// negative (28747), unknown field (28748), missing size (28749). ---

func checkSample(t *rapid.T, who string, r findResult, n, want int) {
	if r.failed {
		t.Errorf("$sample %s unexpectedly failed (code=%d)", who, r.code)
		return
	}
	if len(r.docs) != want {
		t.Errorf("$sample %s size = %d, want %d (n=%d)", who, len(r.docs), want, n)
		return
	}
	seen := make(map[int32]bool, len(r.docs))
	for _, raw := range r.docs {
		id, ok := raw.Lookup("_id").Int32OK()
		if !ok {
			t.Errorf("$sample %s result _id missing/wrong type", who)
			continue
		}
		if id < 0 || int(id) >= n {
			t.Errorf("$sample %s returned _id %d not in input [0,%d)", who, id, n)
		}
		if seen[id] {
			t.Errorf("$sample %s returned duplicate _id %d", who, id)
		}
		seen[id] = true
	}
}

func TestDiffSampleRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 6).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				raw, err := bson.Marshal(bD(bE("_id", int32(i)), bE("v", int32(rapid.IntRange(0, 9).Draw(t, "sv")))))
				if err != nil {
					panic(err)
				}
				docs[i] = bson.Raw(raw)
			}
			insertBoth(t, b, coll, docs)
		}
		if rapid.IntRange(0, 4).Draw(t, "sinvalid") == 0 {
			stage := rapid.SampledFrom([]bson.D{
				bD(bE("$sample", int32(5))),                                      // not object → 28745
				bD(bE("$sample", bD())),                                          // missing size → 28749
				bD(bE("$sample", bD(bE("size", "x")))),                           // size non-numeric → 28746
				bD(bE("$sample", bD(bE("size", int32(-1))))),                     // negative → 28747
				bD(bE("$sample", bD(bE("size", int32(2)), bE("bad", int32(1))))), // unknown field → 28748
			}).Draw(t, "sbad")
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{stage}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
			return
		}
		k := rapid.IntRange(0, n+2).Draw(t, "ssize")
		var sizeVal any = int32(k)
		if rapid.Bool().Draw(t, "sfrac") {
			sizeVal = float64(k) + 0.5 // truncates to k (safeNumberLong), not rejected
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sample", bD(bE("size", sizeVal))))}), bE("cursor", bD()))
		want := k
		if want > n {
			want = n
		}
		checkSample(t, "oracle", runAggregate(t, b.oracle, cmd), n, want)
		checkSample(t, "moncko", runAggregate(t, b.moncko, cmd), n, want)
	})
}

// --- $redact differential. The expression returns $$DESCEND/$$PRUNE/$$KEEP per (sub-)document, applied
// recursively: documents carry a 'lvl' field at the top level, inside an array of sub-documents
// ('items'), and inside a nested sub-document ('nested'), plus scalars ('tag'/'x') that DESCEND must
// keep. The expression compares $lvl (which resolves against $$CURRENT, descending per level) to a
// threshold and routes to PRUNE/DESCEND/KEEP. $redact is deterministic, so the comparison is exact (a
// leading $sort {_id:1} fixes order; top-level $$PRUNE drops the whole document). An expression that
// returns anything other than the three sentinels is 17053. ---

func genRedactDoc(t *rapid.T, id int) bson.Raw {
	sub := func(tag string) bson.D {
		return bD(bE("lvl", int32(rapid.IntRange(0, 3).Draw(t, tag+"l"))), bE("x", int32(rapid.IntRange(0, 9).Draw(t, tag+"x"))))
	}
	items := bson.A{}
	for k := 0; k < rapid.IntRange(0, 3).Draw(t, "rni"); k++ {
		items = append(items, sub("rit"))
	}
	d := bD(
		bE("_id", int32(id)),
		bE("lvl", int32(rapid.IntRange(0, 3).Draw(t, "rtopl"))),
		bE("tag", int32(rapid.IntRange(0, 9).Draw(t, "rtag"))),
		bE("items", items),
		bE("nested", sub("rnest")),
	)
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genRedactStage(t *rapid.T) bson.D {
	if rapid.IntRange(0, 6).Draw(t, "rinvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("$redact", "$lvl")),    // returns an int → 17053
			bD(bE("$redact", "keepish")), // returns a non-sentinel string → 17053
			bD(bE("$redact", int32(1))),  // returns 1 → 17053
		}).Draw(t, "rbad")
	}
	thr := int32(rapid.IntRange(0, 3).Draw(t, "rthr"))
	switch rapid.IntRange(0, 2).Draw(t, "rform") {
	case 0:
		return bD(bE("$redact", bD(bE("$cond", bson.A{bD(bE("$eq", bson.A{"$lvl", thr})), "$$PRUNE", "$$DESCEND"}))))
	case 1:
		return bD(bE("$redact", bD(bE("$cond", bson.A{bD(bE("$lt", bson.A{"$lvl", thr})), "$$PRUNE", "$$KEEP"}))))
	default:
		return bD(bE("$redact", bD(bE("$cond", bson.A{bD(bE("$gte", bson.A{"$lvl", thr})), "$$DESCEND", "$$KEEP"}))))
	}
}

// TestDiffRedactRapid: a random $redact over nested documents must agree with the oracle exactly.
func TestDiffRedactRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		if n := rapid.IntRange(0, 6).Draw(t, "ndocs"); n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genRedactDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genRedactStage(t)}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $documents differential. {$documents: <expr→array of objects>} is a collectionless source
// (aggregate:1) that emits the array's documents. Covers a literal array and a $map expression with an
// optional trailing $match/$sort, plus the validation: an empty {aggregate:1} pipeline (73), a
// {aggregate:1} pipeline whose first stage is not a source (73), $documents in a normal over-a-
// collection aggregate (73), $documents not the first stage (40602), a non-array argument (5858203, at
// runtime), and a non-object array element (40228, at runtime). The "$documents not first" case uses a
// collection aggregate so 40602 is isolated from the collectionless (73) checks. ---

func genDocumentsArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "dn")
	a := make(bson.A, n)
	for i := 0; i < n; i++ {
		a[i] = bD(bE("_id", int32(i)), bE("v", int32(rapid.IntRange(0, 9).Draw(t, "dv"))))
	}
	return a
}

func TestDiffDocumentsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		var cmd bson.D
		switch rapid.IntRange(0, 7).Draw(t, "dform") {
		case 0: // empty collectionless pipeline → 73
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", bson.A{}), bE("cursor", bD()))
		case 1: // collectionless, first stage not a source → 73
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", bson.A{bD(bE("$match", bD()))}), bE("cursor", bD()))
		case 2: // $documents in a normal (over-a-collection) aggregate → 73
			cmd = bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$documents", genDocumentsArray(t)))}), bE("cursor", bD()))
		case 3: // $documents not first (collection aggregate isolates 40602 from the 73 checks)
			cmd = bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$match", bD())), bD(bE("$documents", genDocumentsArray(t)))}), bE("cursor", bD()))
		case 4: // non-array argument → 5858203 (runtime)
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", bson.A{bD(bE("$documents", int32(5)))}), bE("cursor", bD()))
		case 5: // non-object array element → 40228 (runtime)
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", bson.A{bD(bE("$documents", bson.A{int32(1), int32(2)}))}), bE("cursor", bD()))
		case 6: // valid: literal array, optional $match, deterministic $sort
			pipe := bson.A{bD(bE("$documents", genDocumentsArray(t)))}
			if rapid.Bool().Draw(t, "dmatch") {
				pipe = append(pipe, bD(bE("$match", bD(bE("v", bD(bE("$lt", int32(5))))))))
			}
			pipe = append(pipe, bD(bE("$sort", bD(bE("_id", int32(1))))))
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", pipe), bE("cursor", bD()))
		default: // valid: a $map expression producing documents
			inExpr := bD(bE("_id", "$$x"), bE("w", bD(bE("$add", bson.A{"$$x", int32(10)}))))
			mapExpr := bD(bE("$map", bD(bE("input", bson.A{int32(0), int32(1), int32(2)}), bE("as", "x"), bE("in", inExpr))))
			pipe := bson.A{
				bD(bE("$documents", mapExpr)),
				bD(bE("$sort", bD(bE("_id", int32(1))))),
			}
			cmd = bD(bE("aggregate", int32(1)), bE("pipeline", pipe), bE("cursor", bD()))
		}
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// compareCollectionByID reads a collection back (sorted by _id) on both backends and asserts equality —
// used to verify a write stage's effect on the target collection.
func compareCollectionByID(t failer, b *backends, coll string) {
	rb := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD()))
	compareResults(t, runAggregate(t, b.oracle, rb), runAggregate(t, b.moncko, rb), logicalSpec())
}

// --- $out differential. $out replaces the entire target collection with the pipeline output (mongod
// writes to a temp collection then atomically renames it over the target; moncko does the same). Like
// the other DDL differentials (TestDiffRename/TestDiffCreateDrop) this is an imperative table, NOT a
// rapid sweep: DDL is low-rate, and mongod 8.0 SIGSEGVs under high-volume renameCollection (reproduced
// on two distinct machines/kernels, so not an environment quirk). Each scenario seeds the source (and a
// stale target, to verify replacement), runs $out on both backends, compares the (empty) cursor result
// + error code, then reads the written collection back sorted by _id. Covers the string / {db,coll} /
// self forms with an optional $project, an empty source (target emptied), a duplicate-_id output (a
// write error that must leave the target untouched), $out not last (40601), and the spec errors
// (16990 / IDL 40414 / 40415). ---

func TestDiffOut(t *testing.T) {
	b := dialBackends(t)
	doc := func(id int32, extra ...bson.E) bson.Raw {
		raw, err := bson.Marshal(append(bson.D{bE("_id", id)}, extra...))
		if err != nil {
			panic(err)
		}
		return bson.Raw(raw)
	}
	// run executes a $out pipeline on both backends and compares the (empty) cursor result / error code;
	// readback (when set) is the collection whose post-$out contents are then compared.
	run := func(t *testing.T, src string, pipeline bson.A, readback string) {
		cmd := bD(bE("aggregate", src), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		if readback != "" {
			compareCollectionByID(t, b, readback)
		}
	}

	t.Run("replace-string", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(1, bE("a", int32(7))), doc(2, bE("a", int32(8)))})
		insertBoth(t, b, tgt, []bson.Raw{doc(99, bE("old", int32(1)))}) // stale; must be replaced
		run(t, src, bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), bD(bE("$out", tgt))}, tgt)
	})
	t.Run("replace-object", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(1, bE("a", int32(7)))})
		run(t, src, bson.A{bD(bE("$out", bD(bE("db", "d"), bE("coll", tgt))))}, tgt)
	})
	t.Run("replace-with-project", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(1, bE("a", int32(7)), bE("b", int32(5))), doc(2, bE("a", int32(8)), bE("b", int32(6)))})
		run(t, src, bson.A{bD(bE("$project", bD(bE("a", int32(1))))), bD(bE("$out", tgt))}, tgt)
	})
	t.Run("self-out", func(t *testing.T) {
		src := freshColl()
		defer dropColl(b, src)
		insertBoth(t, b, src, []bson.Raw{doc(1, bE("a", int32(7))), doc(2, bE("a", int32(8)))})
		run(t, src, bson.A{bD(bE("$match", bD(bE("a", bD(bE("$gt", int32(7))))))), bD(bE("$out", src))}, src)
	})
	t.Run("empty-source", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, tgt, []bson.Raw{doc(99, bE("old", int32(1)))}) // emptied by $out over an empty source
		run(t, src, bson.A{bD(bE("$out", tgt))}, tgt)
	})
	t.Run("duplicate-id", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(1, bE("a", int32(7))), doc(2, bE("a", int32(8)))})
		insertBoth(t, b, tgt, []bson.Raw{doc(99, bE("old", int32(1)))}) // must survive the failed $out
		pipe := bson.A{bD(bE("$project", bD(bE("_id", bD(bE("$literal", int32(0)))), bE("a", int32(1))))), bD(bE("$out", tgt))}
		run(t, src, pipe, tgt) // both fail (duplicate _id); the target is left untouched on both
	})
	t.Run("not-last", func(t *testing.T) {
		src := freshColl()
		defer dropColl(b, src)
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{bD(bE("$out", "x")), bD(bE("$match", bD()))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
	t.Run("spec-errors", func(t *testing.T) {
		src := freshColl()
		defer dropColl(b, src)
		for _, stage := range []bson.D{
			bD(bE("$out", int32(5))),                                                // not string/object → 16990
			bD(bE("$out", bD(bE("coll", "x")))),                                     // object missing db → 40414
			bD(bE("$out", bD(bE("db", "d"), bE("coll", "x"), bE("bad", int32(1))))), // unknown field → 40415
		} {
			cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{stage}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		}
	})
}

// --- $merge differential. $merge upserts the pipeline output into a target collection, keyed by 'on'
// (default _id). Like the other DDL/write differentials this is an imperative table (mongod cannot take
// high-volume DDL; merge is low-rate). For each mode combination it seeds source + a partially-
// overlapping target, runs $merge on both backends, and compares the (empty) cursor result then the
// target collection. Covers whenMatched replace/keepExisting/merge with whenNotMatched insert/discard,
// whenMatched pipeline with $$new/let, non-_id on fields backed by unique indexes, whenMatched:fail
// (duplicate-key) and whenNotMatched:fail (13113), the string-into shorthand, and the validation surface
// (into 51178/5786800/5786801/40414; on 51186/51134/51187/31465; missing on-index 51183; whenMatched
// 51191 + BadValue enum; whenNotMatched BadValue enum; let 51199 / 51273; the fail/discard combo 51189;
// not-last 40601). ---

func TestDiffMerge(t *testing.T) {
	b := dialBackends(t)
	doc := func(id int32, extra ...bson.E) bson.Raw {
		raw, err := bson.Marshal(append(bson.D{bE("_id", id)}, extra...))
		if err != nil {
			panic(err)
		}
		return bson.Raw(raw)
	}
	srcStd := []bson.Raw{doc(1, bE("a", int32(10)), bE("b", int32(20))), doc(2, bE("a", int32(11)), bE("b", int32(21))), doc(5, bE("a", int32(50)))}
	tgtStd := []bson.Raw{doc(1, bE("a", int32(1)), bE("c", int32(100))), doc(2, bE("a", int32(2)), bE("c", int32(200))), doc(9, bE("a", int32(9)))}

	// merged runs a $merge built by mk(tgt) over seeded src/tgt and compares the resulting target.
	merged := func(t *testing.T, srcDocs, tgtDocs []bson.Raw, mk func(tgt string) bson.D) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		if len(srcDocs) > 0 {
			insertBoth(t, b, src, srcDocs)
		}
		if len(tgtDocs) > 0 {
			insertBoth(t, b, tgt, tgtDocs)
		}
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mk(tgt)}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		compareCollectionByID(t, b, tgt)
	}
	mergeStage := func(tgt string, opts ...bson.E) bson.D {
		return bD(bE("$merge", append(bson.D{bE("into", tgt)}, opts...)))
	}
	createUnique := func(t *testing.T, coll, name string, key bson.D) {
		t.Helper()
		spec := bson.A{bD(bE("key", key), bE("name", name), bE("unique", true))}
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, spec), runCreateIndexes(t, b.moncko, coll, spec))
	}
	mergedIndexed := func(t *testing.T, srcDocs, tgtDocs []bson.Raw, key bson.D, mk func(tgt string) bson.D) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		if len(srcDocs) > 0 {
			insertBoth(t, b, src, srcDocs)
		}
		if len(tgtDocs) > 0 {
			insertBoth(t, b, tgt, tgtDocs)
		}
		createUnique(t, tgt, "merge_on_unique", key)
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mk(tgt)}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		compareCollectionByID(t, b, tgt)
	}

	t.Run("merge-insert", func(t *testing.T) {
		merged(t, srcStd, tgtStd, func(tgt string) bson.D { return mergeStage(tgt) }) // defaults: merge + insert
	})
	t.Run("replace-insert", func(t *testing.T) {
		merged(t, srcStd, tgtStd, func(tgt string) bson.D { return mergeStage(tgt, bE("whenMatched", "replace")) })
	})
	t.Run("keepExisting-insert", func(t *testing.T) {
		merged(t, srcStd, tgtStd, func(tgt string) bson.D { return mergeStage(tgt, bE("whenMatched", "keepExisting")) })
	})
	t.Run("merge-discard", func(t *testing.T) {
		merged(t, srcStd, tgtStd, func(tgt string) bson.D { return mergeStage(tgt, bE("whenNotMatched", "discard")) })
	})
	t.Run("shorthand-string", func(t *testing.T) {
		merged(t, srcStd, tgtStd, func(tgt string) bson.D { return bD(bE("$merge", tgt)) }) // {$merge: "<coll>"}
	})
	t.Run("fail-insert-no-collision", func(t *testing.T) { // all source _ids absent from target → all inserted
		merged(t, []bson.Raw{doc(7, bE("a", int32(70)))}, tgtStd, func(tgt string) bson.D { return mergeStage(tgt, bE("whenMatched", "fail")) })
	})
	t.Run("merge-fail-all-match", func(t *testing.T) { // every source _id matches → whenNotMatched:fail is fine
		src := []bson.Raw{doc(1, bE("a", int32(10))), doc(2, bE("a", int32(11)))}
		merged(t, src, tgtStd, func(tgt string) bson.D { return mergeStage(tgt, bE("whenNotMatched", "fail")) })
	})
	t.Run("pipeline-default-new-non-id-on", func(t *testing.T) {
		src := []bson.Raw{
			doc(101, bE("k", int32(1)), bE("v", int32(10))),
			doc(102, bE("k", int32(2)), bE("v", int32(20))),
			doc(103, bE("k", int32(3)), bE("v", int32(30))),
		}
		tgt := []bson.Raw{
			doc(1, bE("k", int32(1)), bE("old", int32(100))),
			doc(2, bE("k", int32(2)), bE("old", int32(200))),
		}
		mergedIndexed(t, src, tgt, bD(bE("k", int32(1))), func(tgt string) bson.D {
			return mergeStage(tgt,
				bE("on", "k"),
				bE("whenMatched", bson.A{bD(bE("$set", bD(
					bE("fromNew", "$$new.v"),
					bE("fromTarget", "$old"),
				)))}),
			)
		})
	})
	t.Run("pipeline-explicit-let", func(t *testing.T) {
		src := []bson.Raw{doc(101, bE("k", int32(1)), bE("v", int32(7)), bE("scale", int32(3)))}
		tgt := []bson.Raw{doc(1, bE("k", int32(1)), bE("base", int32(11)))}
		mergedIndexed(t, src, tgt, bD(bE("k", int32(1))), func(tgt string) bson.D {
			return mergeStage(tgt,
				bE("on", "k"),
				bE("let", bD(bE("incoming", "$$ROOT"), bE("scale", "$scale"), bE("new", "$$ROOT"))),
				bE("whenMatched", bson.A{bD(bE("$set", bD(
					bE("total", bD(bE("$add", bson.A{"$base", "$$incoming.v", "$$new.v"}))),
					bE("scale", "$$scale"),
				)))}),
			)
		})
	})
	t.Run("merge-nested-compound-on", func(t *testing.T) {
		src := []bson.Raw{doc(1, bE("a", bD(bE("b", int32(5)))), bE("c", int32(9)), bE("seen", true))}
		tgt := []bson.Raw{doc(1, bE("a", bD(bE("b", int32(5)))), bE("c", int32(9)), bE("old", true))}
		mergedIndexed(t, src, tgt, bD(bE("a.b", int32(1)), bE("c", int32(1))), func(tgt string) bson.D {
			return mergeStage(tgt, bE("on", bson.A{"a.b", "c"}))
		})
	})
	// errCase runs a $merge (over an empty source) and compares only the error code — used for failures
	// whose partial target state is not contractually defined (write errors) or pure parse errors.
	errCase := func(t *testing.T, srcDocs, tgtDocs []bson.Raw, mk func(src, tgt string) bson.D) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		if len(srcDocs) > 0 {
			insertBoth(t, b, src, srcDocs)
		}
		if len(tgtDocs) > 0 {
			insertBoth(t, b, tgt, tgtDocs)
		}
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mk(src, tgt)}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	}
	t.Run("whenNotMatched-fail-unmatched", func(t *testing.T) { // a source _id absent from target → 13113
		errCase(t, srcStd, tgtStd, func(_, tgt string) bson.D { return mergeStage(tgt, bE("whenNotMatched", "fail")) })
	})
	t.Run("whenMatched-fail-collision", func(t *testing.T) { // a source _id already present → duplicate-key
		errCase(t, srcStd, tgtStd, func(_, tgt string) bson.D { return mergeStage(tgt, bE("whenMatched", "fail")) })
	})
	t.Run("non-id-on-missing-unique-index", func(t *testing.T) {
		errCase(t, []bson.Raw{doc(101, bE("k", int32(1)))}, []bson.Raw{doc(1, bE("k", int32(1)))}, func(_, tgt string) bson.D {
			return mergeStage(tgt, bE("on", "k"))
		})
	})
	t.Run("pipeline-explicit-let-omits-new", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(101, bE("k", int32(1)), bE("v", int32(7)))})
		insertBoth(t, b, tgt, []bson.Raw{doc(1, bE("k", int32(1)))})
		createUnique(t, tgt, "merge_on_unique", bD(bE("k", int32(1))))
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mergeStage(tgt,
			bE("on", "k"),
			bE("whenNotMatched", "discard"),
			bE("let", bD(bE("v", "$v"))),
			bE("whenMatched", bson.A{bD(bE("$set", bD(bE("bad", "$$new.v"))))}),
		)}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
	t.Run("merge-on-runtime-errors-use-fieldpath-set-order", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(101, bE("a", nil), bE("b", bson.A{int32(1)}))})
		createUnique(t, tgt, "merge_on_unique", bD(bE("b", int32(1)), bE("a", int32(1))))
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mergeStage(tgt, bE("on", bson.A{"b", "a"}))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
	t.Run("validation", func(t *testing.T) {
		tooDeepOn := "a"
		for i := 0; i < 200; i++ {
			tooDeepOn += ".a"
		}
		cases := []struct {
			name  string
			merge any // the $merge argument
		}{
			{"into-type", int32(5)},                                                                                                                                         // 51178
			{"into-empty-string", ""},                                                                                                                                       // 5786800
			{"into-coll-empty", bD(bE("into", bD(bE("coll", ""))))},                                                                                                         // 5786801
			{"into-missing", bD(bE("whenMatched", "merge"))},                                                                                                                // 40414
			{"on-type", bD(bE("into", "t"), bE("on", int32(5)))},                                                                                                            // 51186
			{"on-elem", bD(bE("into", "t"), bE("on", bson.A{int32(5)}))},                                                                                                    // 51134
			{"on-empty", bD(bE("into", "t"), bE("on", bson.A{}))},                                                                                                           // 51187
			{"on-dup", bD(bE("into", "t"), bE("on", bson.A{"x", "x"}))},                                                                                                     // 31465
			{"on-fieldpath-empty", bD(bE("into", "t"), bE("on", ""))},                                                                                                       // 40352
			{"on-fieldpath-end-dot", bD(bE("into", "t"), bE("on", "a."))},                                                                                                   // 40353
			{"on-fieldpath-too-deep", bD(bE("into", "t"), bE("on", tooDeepOn))},                                                                                             // Overflow
			{"on-fieldpath-allowed-dollar", bD(bE("into", "t"), bE("on", "$id"))},                                                                                           // 51183, not 16410
			{"whenMatched-type", bD(bE("into", "t"), bE("whenMatched", int32(5)))},                                                                                          // 51191
			{"whenMatched-enum", bD(bE("into", "t"), bE("whenMatched", "bogus"))},                                                                                           // BadValue
			{"whenMatched-pipeline-elem", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{int32(5)}))},                                                          // TypeMismatch before 51183
			{"whenMatched-pipeline-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD()}))},                                                             // 40323 before 51183
			{"whenMatched-pipeline-multi", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$set", bD()), bE("$project", bD()))}))},                       // 40323 before 51183
			{"whenMatched-pipeline-name", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$noSuchStage", bD()))}))},                                      // 40324 before 51183
			{"whenMatched-pipeline-lookup-lite", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$lookup", int32(5)))}))},                                // FailedToParse before 51183
			{"whenMatched-pipeline-lookup-collectionless", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$lookup", bD(bE("as", "x"))))}))},             // FailedToParse before 51183
			{"whenMatched-pipeline-lookup-empty-from", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$lookup", bD(bE("from", ""), bE("as", "x"))))}))}, // InvalidNamespace before 51183
			{"whenMatched-pipeline-lookup-from-object", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$lookup", bD(bE("from", bD(bE("db", "test"), bE("coll", "c"))), bE("as", "x"))))}))}, // FailedToParse before 51183
			{"whenMatched-pipeline-union-lite", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$unionWith", int32(5)))}))},                                                                  // FailedToParse before 51183
			{"whenMatched-pipeline-union-collectionless", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$unionWith", bD(bE("pipeline", bson.A{}))))}))},                                    // FailedToParse before 51183
			{"whenMatched-pipeline-facet-lite", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$facet", bD(bE("x", bson.A{bD(bE("$lookup", int32(5)))}))))}))},                              // nested lite parse before 51183
			{"whenMatched-pipeline-graphlookup-from", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$graphLookup", bD(bE("from", int32(5)))))}))},                                          // FailedToParse before 51183
			{"whenMatched-pipeline-graphlookup-empty-from", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$graphLookup", bD(bE("from", ""))))}))},                                          // InvalidNamespace before 51183
			{"whenMatched-pipeline-graphlookup-from-object", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$graphLookup", bD(bE("from", bD(bE("db", "test"), bE("coll", "c"))))))}))},      // FailedToParse before 51183
			{"whenMatched-pipeline-out-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$out", ""))}))},                                                                               // InvalidNamespace before 51183
			{"whenMatched-pipeline-out-object-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$out", bD(bE("db", "d"), bE("coll", ""))))}))},                                         // InvalidNamespace before 51183
			{"whenMatched-pipeline-merge-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", ""))}))},                                                                           // InvalidNamespace before 51183
			{"whenMatched-pipeline-merge-object-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", bD(bE("into", ""))))}))},                                                    // invalid nested merge target before 51183
			{"whenMatched-pipeline-merge-on-type", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", bD(bE("into", "valid_target"), bE("on", int32(5)))))}))},                         // nested merge IDL before 51183
			{"whenMatched-pipeline-merge-let-type", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", bD(bE("into", "valid_target"), bE("let", int32(5)))))}))},                       // nested merge IDL before 51183
			{"whenMatched-pipeline-merge-version-empty", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", bD(bE("into", "valid_target"), bE("targetCollectionVersion", bD()))))}))},  // nested merge IDL before 51183
			{"whenMatched-pipeline-merge-inner-pipeline", bD(bE("into", "t"), bE("on", "k"), bE("whenMatched", bson.A{bD(bE("$merge", bD(bE("into", "valid_target"), bE("whenMatched", bson.A{int32(5)}))))}))}, // nested lite parse before 51183
			{"whenMatched-pipeline-before-on", bD(bE("into", "t"), bE("on", ""), bE("whenMatched", bson.A{int32(5)}))},                                                                                          // TypeMismatch before 40352
			{"whenNotMatched-enum", bD(bE("into", "t"), bE("whenNotMatched", "bogus"))},                                                                                                                         // BadValue
			{"let-no-pipeline", bD(bE("into", "t"), bE("let", bD(bE("v", int32(1)))))},                                                                                                                          // 51199
			{"let-new-invalid", bD(bE("into", "t"), bE("whenMatched", bson.A{}), bE("let", bD(bE("new", "$x"))))},                                                                                               // 51273
			{"fail-discard-combo", bD(bE("into", "t"), bE("whenMatched", "fail"), bE("whenNotMatched", "discard"))},                                                                                             // 51189
			{"unknown-field", bD(bE("into", "t"), bE("bad", int32(1)))},                                                                                                                                         // 40415
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				errCase(t, nil, nil, func(_, _ string) bson.D { return bD(bE("$merge", c.merge)) })
			})
		}
	})
	t.Run("not-last", func(t *testing.T) { // $merge must be the final stage → 40601
		src := freshColl()
		defer dropColl(b, src)
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{bD(bE("$merge", "t")), bD(bE("$match", bD()))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

// --- $bucket differential. $bucket groups groupBy values into the half-open ranges defined by
// 'boundaries', emitting one document per non-empty bucket (sorted by _id = the bucket's lower bound,
// or 'default'). A value outside every bucket goes to 'default' if present, else the stage errors 7158303
// (it desugars to a $group over a $switch). A leading $sort {_id:1} fixes the input order so $push
// output is deterministic. groupBy values span inside / below / above the range plus null/missing (all
// of which fall outside the numeric branches). Covers the parse errors 40191-40202. ---

func genBucketDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "bvk") {
	case 0:
		// v missing → outside every numeric branch
	case 1:
		d = append(d, bE("v", nil)) // null → outside every numeric branch
	default:
		d = append(d, bE("v", int32(rapid.IntRange(-2, 11).Draw(t, "bv")))) // inside or outside [0,9]
	}
	d = append(d, bE("w", int32(rapid.IntRange(0, 9).Draw(t, "bw"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genBucketSpec(t *rapid.T) any {
	if rapid.IntRange(0, 5).Draw(t, "bkinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("$bucket", int32(5))), // not object → 40201
			bD(bE("$bucket", bD(bE("groupBy", "v"), bE("boundaries", bson.A{int32(0), int32(3)})))),                                     // groupBy not $-path → 40202
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", int32(5))))),                                                      // boundaries not array → 40200
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0)})))),                                              // <2 boundaries → 40192
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0), "a"})))),                                         // mixed type → 40193
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(3), int32(0)})))),                                    // unsorted → 40194
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0), int32(0)})))),                                    // duplicate → 40194
			bD(bE("$bucket", bD(bE("boundaries", bson.A{int32(0), int32(3)})))),                                                         // missing groupBy → 40198
			bD(bE("$bucket", bD(bE("groupBy", "$v")))),                                                                                  // missing boundaries → 40198
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0), int32(3), int32(6)}), bE("default", int32(1))))), // default in range → 40199
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0), int32(3)}), bE("output", int32(5))))),            // output not object → 40196
			bD(bE("$bucket", bD(bE("groupBy", "$v"), bE("boundaries", bson.A{int32(0), int32(3)}), bE("bad", int32(1))))),               // unknown option → 40197
		}).Draw(t, "bkbad")
	}
	inner := bD(bE("groupBy", "$v"))
	inner = append(inner, bE("boundaries", rapid.SampledFrom([]bson.A{
		{int32(0), int32(3), int32(6), int32(9)}, {int32(0), int32(5), int32(10)}, {int32(0), int32(10)},
	}).Draw(t, "bkb")))
	switch rapid.IntRange(0, 3).Draw(t, "bkdef") {
	case 1:
		inner = append(inner, bE("default", int32(-1))) // below the range
	case 2:
		inner = append(inner, bE("default", int32(100))) // above the range
	case 3:
		inner = append(inner, bE("default", "other")) // different type (always a valid default)
		// case 0: no default → a value outside the range errors 40066 on both backends
	}
	switch rapid.IntRange(0, 3).Draw(t, "bkout") {
	case 1:
		inner = append(inner, bE("output", bD(bE("total", bD(bE("$sum", "$w"))))))
	case 2:
		inner = append(inner, bE("output", bD(bE("total", bD(bE("$sum", "$w"))), bE("vals", bD(bE("$push", "$v"))))))
	case 3:
		inner = append(inner, bE("output", bD(bE("avg", bD(bE("$avg", "$w"))))))
		// case 0: no output → a default count field
	}
	return bD(bE("$bucket", inner))
}

// TestDiffBucketRapid: a random $bucket over a corpus must agree with the oracle on the per-bucket
// output (and the no-default-out-of-range 40066) and on the parse-error codes.
func TestDiffBucketRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genBucketDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", int32(1))))), genBucketSpec(t)}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $bucketAuto differential. $bucketAuto sorts by groupBy and splits into ~even buckets, emitting
// {_id: {min, max}, …output} per bucket in ascending order. groupBy values tie / null / are missing (a
// tie never splits a bucket — equal values are absorbed together, so bucket membership is fixed by the
// key); the output accumulators are order-INDEPENDENT ($sum/$avg/$min/$max/count), so the result is
// deterministic even though the doc order within a tied key is not. ($push/$first/$last would need
// distinct keys.) Covers the parse errors 40239-40246 plus granularity parse errors 40257/40261. ---

func genBucketAutoDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "bavk") {
	case 0:
		// v missing → grouped as null
	case 1:
		d = append(d, bE("v", nil)) // null
	default:
		d = append(d, bE("v", int32(rapid.IntRange(0, 6).Draw(t, "bav")))) // small range → ties
	}
	d = append(d, bE("w", int32(rapid.IntRange(0, 9).Draw(t, "baw"))))
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genBucketAutoSpec(t *rapid.T) any {
	if rapid.IntRange(0, 5).Draw(t, "bainvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("$bucketAuto", int32(5))),                                                                 // not object → 40240
			bD(bE("$bucketAuto", bD(bE("groupBy", "v"), bE("buckets", int32(2))))),                          // groupBy not $-path → 40239
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", "x")))),                              // buckets not numeric → 40241
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", 2.5)))),                              // buckets not integral → 40242
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(0))))),                         // buckets not >0 → 40243
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(-1))))),                        // buckets negative → 40243
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("output", int32(5))))), // output not object → 40244
			bD(bE("$bucketAuto", bD(bE("buckets", int32(2))))),                                              // missing groupBy → 40246
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v")))),                                                  // missing buckets → 40246
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("bad", int32(1))))),    // unknown option → 40245
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("granularity", int32(1))))),
			bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("granularity", "BAD")))),
		}).Draw(t, "babad")
	}
	inner := bD(bE("groupBy", "$v"), bE("buckets", int32(rapid.IntRange(1, 4).Draw(t, "babuckets"))))
	switch rapid.IntRange(0, 3).Draw(t, "baout") {
	case 1:
		inner = append(inner, bE("output", bD(bE("total", bD(bE("$sum", "$w"))))))
	case 2:
		inner = append(inner, bE("output", bD(bE("mn", bD(bE("$min", "$w"))), bE("mx", bD(bE("$max", "$w"))))))
	case 3:
		inner = append(inner, bE("output", bD(bE("avg", bD(bE("$avg", "$w"))))))
		// case 0: no output → a default count field
	}
	return bD(bE("$bucketAuto", inner))
}

// TestDiffBucketAutoRapid: a random $bucketAuto over a corpus must agree with the oracle on the
// computed buckets ({_id:{min,max}} and the order-independent accumulators) and the parse-error codes.
func TestDiffBucketAutoRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 9).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genBucketAutoDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{genBucketAutoSpec(t)}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func bucketAutoRaw(id int, v any) bson.Raw {
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("v", v), bE("w", int32(id+1))))
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func bucketAutoMissingRaw(id int) bson.Raw {
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("w", int32(id+1))))
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func bucketAutoDocs(vals ...any) []bson.Raw {
	docs := make([]bson.Raw, len(vals))
	for i, v := range vals {
		docs[i] = bucketAutoRaw(i, v)
	}
	return docs
}

func bucketAutoGranularitySpec(buckets int32, granularity string) bson.D {
	return bD(bE("$bucketAuto", bD(
		bE("groupBy", "$v"),
		bE("buckets", buckets),
		bE("granularity", granularity),
	)))
}

func compareBucketAutoGranularity(t failer, b *backends, coll string, docs []bson.Raw, stage bson.D) {
	t.Helper()
	clearColl(t, b, coll)
	if len(docs) > 0 {
		insertBoth(t, b, coll, docs)
	}
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{stage}), bE("cursor", bD()))
	compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
}

// TestDiffBucketAutoGranularityFocused pins MongoDB's granularity-specific boundary adjustments: rounded
// maxima, first-min roundDown, absorption under a rounded boundary, zero handling, infinity, data errors,
// and every registered preferred-number / power-of-two rounder name.
func TestDiffBucketAutoGranularityFocused(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	type bucketAutoGranularityCase struct {
		name  string
		docs  []bson.Raw
		stage bson.D
	}
	cases := []bucketAutoGranularityCase{
		{
			name:  "round max",
			docs:  bucketAutoDocs(int32(24), int32(15), int32(30), int32(50), int32(0)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "round first min",
			docs:  bucketAutoDocs(int32(24), int32(15), int32(30), int32(50), int32(1)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "absorb rounded range",
			docs:  bucketAutoDocs(int32(0), int32(5), int32(10), int32(15), int32(30)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "all zero",
			docs:  bucketAutoDocs(int32(0), int32(0), int32(0), int32(0)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "infinity",
			docs:  bucketAutoDocs(int32(1), math.Inf(1), math.Inf(1), math.Inf(1)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "powers of two",
			docs:  bucketAutoDocs(0.1, 0.2, 0.3, 1.5, 3.6),
			stage: bucketAutoGranularitySpec(2, "POWERSOF2"),
		},
		{
			name: "decimal preferred",
			docs: bucketAutoDocs(
				bsonDecimal("1"), bsonDecimal("15"), bsonDecimal("24"), bsonDecimal("30"), bsonDecimal("50"),
			),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "decimal powers of two",
			docs:  bucketAutoDocs(bsonDecimal("0.12"), bsonDecimal("0.13")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "decimal powers exact",
			docs:  bucketAutoDocs(bsonDecimal("0.125")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "decimal powers just below",
			docs:  bucketAutoDocs(bsonDecimal("0.1249999999999999999999999999999999")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "decimal powers just above",
			docs:  bucketAutoDocs(bsonDecimal("0.2500000000000000000000000000000001")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "decimal powers near one",
			docs:  bucketAutoDocs(bsonDecimal("1.0000000000000001")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "decimal powers above double range",
			docs:  bucketAutoDocs(bsonDecimal("1E+6144")),
			stage: bucketAutoGranularitySpec(1, "POWERSOF2"),
		},
		{
			name:  "NaN error",
			docs:  bucketAutoDocs(int32(0), math.NaN(), int32(1), int32(1)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "non-numeric error",
			docs:  bucketAutoDocs(int32(0), "test", int32(1), int32(1)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "negative error",
			docs:  bucketAutoDocs(int32(0), int32(-1), int32(1), int32(2)),
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "missing error",
			docs:  []bson.Raw{bucketAutoRaw(0, int32(0)), bucketAutoMissingRaw(1), bucketAutoRaw(2, int32(1))},
			stage: bucketAutoGranularitySpec(2, "R5"),
		},
		{
			name:  "granularity type error",
			stage: bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("granularity", int32(1))))),
		},
		{
			name:  "granularity name error",
			stage: bD(bE("$bucketAuto", bD(bE("groupBy", "$v"), bE("buckets", int32(2)), bE("granularity", "BAD")))),
		},
	}

	for _, granularity := range []string{"R5", "R10", "R20", "R40", "R80", "1-2-5", "E6", "E12", "E24", "E48", "E96", "E192", "POWERSOF2"} {
		cases = append(cases, bucketAutoGranularityCase{
			name:  "registered " + granularity,
			docs:  bucketAutoDocs(int32(1), int32(2), int32(3), int32(4), int32(5), int32(9)),
			stage: bucketAutoGranularitySpec(3, granularity),
		})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compareBucketAutoGranularity(t, b, coll, tc.docs, tc.stage)
		})
	}
}

func genBucketAutoGranularityDoc(t *rapid.T, id int) bson.Raw {
	base := rapid.IntRange(0, 12).Draw(t, "bagv")
	switch rapid.IntRange(0, 2).Draw(t, "bagtype") {
	case 0:
		return bucketAutoRaw(id, int32(base))
	case 1:
		return bucketAutoRaw(id, int64(base))
	default:
		frac := 0.25 * float64(rapid.IntRange(0, 3).Draw(t, "bagfrac"))
		return bucketAutoRaw(id, float64(base)+frac)
	}
}

// TestDiffBucketAutoGranularityRapid exercises finite non-negative numeric keys against every registered
// granularity. The separate focused test covers the non-numeric / NaN / negative error paths.
func TestDiffBucketAutoGranularityRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	granularities := []string{"R5", "R10", "R20", "R40", "R80", "1-2-5", "E6", "E12", "E24", "E48", "E96", "E192", "POWERSOF2"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 9).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genBucketAutoGranularityDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		stage := bucketAutoGranularitySpec(
			int32(rapid.IntRange(1, 4).Draw(t, "bagbuckets")),
			rapid.SampledFrom(granularities).Draw(t, "bagran"),
		)
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{stage}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $unwind differential ---

// genScalarArray draws a 0–4 element array of curated scalars (genGroupScalar — no MinKey/MaxKey).
func genScalarArray(t *rapid.T) value.Array {
	n := rapid.IntRange(0, 4).Draw(t, "alen")
	a := make(value.Array, n)
	for i := range a {
		a[i] = genGroupScalar(t)
	}
	return a
}

// genUnwindDoc builds an $unwind corpus document {_id, arr, x}: arr is missing, null, an empty array,
// a non-empty scalar array, or a non-array scalar — spanning every $unwind branch (emit-per-element,
// passthrough, drop/preserve).
func genUnwindDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 5).Draw(t, "arrkind") {
	case 1:
		d.Set("arr", value.Null{})
	case 2:
		d.Set("arr", value.Array{})
	case 3, 4:
		d.Set("arr", genScalarArray(t))
	case 5:
		d.Set("arr", genGroupScalar(t))
		// case 0: arr missing
	}
	d.Set("x", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "ux"))))
	return mustRawDoc(d)
}

// genUnwindSpec builds a $unwind spec: a "$arr" string, or an object with preserveNullAndEmptyArrays
// and/or includeArrayIndex. Occasionally it emits an invalid spec to pin the codes (non-string/object
// 15981, missing-$ 28818, empty 28812, bad path type 28808, bad preserve type 28809, bad index type
// 28810, $-prefixed index 28822, unknown option 28811).
func genUnwindSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "uinvalid") == 0 {
		return rapid.SampledFrom([]any{
			int32(5),                 // 15981
			"arr",                    // 28818
			"",                       // 28812
			bD(bE("path", int32(1))), // 28808
			bD(bE("path", "$arr"), bE("preserveNullAndEmptyArrays", int32(1))), // 28809
			bD(bE("path", "$arr"), bE("includeArrayIndex", int32(1))),          // 28810
			bD(bE("path", "$arr"), bE("includeArrayIndex", "$i")),              // 28822
			bD(bE("path", "$arr"), bE("nope", int32(1))),                       // 28811
		}).Draw(t, "ubad")
	}
	if !rapid.Bool().Draw(t, "objform") {
		return "$arr"
	}
	spec := bson.D{bE("path", "$arr")}
	if rapid.Bool().Draw(t, "setpreserve") {
		spec = append(spec, bE("preserveNullAndEmptyArrays", rapid.Bool().Draw(t, "pv")))
	}
	if rapid.Bool().Draw(t, "setindex") {
		spec = append(spec, bE("includeArrayIndex", "idx"))
	}
	return spec
}

// TestDiffUnwindRapid: a random $unwind over a random corpus must produce the same flattened stream on
// moncko and the oracle (value-exact, field-order-insensitive; $unwind preserves stream and
// array-element order, so a leading $sort by _id makes the zip deterministic), and an invalid spec
// must fail with the same parse-error code.
func TestDiffUnwindRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genUnwindDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$unwind", genUnwindSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $replaceRoot / $replaceWith differential ---

// genReplaceRootDoc builds a corpus document {_id, sub, a, b} where sub is a document, a non-document
// scalar, or missing — so a "$sub" newRoot exercises both the success path (sub is an object) and the
// 40228 error path (sub is not an object).
func genReplaceRootDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "subkind") {
	case 1, 3:
		sd := value.NewDocument()
		sd.Set("p", genGroupScalar(t))
		sd.Set("q", genGroupScalar(t))
		d.Set("sub", sd)
	case 2:
		d.Set("sub", genGroupScalar(t))
		// case 0: sub missing
	}
	d.Set("a", genGroupScalar(t))
	d.Set("b", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "rrb"))))
	return mustRawDoc(d)
}

// genReplaceRootStage builds a $replaceRoot/$replaceWith stage. newRoot is "$sub" (a field path that
// may or may not be an object) or an object-literal expression (always an object). For $replaceRoot it
// occasionally produces a malformed spec to pin the codes (non-object spec 40229, missing newRoot
// 40414, unknown field 40415, a constant non-object newRoot 40228 at eval).
func genReplaceRootStage(t *rapid.T) bson.D {
	var newRoot any
	if rapid.Bool().Draw(t, "nrpath") {
		newRoot = "$sub"
	} else {
		newRoot = bD(bE("x", genExpr(t, 2, nil)), bE("y", genExpr(t, 1, nil)))
	}
	if rapid.Bool().Draw(t, "rwith") {
		return bD(bE("$replaceWith", newRoot))
	}
	switch rapid.IntRange(0, 6).Draw(t, "rrshape") {
	case 0:
		return bD(bE("$replaceRoot", int32(5))) // 40229 non-object spec
	case 1:
		return bD(bE("$replaceRoot", bD())) // 40414 missing newRoot
	case 2:
		return bD(bE("$replaceRoot", bD(bE("newRoot", newRoot), bE("extra", int32(1))))) // 40415 unknown field
	case 3:
		return bD(bE("$replaceRoot", bD(bE("newRoot", int32(7))))) // 40228 constant non-object newRoot
	default:
		return bD(bE("$replaceRoot", bD(bE("newRoot", newRoot))))
	}
}

// TestDiffReplaceRootRapid: a random $replaceRoot/$replaceWith over a random corpus must produce the
// same replaced-root stream (value-exact, field-order-insensitive; the 1:1 transform preserves the
// _id-sorted input order), and an invalid spec or a non-object newRoot must fail with the same code.
func TestDiffReplaceRootRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReplaceRootDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			genReplaceRootStage(t),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}
