//go:build conformance

package conformance

import (
	"bytes"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- rapid update generator: the U.1a operator surface ($set/$unset/$min/$max/$rename) and the
// replacement form, over the corpus fields (a divergence is a real bug, never an unimplemented stub). ---

var updateFields = []string{"a", "b", "c"}

func genUpdatePath(t *rapid.T) string {
	return rapid.SampledFrom([]string{"a", "b", "c", "a.x", "b.y", "c.d"}).Draw(t, "upath")
}

func genUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 7).Draw(t, "uop") {
	case 0: // replacement document — no operators, no _id, so the original _id is preserved.
		d := bD()
		for _, f := range updateFields {
			if rapid.Bool().Draw(t, "rep_"+f) {
				d = append(d, bE(f, genConst(t)))
			}
		}
		return d
	case 1:
		return bD(bE("$set", bD(bE(genUpdatePath(t), genConst(t)))))
	case 2:
		return bD(bE("$min", bD(bE(genUpdatePath(t), genConst(t)))))
	case 3:
		return bD(bE("$max", bD(bE(genUpdatePath(t), genConst(t)))))
	case 4:
		return bD(bE("$unset", bD(bE(genUpdatePath(t), ""))))
	case 5:
		src := rapid.SampledFrom(updateFields).Draw(t, "rsrc")
		dst := rapid.SampledFrom([]string{"a", "b", "c", "d"}).Draw(t, "rdst")
		return bD(bE("$rename", bD(bE(src, dst))))
	case 6: // multi-operator: $set + $setOnInsert on distinct fields ($setOnInsert applies only on upsert-insert).
		pair := rapid.SampledFrom([][2]string{{"a", "b"}, {"b", "c"}, {"a", "c"}, {"c", "a"}, {"b", "a"}}).Draw(t, "soipair")
		return bD(bE("$set", bD(bE(pair[0], genConst(t)))), bE("$setOnInsert", bD(bE(pair[1], genConst(t)))))
	default: // conflicting operators on the same/prefix path → ConflictingUpdateOperators (40), no state change.
		switch rapid.IntRange(0, 2).Draw(t, "conflict") {
		case 0:
			return bD(bE("$set", bD(bE("a", genConst(t)))), bE("$inc", bD(bE("a", int32(1))))) // same path, two operators
		case 1:
			return bD(bE("$set", bD(bE("a", genConst(t)), bE("a.b", genConst(t))))) // a is a prefix of a.b, one operator
		default:
			return bD(bE("$set", bD(bE("a", genConst(t)))), bE("$unset", bD(bE("a", "")))) // same path across operators
		}
	}
}

// appendSeedEquality adds one extra equality to an _id-pinned upsert filter that an upsert insert must seed
// into the new document — a {field:{$eq:v}} unwrap, a dotted path, or an equality under $and (MongoDB 8.0
// seeds every query equality by full path). The fields (sa/sp.sq/sand) are dedicated so the update never
// overwrites them, making a missing seed observable in the inserted document.
func appendSeedEquality(t *rapid.T, filter bson.D) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "seedkind") {
	case 0:
		return append(filter, bE("sa", bD(bE("$eq", genConst(t)))))
	case 1:
		return append(filter, bE("sp.sq", genConst(t)))
	default:
		return append(filter, bE("$and", bson.A{bD(bE("sand", genConst(t)))}))
	}
}

// TestDiffUpdateRapid: random updates (operator or replacement) over random corpora must agree on
// moncko and the oracle — the result counts, the command/write-error code, and the resulting
// collection. Reuses genFilter for the query; upsert (deterministic _id) is exercised separately.
func TestDiffUpdateRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		u := genUpdate(t)
		var filter bson.D
		var multi, upsert bool
		if rapid.IntRange(0, 3).Draw(t, "upsert") == 0 {
			upsert = true
			if rapid.Bool().Draw(t, "upseed") {
				// Upsert-INSERT (a high _id never in the 0..n-1 corpus) whose filter carries an extra
				// equality the seed must include: a {field:{$eq:v}}, a dotted path, or an equality under
				// $and. mongod seeds every query equality by path; the fields are dedicated so the update
				// (which uses a/b/c/d) never overwrites them.
				filter = bD(bE("_id", int32(1000+rapid.IntRange(0, 12).Draw(t, "upidh"))))
				filter = appendSeedEquality(t, filter)
			} else {
				// _id-pinned filter so an inserted document has a deterministic _id (a general filter would
				// make mongo synthesize a random ObjectID — non-differentiable). upid may or may not match
				// the corpus (_id 0..n-1), exercising both upsert-update and upsert-insert.
				filter = bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid")))
			}
		} else {
			filter = genFilter(t, 3)
			multi = rapid.Bool().Draw(t, "multi")
		}
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, upsert)
	})
}

// --- pipeline-style update generator (U: the array form of `u`). The allowed transformation stages
// over the corpus fields, plus the occasional disallowed/unknown stage (InvalidOptions / UnknownStage
// error parity). Stage contents stay well-formed (genExpr is total), so the only errors are the
// deliberate not-allowed/unknown ones; _id is left to the dedicated immutability test below. ---

func genUpdatePipelineStage(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 8).Draw(t, "pstage") {
	case 0, 1: // $set / $addFields: 1-2 computed fields
		name := rapid.SampledFrom([]string{"$set", "$addFields"}).Draw(t, "psetname")
		body := bD()
		for range rapid.IntRange(1, 2).Draw(t, "pnset") {
			body = append(body, bE(rapid.SampledFrom([]string{"a", "b", "c", "a.x", "b.y", "d"}).Draw(t, "psetf"), genExpr(t, 2, nil)))
		}
		return bD(bE(name, body))
	case 2: // $unset (string or array form)
		if rapid.Bool().Draw(t, "punsetarr") {
			arr := bson.A(rapid.SliceOfN(rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).AsAny(), 1, 2).Draw(t, "punsetn"))
			return bD(bE("$unset", arr))
		}
		return bD(bE("$unset", rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).Draw(t, "punsetf1")))
	case 3: // $project: pure inclusion (+ optional _id:0) or pure exclusion — never mixed
		fields := rapid.SampledFrom([][]string{{"a"}, {"a", "b"}, {"b", "c"}, {"a", "c"}}).Draw(t, "pprojfs")
		body := bD()
		if rapid.Bool().Draw(t, "pprojinc") {
			for _, f := range fields {
				body = append(body, bE(f, 1))
			}
			if rapid.Bool().Draw(t, "pprojid0") {
				body = append(body, bE("_id", 0))
			}
		} else {
			for _, f := range fields {
				body = append(body, bE(f, 0))
			}
		}
		return bD(bE("$project", body))
	case 4, 5: // $replaceWith / $replaceRoot with a document-valued newRoot ($$ROOT or an object literal)
		var newRoot any
		if rapid.Bool().Draw(t, "preplroot") {
			newRoot = "$$ROOT"
		} else {
			doc := bD()
			for _, f := range []string{"a", "k", "n"} {
				if rapid.Bool().Draw(t, "preplhas_"+f) {
					doc = append(doc, bE(f, genExpr(t, 1, nil)))
				}
			}
			newRoot = doc
		}
		if rapid.Bool().Draw(t, "preplwith") {
			return bD(bE("$replaceWith", newRoot))
		}
		return bD(bE("$replaceRoot", bD(bE("newRoot", newRoot))))
	case 6: // a known-but-disallowed stage → InvalidOptions writeError (well-formed content)
		return rapid.SampledFrom([]bson.D{
			bD(bE("$match", bD(bE("a", 1)))),
			bD(bE("$sort", bD(bE("a", 1)))),
			bD(bE("$limit", 1)),
			bD(bE("$skip", 1)),
			bD(bE("$group", bD(bE("_id", "$a")))),
			bD(bE("$count", "cnt")),
			bD(bE("$unwind", "$a")),
		}).Draw(t, "pdisallowed")
	default: // an unrecognized stage → UnknownStage command error
		return bD(bE("$nosuchstage", 1))
	}
}

// genUpdatePipeline draws a pipeline-style update: 1-3 stages as the array form of `u`.
func genUpdatePipeline(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return genUpdatePipelineStage(t)
	}), 1, 3).Draw(t, "pn"))
}

// TestDiffUpdatePipelineRapid: random pipeline-style updates over random corpora must agree with the
// oracle on result counts, the write-error code (the not-allowed/unknown stages), and the resulting
// collection. Mirrors TestDiffUpdateRapid's filter/multi/upsert structure (an _id-pinned upsert keeps
// an inserted document's _id deterministic).
//
// The corpus is the DISTINCT-key genReshapeDoc, not genExprDoc: a pipeline update is a reshape, and a
// reshape over a document with duplicate field names is MongoDB-undefined behaviour (see genReshapeValue;
// duplicate field names are unsupported, and the server's result there depends on its internal mutablebson
// modification path rather than the document semantics — two pipelines with identical output documents can
// produce different stored results). The reshape differential already stays clear of that corner; this one
// follows suit so it tests the contractual update semantics, not the undefined dup-key behaviour.
func TestDiffUpdatePipelineRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		u := genUpdatePipeline(t)
		var filter bson.D
		var multi, upsert bool
		if rapid.IntRange(0, 3).Draw(t, "upsert") == 0 {
			filter = bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid")))
			upsert = true
		} else {
			filter = genFilter(t, 3)
			multi = rapid.Bool().Draw(t, "multi")
		}
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, upsert)
	})
}

// TestDiffUpdatePipelineIdImmutable pins the _id rules of a pipeline-style update (MongoDB 8.0):
// the original _id is kept when the output omits it, restated _id (same value) is a
// noop, and an output that alters _id is rejected with ImmutableField. A single-document, _id-pinned
// filter keeps it deterministic (no multi-update ordering). Each case asserts full outcome + error-code
// parity against the oracle.
func TestDiffUpdatePipelineIdImmutable(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(7))
		d.Set("b", value.Str("s"))
		raw, _ := d.ToRaw()
		return raw
	}()
	cases := map[string]bson.A{
		"keep_id_replaceWith": {bD(bE("$replaceWith", bD(bE("x", int32(1)))))},
		"keep_id_projectId0":  {bD(bE("$project", bD(bE("a", 1), bE("_id", 0))))},
		"noop_set_id_self":    {bD(bE("$set", bD(bE("_id", "$_id"))))},
		"alter_id_set":        {bD(bE("$set", bD(bE("_id", int32(999)))))},
		"alter_id_replace":    {bD(bE("$replaceWith", bD(bE("_id", int32(5)), bE("a", int32(7)))))},
		"set_id_same_value":   {bD(bE("$set", bD(bE("_id", int32(0)))))},
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			seedUpdateCompareIn(t, b, coll, []bson.Raw{doc}, bD(bE("_id", int32(0))), u, false, false)
		})
	}
}

// TestDiffUpdatePipelineBadStage pins the error channel + code for a pipeline update with a stage that
// is not allowed within an update (known-but-disallowed → InvalidOptions) or unrecognized
// (→ UnknownStage). The channel (top-level command error vs per-statement writeError) must match the
// oracle.
func TestDiffUpdatePipelineBadStage(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(7))
		raw, _ := d.ToRaw()
		return raw
	}()
	cases := map[string]bson.A{
		"disallowed_match":      {bD(bE("$match", bD(bE("a", 1))))},
		"disallowed_group":      {bD(bE("$group", bD(bE("_id", "$a"))))},
		"disallowed_after_set":  {bD(bE("$set", bD(bE("a", 1)))), bD(bE("$sort", bD(bE("a", 1))))},
		"unknown_stage":         {bD(bE("$nosuchstage", 1))},
		"unknown_after_set":     {bD(bE("$set", bD(bE("a", 1)))), bD(bE("$nosuchstage", 1))},
		"unknown_before_match":  {bD(bE("$nosuchstage", 1)), bD(bE("$match", bD(bE("a", 1))))},
		"disallowed_before_unk": {bD(bE("$match", bD(bE("a", 1)))), bD(bE("$nosuchstage", 1))},
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			seedUpdateCompareIn(t, b, coll, []bson.Raw{doc}, bD(bE("_id", int32(0))), u, false, false)
		})
	}
}

// TestDiffUpdatePipelineDupField pins the oplog-diff duplicate-field rejection (7693400,
// MongoDB 8.0, the SERVER-76934 fix): a pipeline
// update whose output document carries a duplicate field name at one level cannot be expressed as a v2
// delta and is rejected. The corpus stays distinct-key (duplicate field names in the INPUT are
// MongoDB-undefined — see TestDiffUpdatePipelineRapid); the duplicate is introduced only in the OUTPUT,
// via a $literal object (a bare object literal cannot carry duplicate keys), which is the well-defined
// case mongod's own pipeline-executor tests cover. Each case asserts error-code parity against the
// oracle. dupK is a duplicate-key object built field-by-field (bson.D keeps both entries).
func TestDiffUpdatePipelineDupField(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	pad := "largeValueString" // padding so the sub-document is large enough that mongod keeps the recursed sub-diff
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		k := value.NewDocument()
		k.Set("c", value.Int32(1))
		k.Set("paddingField", value.Str(pad))
		d.Set("k", k)
		raw, _ := d.ToRaw()
		return raw
	}()
	dupK := bD(bE("c", int32(4)), bE("c", int32(5)), bE("paddingField", pad)) // {c:4, c:5, padding}
	cases := map[string]bson.A{
		"set_subdoc_dup":       {bD(bE("$set", bD(bE("k", bD(bE("$literal", dupK))))))},
		"replaceWith_subdoc":   {bD(bE("$replaceWith", bD(bE("$literal", bD(bE("_id", int32(0)), bE("k", dupK))))))},
		"replaceWith_toplevel": {bD(bE("$replaceWith", bD(bE("$literal", bD(bE("_id", int32(0)), bE("d", int32(4)), bE("d", int32(5)))))))},
		"set_subdoc_dup_small": {bD(bE("$set", bD(bE("k", bD(bE("$literal", bD(bE("c", int32(4)), bE("c", int32(5)))))))))},
	}
	for name, u := range cases {
		t.Run(name, func(t *testing.T) {
			seedUpdateCompareIn(t, b, coll, []bson.Raw{doc}, bD(bE("_id", int32(0))), u, false, false)
		})
	}
}

// TestDiffUpdatePipelineDuplicateInput pins pipeline updates over a stored document that already has
// duplicate field names. The pinned mongo source path is PipelineExecutor::applyUpdate: compute the
// transformed document, apply it as an ObjectReplaceExecutor replacement, then compute the v2 diff from
// originalDoc to transformedDoc. No modifier-tree update path is involved for pipeline updates.
func TestDiffUpdatePipelineDuplicateInput(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rawDoc := func(d *value.Document) bson.Raw {
		t.Helper()
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatalf("encode test doc: %v", err)
		}
		return raw
	}
	emptyDoc := func() *value.Document { return value.NewDocument() }
	nestedTailDup := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("y", emptyDoc())
		bdoc.Append("x", emptyDoc())
		bdoc.Append("x", emptyDoc())
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	nestedTailDupAfterNestedSet := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("y", value.Int32(0))
		bdoc.Append("x", emptyDoc())
		bdoc.Append("x", emptyDoc())
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	nestedDupBeforeSurvivor := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", emptyDoc())
		bdoc.Append("x", emptyDoc())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	nestedDupBeforeSurvivorAfterUnset := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", emptyDoc())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	topDupBeforeSurvivor := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}
	topDupBeforeSurvivorAfterUnset := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}
	topTailDup := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("z", value.Int32(1))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(2))
		return rawDoc(d)
	}
	topTwoDupGroups := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(2))
		d.Set("b", value.Int32(1))
		d.Append("b", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}
	topTwoDupGroupsAfterUnset := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("b", value.Int32(1))
		d.Append("b", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}
	topDupParents := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		b1 := value.NewDocument()
		b1.Set("x", value.Int32(1))
		b1.Set("keep", value.Int32(1))
		d.Set("b", b1)
		b2 := value.NewDocument()
		b2.Set("x", value.Int32(2))
		b2.Set("keep", value.Int32(2))
		d.Append("b", b2)
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}
	nestedDupMaterializedRoot := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", emptyDoc())
		bdoc.Append("x", emptyDoc())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	nestedDupMaterializedRootAfterUnset := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	arrayTailDup := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		el := value.NewDocument()
		el.Set("x", emptyDoc())
		el.Append("x", emptyDoc())
		d.Set("arr", value.Array{el})
		return rawDoc(d)
	}
	arrayTailDupAfterUnset := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		el := value.NewDocument()
		el.Set("x", emptyDoc())
		d.Set("arr", value.Array{el})
		return rawDoc(d)
	}
	assertOutcome := func(label, backend string, got, want updateOutcome) {
		t.Helper()
		if got.failed != want.failed || got.cmdErr != want.cmdErr || got.n != want.n || got.nMod != want.nMod || got.upserted != want.upserted || !slices.Equal(got.errIndexes, want.errIndexes) || !slices.Equal(got.errCodes, want.errCodes) {
			t.Errorf("%s %s update outcome = %+v, want %+v", label, backend, got, want)
		}
	}
	assertDocs := func(label, backend string, got findResult, want []bson.Raw) {
		t.Helper()
		if got.failed {
			t.Errorf("%s %s find failed with code %d", label, backend, got.code)
			return
		}
		if len(got.docs) != len(want) {
			t.Errorf("%s %s result length = %d, want %d", label, backend, len(got.docs), len(want))
			return
		}
		for i := range want {
			if !bytes.Equal(want[i], got.docs[i]) {
				t.Errorf("%s %s doc %d differs from expected:\n got:  %s\n want: %s", label, backend, i, got.docs[i].String(), want[i].String())
			}
		}
	}
	const dupFieldCode int32 = 7693400
	type duplicateInputCase struct {
		name     string
		doc      bson.Raw
		u        bson.A
		want     updateOutcome
		wantDocs []bson.Raw
	}
	cases := []duplicateInputCase{
		{
			name:     "nested_set_preserves_tail_duplicates",
			doc:      nestedTailDup(),
			u:        bson.A{bD(bE("$set", bD(bE("b", bD(bE("y", int32(0)))))))},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{nestedTailDupAfterNestedSet()},
		},
		{
			name:     "literal_replace_rejects_tail_duplicate_deletes",
			doc:      nestedTailDup(),
			u:        bson.A{bD(bE("$set", bD(bE("b", bD(bE("$literal", bD(bE("y", int32(0)))))))))},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{nestedTailDup()},
		},
		{
			name:     "dotted_set_then_unset_rejects_tail_duplicate_deletes",
			doc:      nestedTailDup(),
			u:        bson.A{bD(bE("$set", bD(bE("b.y", int32(0))))), bD(bE("$unset", "b.x"))},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{nestedTailDup()},
		},
		{
			name:     "nested_duplicate_deletes_before_survivor_are_deduped",
			doc:      nestedDupBeforeSurvivor(),
			u:        bson.A{bD(bE("$unset", "b.x"))},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{nestedDupBeforeSurvivorAfterUnset()},
		},
		{
			name:     "top_level_set_rejects_duplicate_updates",
			doc:      topDupBeforeSurvivor(),
			u:        bson.A{bD(bE("$set", bD(bE("a", int32(3)))))},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{topDupBeforeSurvivor()},
		},
		{
			name:     "top_level_duplicate_deletes_before_survivor_are_deduped",
			doc:      topDupBeforeSurvivor(),
			u:        bson.A{bD(bE("$unset", "a"))},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{topDupBeforeSurvivorAfterUnset()},
		},
		{
			name: "project_then_unset_rejects_duplicate_field_diff",
			doc:  topDupBeforeSurvivor(),
			u: bson.A{
				bD(bE("$project", bD(bE("a", int32(1)), bE("z", int32(1))))),
				bD(bE("$unset", "a")),
			},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{topDupBeforeSurvivor()},
		},
		{
			name:     "top_level_tail_duplicate_deletes_reject",
			doc:      topTailDup(),
			u:        bson.A{bD(bE("$unset", "a"))},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{topTailDup()},
		},
		{
			name:     "top_level_unset_counts_duplicate_occurrences_before_later_path",
			doc:      topTwoDupGroups(),
			u:        bson.A{bD(bE("$unset", bson.A{"a", "b"}))},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{topTwoDupGroupsAfterUnset()},
		},
		{
			name:     "duplicate_parent_child_unset_rejects_duplicate_parent_updates",
			doc:      topDupParents(),
			u:        bson.A{bD(bE("$unset", bson.A{"b.x", "z"}))},
			want:     updateOutcome{errIndexes: []int32{0}, errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{topDupParents()},
		},
		{
			name: "materialized_root_child_unset_removes_all_nested_duplicates",
			doc:  nestedDupMaterializedRoot(),
			u: bson.A{
				bD(bE("$set", bD(bE("a", int32(1))))),
				bD(bE("$unset", "b.x")),
			},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{nestedDupMaterializedRootAfterUnset()},
		},
		{
			name:     "array_element_tail_duplicate_delete_removes_one",
			doc:      arrayTailDup(),
			u:        bson.A{bD(bE("$unset", "arr.x"))},
			want:     updateOutcome{n: 1, nMod: 1},
			wantDocs: []bson.Raw{arrayTailDupAfterUnset()},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			updates := bson.A{bD(bE("q", bD(bE("_id", int32(0)))), bE("u", c.u), bE("multi", false), bE("upsert", false))}
			runSeq(t, b, coll, []bson.Raw{c.doc}, []Check{
				updateCheckedProbe(coll, updates, func(t failer, label string, got updateOutcome) {
					assertOutcome(c.name, label, got, c.want)
				}),
				findCheckedProbe(coll, bD(), bD(), bsoncompare.ByteExact(), func(t failer, label string, got findResult) {
					assertDocs(c.name, label, got, c.wantDocs)
				}),
			})
		})
	}
}
