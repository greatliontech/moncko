//go:build conformance

package mongotest

import (
	"bytes"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"pgregory.net/rapid"
)

// --- aggregate pipeline ($match/$sort/$limit/$skip/$count) differential ---

// runAggregate runs an aggregate command and projects the cursor's first batch to a findResult (the
// corpus is small, so the whole result fits one batch), or the command-error code on failure.
func runAggregate(t failer, c *mongo.Client, cmd bson.D) findResult {
	t.Helper()
	constructedDocPaths := constructedDocPathsFromAggregateCommand(cmd)
	res, code, ok := runCmd(t, c, cmd)
	if !ok {
		return findResult{failed: true, code: code, constructedDocPaths: constructedDocPaths}
	}
	cur, _ := res.Lookup("cursor").DocumentOK()
	fb, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(fb).Elements()
	out := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		d, _ := e.Value().DocumentOK()
		out = append(out, bson.Raw(d))
	}
	return findResult{docs: out, constructedDocPaths: constructedDocPaths}
}

// genPipeline builds a pipeline over the implemented stage slice ($match/$sort/$limit/$skip/$count),
// plus an occasional unknown stage to pin the 16436 parse error. $sort is over _id only (a unique
// scalar) so the order is total (mongod's sort is not stable for ties).
func genPipeline(t *rapid.T) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		switch rapid.IntRange(0, 5).Draw(t, "stage") {
		case 0:
			return bD(bE("$match", genFilter(t, 3)))
		case 1:
			return bD(bE("$sort", bD(bE("_id", rapid.SampledFrom([]int{1, -1}).Draw(t, "sdir")))))
		case 2:
			return bD(bE("$limit", rapid.IntRange(1, 6).Draw(t, "lim")))
		case 3:
			return bD(bE("$skip", rapid.IntRange(0, 4).Draw(t, "skp")))
		case 4:
			return bD(bE("$count", rapid.SampledFrom([]string{"n", "total", "cnt"}).Draw(t, "cf")))
		default:
			return bD(bE("$nosuchstage", 1)) // unrecognized → 16436 on both
		}
	}), 0, 4).Draw(t, "nstages"))
}

// TestDiffAggregateRapid: a random pipeline of the implemented stages over a random corpus must produce
// an identical result on moncko and the oracle (byte-exact documents in order — stored docs are
// passthrough and $count's {field:N} is server-built identically), and an unknown stage / bad argument
// must fail with the same parse-error code. Reuses genFilter ($match) so the matcher rides the pipeline.
func TestDiffAggregateRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		cmd := bD(bE("aggregate", coll), bE("pipeline", genPipeline(t)), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
	})
}

func TestDiffStageParseErrorSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := stageParseErrorPayloadsBySurface()
	for _, row := range stageParseErrorSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing stage parse error payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runStageParseErrorPayload(t, b, row, payload)
				})
			}
		})
	}
}

func runStageParseErrorPayload(t *testing.T, b *backends, row surface.Guarantee, payload stageParseErrorPayload) {
	t.Helper()
	expectedCode, ok := stageParseErrorExpectedCode(row)
	if !ok {
		t.Fatalf("%s: missing expected code", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	if payload.expectedCode != expectedCode {
		t.Fatalf("%s: payload expected code %d disagrees with row code %d", payload.label, payload.expectedCode, expectedCode)
	}
	coll := freshColl()
	defer dropColl(b, coll)
	cmd := bD(bE("aggregate", coll), bE("pipeline", payload.pipeline), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	compareResults(t, oracle, moncko, byteExactSpec())
	if !oracle.failed || !moncko.failed {
		t.Fatalf("%s succeeded; expected both backends to reject (oracle failed=%v moncko failed=%v)", payload.label, oracle.failed, moncko.failed)
	}
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracle}, {"moncko", moncko}} {
		if res.got.code != int32(expectedCode) {
			t.Fatalf("%s %s code=%d, want %d", payload.label, res.backend, res.got.code, expectedCode)
		}
	}
}

// TestDiffAggregateSwitchNoDefaultCodes pins mongod's observable split: explicit no-default $switch
// reports classic 40066 in reshape stages, but 7158303 once evaluated by $group's SBE path.
func TestDiffAggregateSwitchNoDefaultCodes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearAndSeedColl(t, b, coll, []bson.Raw{vdoc(0, value.Int32(1))})

	noMatchSwitch := func(then any) bson.D {
		return bD(bE("$switch", bD(bE("branches", bson.A{
			bD(bE("case", bD(bE("$eq", bson.A{"$v", int32(99)}))), bE("then", then)),
		}))))
	}
	cases := []struct {
		name     string
		pipeline bson.A
		code     mongoerr.Code
	}{
		{"project", bson.A{bD(bE("$project", bD(bE("x", noMatchSwitch(int32(1))))))}, mongoerr.CodeSwitchNoMatchNoDflt},
		{"addFields", bson.A{bD(bE("$addFields", bD(bE("x", noMatchSwitch(int32(1))))))}, mongoerr.CodeSwitchNoMatchNoDflt},
		{"replaceRoot", bson.A{bD(bE("$replaceRoot", bD(bE("newRoot", noMatchSwitch(bD(bE("x", int32(1))))))))}, mongoerr.CodeSwitchNoMatchNoDflt},
		{"group-id", bson.A{bD(bE("$group", bD(bE("_id", noMatchSwitch(int32(1))), bE("n", bD(bE("$sum", int32(1)))))))}, mongoerr.CodeSwitchNoMatchSBE},
		{"group-accumulator", bson.A{bD(bE("$group", bD(bE("_id", nil), bE("n", bD(bE("$sum", noMatchSwitch(int32(1))))))))}, mongoerr.CodeSwitchNoMatchSBE},
		{"countDocuments-match", bson.A{bD(bE("$match", bD(bE("$expr", noMatchSwitch(true))))), bD(bE("$group", bD(bE("_id", int32(1)), bE("n", bD(bE("$sum", int32(1)))))))}, mongoerr.CodeSwitchNoMatchSBE},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := bD(bE("aggregate", coll), bE("pipeline", c.pipeline), bE("cursor", bD()))
			oracle := runAggregate(t, b.oracle, cmd)
			moncko := runAggregate(t, b.moncko, cmd)
			compareResults(t, oracle, moncko, byteExactSpec())
			for _, res := range []struct {
				backend string
				got     findResult
			}{{"oracle", oracle}, {"moncko", moncko}} {
				if !res.got.failed || res.got.code != int32(c.code) {
					t.Fatalf("%s code = failed:%v code:%d, want %d", res.backend, res.got.failed, res.got.code, c.code)
				}
			}
		})
	}
}

// TestDiffSwitchNoDefaultClassicCode pins that classic match/update contexts keep ExpressionSwitch's
// 40066 for the same no-default no-match condition.
func TestDiffSwitchNoDefaultClassicCode(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearAndSeedColl(t, b, coll, []bson.Raw{vdoc(0, value.Int32(1))})

	noMatchSwitch := bD(bE("$switch", bD(bE("branches", bson.A{
		bD(bE("case", bD(bE("$eq", bson.A{"$v", int32(99)}))), bE("then", true)),
	}))))
	want := int32(mongoerr.CodeSwitchNoMatchNoDflt)
	filter := bD(bE("$expr", noMatchSwitch))
	oracleFind := runFind(t, b.oracle, coll, filter)
	monckoFind := runFind(t, b.moncko, coll, filter)
	compareResults(t, oracleFind, monckoFind, byteExactSpec())
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracleFind}, {"moncko", monckoFind}} {
		if !res.got.failed || res.got.code != want {
			t.Fatalf("%s find code = failed:%v code:%d, want %d", res.backend, res.got.failed, res.got.code, want)
		}
	}

	updates := bson.A{bD(bE("q", bD()), bE("u", bson.A{bD(bE("$set", bD(bE("x", noMatchSwitch))))}), bE("multi", true))}
	oracleUpdate := runUpdate(t, b.oracle, coll, updates)
	monckoUpdate := runUpdate(t, b.moncko, coll, updates)
	compareUpdateOutcome(t, oracleUpdate, monckoUpdate)
	for _, res := range []struct {
		backend string
		got     updateOutcome
	}{{"oracle", oracleUpdate}, {"moncko", monckoUpdate}} {
		if !slices.Equal(res.got.errIndexes, []int32{0}) || !slices.Equal(res.got.errCodes, []int32{want}) {
			t.Fatalf("%s update writeErrors indexes=%v codes=%v, want indexes=[0] codes=[%d]", res.backend, res.got.errIndexes, res.got.errCodes, want)
		}
	}
}

func TestDiffMetaAlwaysMissingProject(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearAndSeedColl(t, b, coll, []bson.Raw{docWithID(1, bE("a", int32(1)), bE("m", "stored"))})

	for _, name := range []string{
		"vectorSearchScore", "indexKey", "randVal", "searchHighlights", "searchScore",
		"searchScoreDetails", "searchSequenceToken", "timeseriesBucketMinTime", "timeseriesBucketMaxTime",
	} {
		t.Run(name, func(t *testing.T) {
			cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
				bD(bE("$project", bD(bE("_id", int32(0)), bE("m", bD(bE("$meta", name)))))),
			}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), byteExactSpec())
		})
	}
}

func TestDiffMetaParseErrorSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearAndSeedColl(t, b, coll, []bson.Raw{docWithID(1, bE("a", int32(1)))})
	payloads := metaParseErrorPayloadsBySurface()
	for _, row := range metaParseErrorSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing meta parse error payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runMetaParseErrorPayload(t, b, coll, row, payload)
				})
			}
		})
	}
}

func runMetaParseErrorPayload(t *testing.T, b *backends, coll string, row surface.Guarantee, payload metaParseErrorPayload) {
	t.Helper()
	if !isMetaParseErrorSurface(row) {
		t.Fatalf("%s: incompatible meta parse error row", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	expectedCode, ok := metaParseErrorExpectedCode(row)
	if !ok {
		t.Fatalf("%s: missing meta parse expected code", describeSurface(row))
	}
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$project", bD(bE("m", bD(bE("$meta", payload.arg)))))),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	compareResults(t, oracle, moncko, byteExactSpec())
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracle}, {"moncko", moncko}} {
		if !res.got.failed || res.got.code != int32(expectedCode) {
			t.Fatalf("%s %s code = failed:%v code:%d, want %d", payload.label, res.backend, res.got.failed, res.got.code, expectedCode)
		}
	}
}

// --- array-accessor expression differential ($size/$arrayElemAt/$first/$last) ---

// genArrayAccessorDoc builds {_id, arr} where arr spans every accessor branch: an array of curated
// scalars (the common case — the accessors hit real elements), null or missing (the accessors return
// null while $size errors 17124), or a non-array scalar (the accessors error 28689, $size 17124). The
// per-doc outcome being content-dependent is the point: a leading $sort fixes processing order so the
// first erroring doc's code is deterministic on both backends.
func genArrayAccessorDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	switch rapid.IntRange(0, 6).Draw(t, "arrkind") {
	case 0:
		// arr missing
	case 1:
		d.Set("arr", value.Null{})
	case 2:
		d.Set("arr", value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "scalar")))) // non-array
	default:
		d.Set("arr", genGroupScalarArray(t, "alen", 5))
	}
	return mustRawDoc(d)
}

// genArrayIndex draws an $arrayElemAt index: an integral int32/int64/double (in/out of range — out of
// range yields missing, not an error), a fractional double or a >int32 long (28691), a non-numeric
// string (28690), or null (the result is null).
func genArrayIndex(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "idxkind") {
	case 0:
		return int32(rapid.IntRange(-6, 6).Draw(t, "iidx"))
	case 1:
		return int64(rapid.IntRange(-6, 6).Draw(t, "lidx"))
	case 2:
		return float64(rapid.IntRange(-6, 6).Draw(t, "didx")) // integral double
	case 3:
		return 0.5 // fractional → 28691
	case 4:
		return "x" // non-numeric → 28690
	case 5:
		return int64(5000000000) // > int32 → 28691
	default:
		return nil // null index → null result
	}
}

// genArrayAccessorSpec builds a $project spec applying one accessor to $arr.
func genArrayAccessorSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "acc") {
	case 0:
		return bD(bE("r", bD(bE("$size", "$arr"))))
	case 1:
		return bD(bE("r", bD(bE("$first", "$arr"))))
	case 2:
		return bD(bE("r", bD(bE("$last", "$arr"))))
	default:
		return bD(bE("r", bD(bE("$arrayElemAt", bson.A{"$arr", genArrayIndex(t)}))))
	}
}

// TestDiffArrayAccessorRapid: a random $project applying $size/$arrayElemAt/$first/$last to a random
// array-or-not field must agree with the oracle on the result documents (null/missing propagation,
// negative indexing, out-of-range → missing) or, when a doc's value triggers an argument error, on the
// command-error code (17124/28689/28690/28691). A leading $sort by _id fixes the stream so the first
// erroring doc's code is deterministic.
func TestDiffArrayAccessorRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrayAccessorDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genArrayAccessorSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $map / $filter differential (the loop-variable binding) ---

// genFilterLimit draws a $filter limit: omit (limit-less), null (limit-less), a valid positive int, a
// non-positive int (327392), or a fractional double (327391). The bad-limit codes only fire for a
// non-empty array input (mongod evaluates limit after the empty-input early return).
func genFilterLimit(t *rapid.T) (any, bool) {
	switch rapid.IntRange(0, 5).Draw(t, "limkind") {
	case 0:
		return nil, false // omit limit
	case 1:
		return nil, true // limit: null → limit-less
	case 2, 3:
		return int32(rapid.IntRange(1, 5).Draw(t, "lim")), true
	case 4:
		return int32(rapid.SampledFrom([]int{0, -2}).Draw(t, "badlim")), true // 327392
	default:
		return 2.5, true // 327391
	}
}

// genMapFilterSpec builds a $project spec applying $map or $filter to $arr, with the loop body a total
// genExpr over the loop variable ($$this or a custom $$x). genExpr never eval-errors and references
// only in-scope vars, so the only eval errors are the array-type/limit ones (whose codes are compared).
// An occasional deliberately-invalid spec pins the parse codes.
func genMapFilterSpec(t *rapid.T) bson.D {
	if rapid.IntRange(0, 7).Draw(t, "mfinvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("r", bD(bE("$map", int32(5))))),                                                    // 16878 not object
			bD(bE("r", bD(bE("$map", bD(bE("in", "$$this")))))),                                      // 16880 missing input
			bD(bE("r", bD(bE("$map", bD(bE("input", "$arr")))))),                                     // 16882 missing in
			bD(bE("r", bD(bE("$map", bD(bE("input", "$arr"), bE("in", "$$this"), bE("z", 1)))))),     // 16879 unknown
			bD(bE("r", bD(bE("$map", bD(bE("input", "$arr"), bE("as", "2bad"), bE("in", "$$x")))))),  // 9 bad as name
			bD(bE("r", bD(bE("$filter", int32(5))))),                                                 // 28646 not object
			bD(bE("r", bD(bE("$filter", bD(bE("cond", true)))))),                                     // 28648 missing input
			bD(bE("r", bD(bE("$filter", bD(bE("input", "$arr")))))),                                  // 28650 missing cond
			bD(bE("r", bD(bE("$filter", bD(bE("input", "$arr"), bE("cond", true), bE("z", 1)))))),    // 28647 unknown
			bD(bE("r", bD(bE("$filter", bD(bE("input", "$arr"), bE("as", ""), bE("cond", "$$x")))))), // 9 empty as name
		}).Draw(t, "mfbad")
	}
	as := rapid.SampledFrom([]string{"", "x"}).Draw(t, "as") // "" → omit as (default $$this)
	varName := "this"
	if as != "" {
		varName = as
	}
	body := genExpr(t, 2, []string{varName})
	inner := bD(bE("input", "$arr"))
	if as != "" {
		inner = append(inner, bE("as", as))
	}
	if rapid.Bool().Draw(t, "ismap") {
		inner = append(inner, bE("in", body))
		return bD(bE("r", bD(bE("$map", inner))))
	}
	inner = append(inner, bE("cond", body))
	if lim, has := genFilterLimit(t); has {
		inner = append(inner, bE("limit", lim))
	}
	return bD(bE("r", bD(bE("$filter", inner))))
}

// TestDiffMapFilterRapid: a random $map/$filter (loop-variable binding) over a random array-or-not
// field must agree with the oracle on the result array (null/missing propagation, missing→null in $map
// output, $filter limit truncation, order preservation) or on the argument-error code. A leading $sort
// fixes the stream so a content-dependent error code is deterministic.
func TestDiffMapFilterRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrayAccessorDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genMapFilterSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $concatArrays / $in / $anyElementTrue / $allElementsTrue differential ---

// genSetArrayDoc builds {_id, a, b} where a and b each span: missing, null, a non-array scalar, or an
// array of curated scalars. The array fields feed the concatenation / membership / truthiness operators
// and their null/non-array error paths; a/b vary independently so left-to-right short-circuit is tested.
func genSetArrayDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b"} {
		switch rapid.IntRange(0, 5).Draw(t, "k_"+f) {
		case 0:
			// missing
		case 1:
			d.Set(f, value.Null{})
		case 2:
			d.Set(f, value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "sc_"+f)))) // non-array
		default:
			d.Set(f, genGroupScalarArray(t, "n_"+f, 4))
		}
	}
	return mustRawDoc(d)
}

// genInVal draws the $in membership value: a small int (likely to tie with array elements), a general
// constant, or a field path (which may itself be an array/scalar/null/missing).
func genInVal(t *rapid.T) any {
	switch rapid.IntRange(0, 3).Draw(t, "inval") {
	case 0, 1:
		return int32(rapid.IntRange(-3, 3).Draw(t, "inint"))
	case 2:
		return genConst(t)
	default:
		return "$b"
	}
}

// genSetArraySpec builds a $project spec applying one of the array/set operators to $a (and $b). An
// occasional invalid arity pins the 16020 parse error.
func genSetArraySpec(t *rapid.T) bson.D {
	if rapid.IntRange(0, 7).Draw(t, "setinvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("r", bD(bE("$in", bson.A{int32(1)})))),                 // 16020 ($in arity 2)
			bD(bE("r", bD(bE("$in", bson.A{int32(1), "$a", int32(2)})))), // 16020
			bD(bE("r", bD(bE("$anyElementTrue", bson.A{"$a", "$b"})))),   // 16020 (arity 1)
			bD(bE("r", bD(bE("$allElementsTrue", bson.A{})))),            // 16020 (arity 1)
		}).Draw(t, "setbad")
	}
	switch rapid.IntRange(0, 4).Draw(t, "setop") {
	case 0:
		return bD(bE("r", bD(bE("$concatArrays", bson.A{"$a", "$b"}))))
	case 1:
		return bD(bE("r", bD(bE("$concatArrays", bson.A{"$a", bson.A{int32(1), int32(2)}, "$b"}))))
	case 2:
		return bD(bE("r", bD(bE("$in", bson.A{genInVal(t), "$a"}))))
	case 3:
		return bD(bE("r", bD(bE("$anyElementTrue", "$a"))))
	default:
		return bD(bE("r", bD(bE("$allElementsTrue", "$a"))))
	}
}

// TestDiffSetArrayRapid: a random $concatArrays/$in/$anyElementTrue/$allElementsTrue over random
// array-or-not fields must agree with the oracle on the result (concatenation order, exact-equality
// membership, element truthiness, null/short-circuit propagation) or on the argument-error code
// (28664/40081/17040/17041/16020). A leading $sort fixes the stream for deterministic error codes.
func TestDiffSetArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genSetArrayDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genSetArraySpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $mergeObjects / $objectToArray / $arrayToObject differential ---

// genObjDocField builds a value for an object-operator field: a document of distinct string keys →
// curated scalars, null, or a non-document scalar (the 40390/40400 error path).
func genObjDocField(t *rapid.T, label string) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, label) {
	case 0:
		return value.Null{}
	case 1:
		return value.Int32(int32(rapid.IntRange(0, 5).Draw(t, label+"sc"))) // non-document
	default:
		d := value.NewDocument()
		keys := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a", "b", "c", "x", "y"}), 0, 4, rapid.ID[string]).Draw(t, label+"keys")
		for _, k := range keys {
			d.Set(k, genGroupScalar(t))
		}
		return d
	}
}

// genObjectDoc builds {_id, o1?, o2?} where o1/o2 are document-or-not fields for the object operators.
func genObjectDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if rapid.IntRange(0, 4).Draw(t, "haso1") != 0 {
		d.Set("o1", genObjDocField(t, "o1"))
	}
	if rapid.IntRange(0, 4).Draw(t, "haso2") != 0 {
		d.Set("o2", genObjDocField(t, "o2"))
	}
	return mustRawDoc(d)
}

// genPairElem builds one $arrayToObject element, biased to the given format (array [k,v] or object
// {k,v}) but occasionally malformed to pin the per-format error codes (40395/40397/40396 for array;
// 40394/40392/40391 for object; 40398 for a scalar element). The first element fixes the format, so a
// malformed-as-other-format element trips the inconsistency code.
func genPairElem(t *rapid.T, arrayFormat bool) any {
	switch rapid.IntRange(0, 9).Draw(t, "pelem") {
	case 0:
		return int32(5) // scalar element → 40398 (first) or 40396/40391 (inconsistent)
	case 1:
		if arrayFormat {
			return bson.A{int32(1), 2} // non-string key → 40395
		}
		return bD(bE("k", int32(1)), bE("v", 2)) // non-string key → 40394
	case 2:
		if arrayFormat {
			return bson.A{"a", 1, 2} // size 3 → 40397
		}
		return bD(bE("k", "a"), bE("v", 1), bE("z", 2)) // 3 keys → 40392
	case 3:
		if arrayFormat {
			return bD(bE("k", "a"), bE("v", 1)) // object where array expected → 40396
		}
		return bson.A{"a", 1} // array where object expected → 40391
	default:
		k := rapid.SampledFrom([]string{"a", "b", "c", "x"}).Draw(t, "pk")
		v := genConst(t)
		if arrayFormat {
			return bson.A{k, v}
		}
		return bD(bE("k", k), bE("v", v))
	}
}

func genPairArray(t *rapid.T, arrayFormat bool) bson.A {
	return bson.A(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) any {
		return genPairElem(t, arrayFormat)
	}), 0, 4).Draw(t, "npairs"))
}

// genObjectSpec builds a $project spec exercising the object operators, including object-literal inputs
// with $$REMOVE (the missing-field-skipped path) and a $arrayToObject($objectToArray($o1)) round-trip.
func genObjectSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 6).Draw(t, "objop") {
	case 0:
		return bD(bE("r", bD(bE("$objectToArray", "$o1"))))
	case 1:
		return bD(bE("r", bD(bE("$mergeObjects", bson.A{"$o1", "$o2"}))))
	case 2:
		return bD(bE("r", bD(bE("$arrayToObject", bD(bE("$objectToArray", "$o1")))))) // round-trip
	case 3:
		return bD(bE("r", bD(bE("$arrayToObject", bson.A{genPairArray(t, rapid.Bool().Draw(t, "afmt"))}))))
	case 4:
		// $objectToArray over an object literal with a $$REMOVE field (tombstone skipped)
		return bD(bE("r", bD(bE("$objectToArray", bD(bE("a", "$$REMOVE"), bE("b", genConst(t)), bE("c", genConst(t)))))))
	default:
		// $mergeObjects over object literals with $$REMOVE (missing values do not overwrite)
		return bD(bE("r", bD(bE("$mergeObjects", bson.A{
			bD(bE("a", genConst(t)), bE("b", int32(1))),
			bD(bE("b", "$$REMOVE"), bE("c", genConst(t))),
		}))))
	}
}

// TestDiffObjectRapid: a random $mergeObjects/$objectToArray/$arrayToObject over random document and
// pair-array inputs must agree with the oracle on the result (merge last-wins + missing-skip, {k,v}
// emission with tombstones skipped, key-value reconstruction with last-wins, round-trip) or on the
// argument-error code (40390/40400/40386/40391-40398). A leading $sort fixes the stream.
func TestDiffObjectRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genObjectDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genObjectSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $regexMatch differential ---

// safeRegexPatterns are RE2-compatible patterns (no PCRE-only constructs) that compile identically on
// both engines, plus genuinely-invalid ones ("(", "[") that fail on both with 51111. The 'x' flag and
// PCRE-only constructs are excluded (moncko opts-partial-loud where mongod's PCRE would succeed).
var safeRegexPatterns = []string{"^a", "b", "[0-9]", "x.*", "ell", "^z", "H.*", "abc", "", ".*", "[a-z]+", "(", "["}

// genRegexMatchDoc builds {_id, s, rx}: s is the input (string/non-string/null/missing → exercises the
// match, 51104, and nullish→false), rx is a per-doc regex source (string pattern, regex literal, null,
// or a non-string → 51105).
func genRegexMatchDoc(t *rapid.T, id int) bson.Raw {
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
		d.Set("s", value.Str(rapid.SampledFrom([]string{"hello", "Hello", "abc", "abc123", "", "XYZ", "axb", "line\ntwo"}).Draw(t, "sstr")))
	}
	switch rapid.IntRange(0, 4).Draw(t, "rxk") {
	case 0:
		// rx missing
	case 1:
		d.Set("rx", value.Null{})
	case 2:
		d.Set("rx", value.Int32(5)) // non-string/regex → 51105
	case 3:
		d.Set("rx", value.Regex{Pattern: rapid.SampledFrom(safeRegexPatterns).Draw(t, "rxpat"), Options: rapid.SampledFrom([]string{"", "i", "s"}).Draw(t, "rxflag")})
	default:
		d.Set("rx", value.Str(rapid.SampledFrom(safeRegexPatterns).Draw(t, "rxstr")))
	}
	return mustRawDoc(d)
}

// genRegexMatchSpec builds a $regexMatch $project spec, spanning constant patterns (precompiled at
// parse), regex literals with flags, per-doc field-path regex/input, the 51106/51107/51108 option
// errors, and the parse-shape errors (51103/31022/31023/31024).
func genRegexMatchSpec(t *rapid.T) bson.D {
	if rapid.IntRange(0, 8).Draw(t, "rminvalid") == 0 {
		return rapid.SampledFrom([]bson.D{
			bD(bE("r", bD(bE("$regexMatch", int32(5))))),                                                                                       // 51103 not object
			bD(bE("r", bD(bE("$regexMatch", bD(bE("regex", "a")))))),                                                                           // 31022 missing input
			bD(bE("r", bD(bE("$regexMatch", bD(bE("input", "$s")))))),                                                                          // 31023 missing regex
			bD(bE("r", bD(bE("$regexMatch", bD(bE("input", "$s"), bE("regex", "a"), bE("z", 1)))))),                                            // 31024 unknown
			bD(bE("r", bD(bE("$regexMatch", bD(bE("input", "$s"), bE("regex", "a"), bE("options", 5)))))),                                      // 51106 options type
			bD(bE("r", bD(bE("$regexMatch", bD(bE("input", "$s"), bE("regex", "a"), bE("options", "z")))))),                                    // 51108 bad flag
			bD(bE("r", bD(bE("$regexMatch", bD(bE("input", "$s"), bE("regex", bson.Regex{Pattern: "a", Options: "i"}), bE("options", "m")))))), // 51107 both
		}).Draw(t, "rmbad")
	}
	input := rapid.SampledFrom([]any{"$s", "$s", "hello", "Hello", "abc123", "XYZ"}).Draw(t, "rminput")
	inner := bD(bE("input", input))
	switch rapid.IntRange(0, 5).Draw(t, "regexkind") {
	case 0, 1:
		inner = append(inner, bE("regex", rapid.SampledFrom(safeRegexPatterns).Draw(t, "cpat")))
		if o := rapid.SampledFrom([]string{"", "", "i", "m", "s"}).Draw(t, "copt"); o != "" {
			inner = append(inner, bE("options", o))
		}
	case 2:
		inner = append(inner, bE("regex", bson.Regex{Pattern: rapid.SampledFrom(safeRegexPatterns).Draw(t, "lpat"), Options: rapid.SampledFrom([]string{"", "i", "s"}).Draw(t, "lflag")}))
	case 3:
		inner = append(inner, bE("regex", "$rx")) // per-doc field-path regex
	default:
		inner = append(inner, bE("regex", nil)) // nullish regex → false
	}
	return bD(bE("r", bD(bE("$regexMatch", inner))))
}

// TestDiffRegexMatchRapid: a random $regexMatch over a random corpus must agree with the oracle on the
// boolean result (RE2-compatible patterns/flags, nullish input/regex → false) or on the argument-error
// code (51103-51111, 31022-31024). The corpus size includes 0 so a constant pattern's parse-time
// precompile is exercised over an empty collection. A leading $sort fixes the stream.
func TestDiffRegexMatchRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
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
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genRegexMatchSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $addFields / $set differential ---

// genReshapeValue mirrors genInsertableValue but builds sub-documents with DISTINCT field names
// (d.Set collapses a repeated key instead of d.Append keeping both). Reshaping ($addFields) over a
// document with duplicate field names exercises mongod's setField-over-duplicates behaviour, which
// MongoDB documents as undefined (duplicate field names are unsupported) — so the reshape corpus
// stays clear of that corner while the contractual reshape semantics (sub-document merge, implicit
// array traversal, scalar→document replacement) are fully covered.
func genReshapeValue(t *rapid.T, depth int) value.Value {
	if depth <= 0 || rapid.IntRange(0, 2).Draw(t, "rleaf") != 0 {
		return genInsertableScalar(t)
	}
	if rapid.Bool().Draw(t, "rarr") {
		return value.Array(rapid.SliceOfN(rapid.Custom(func(t *rapid.T) value.Value {
			return genReshapeValue(t, depth-1)
		}), 0, 4).Draw(t, "rn"))
	}
	d := value.NewDocument()
	for range rapid.IntRange(0, 4).Draw(t, "rnf") {
		d.Set(genNestedKey(t), genReshapeValue(t, depth-1)) // Set → distinct keys
	}
	return d
}

// genReshapeDoc builds a distinct-key corpus document {_id, a?, b?, c?} for the reshape tests.
func genReshapeDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range exprFields {
		if rapid.IntRange(0, 9).Draw(t, "rpresent_"+f) != 0 {
			d.Set(f, genReshapeValue(t, 2))
		}
	}
	return mustRawDoc(d)
}

// genAddFieldsValue draws a computed value for an added field: $$REMOVE (tombstone — the field is
// removed), a non-$ sub-object {x:…,y:…} (recurses into a nested sub-specification, building a nested
// document), or a general well-typed expression (genExpr — never errors at eval, spans the implemented
// operator surface). genExpr produces no arithmetic, so no new decimal bytes are constructed (a copied
// decimal field stays byte-identical) — keeping clear of docs/issues/decimal-update-bytes.md.
func genAddFieldsValue(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "valkind") {
	case 0:
		return "$$REMOVE"
	case 1:
		return bD(bE("x", genExpr(t, 1, nil)), bE("y", genExpr(t, 1, nil)))
	default:
		return genExpr(t, 2, nil)
	}
}

// genAddFieldsSpec builds a $addFields/$set specification. Each of the corpus fields a–e independently
// gets one of: skip, set-whole (key "f"), set-nested-via-dotted-key (key "f.x" — exercises nested
// build, implicit array traversal, and scalar→document replacement), or set-nested-via-subobject
// ({f:{x:…}}). The per-field single choice guarantees no two paths prefix-conflict, so a valid spec
// stays valid. Occasionally it returns a deliberately invalid spec (a non-object stage value → 40272,
// a path conflict → 40176, a dotted sub-field → 40183, a multi-field expression → 40181) to pin the
// parse-error codes; those are data-independent (parse IS validation).
func genAddFieldsSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "invalid") == 0 {
		return rapid.SampledFrom([]any{
			any(int32(5)), // non-object spec → 40272
			bD(bE("a", int32(1)), bE("a.b", int32(2))),                                     // path conflict → 40176
			bD(bE("a.b", int32(1)), bE("a", int32(2))),                                     // path conflict (reversed) → 40176
			bD(bE("a", bD(bE("b.c", int32(1))))),                                           // dotted sub-field → 40183
			bD(bE("a", bD(bE("$add", bson.A{int32(1), int32(2)}), bE("$ceil", int32(3))))), // multi-field expr → 40181
		}).Draw(t, "badspec")
	}
	spec := bson.D{}
	for _, f := range []string{"a", "b", "c", "d", "e"} {
		switch rapid.IntRange(0, 3).Draw(t, "mode_"+f) {
		case 1:
			spec = append(spec, bE(f, genAddFieldsValue(t)))
		case 2:
			spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "sub_"+f), genAddFieldsValue(t)))
		case 3:
			spec = append(spec, bE(f, bD(bE("x", genExpr(t, 1, nil)))))
			// case 0: skip this field
		}
	}
	if len(spec) == 0 {
		spec = append(spec, bE("a", genAddFieldsValue(t)))
	}
	return spec
}

// TestDiffAddFieldsRapid: a random $addFields/$set stage over a random corpus must produce the same
// documents on moncko and the oracle (value-exact, field-order-insensitive — server-constructed field
// order is a documented non-contract, testing.md §5), and an invalid spec must fail with the same
// parse-error code. $addFields and $set are exact aliases; both are exercised. The dotted-path forms
// drive the nested-build / array-traversal / scalar→document branches over the corpus's nested values.
func TestDiffAddFieldsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		stage := rapid.SampledFrom([]string{"$addFields", "$set"}).Draw(t, "alias")
		pipeline := bson.A{
			bD(bE(stage, genAddFieldsSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic order for a clean length/zip compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

// --- $project / $unset differential ---

// genProjectSpec builds a $project specification. It commits to one of inclusion or exclusion (the
// two are mutually exclusive except for _id), so a valid spec never mixes. Inclusion specs draw
// per-field include / nested-include / computed (genExpr — inclusion allows computed fields); both
// modes draw an independent _id include/exclude (legal in either). Occasionally it emits a
// deliberately invalid spec to pin the parse-error codes (empty → 51272, mixing → 31253/31254,
// collision → 31250, expression/literal in exclusion → 31252/31310, empty sub-projection → 51270).
func genProjectSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "pinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(),                                       // 51272 empty projection
			bD(bE("a", int32(1)), bE("b", int32(0))),   // 31254 exclusion in inclusion
			bD(bE("a", int32(0)), bE("b", int32(1))),   // 31253 inclusion in exclusion
			bD(bE("a", int32(1)), bE("a.b", int32(1))), // 31250 path collision
			bD(bE("a", int32(0)), bE("b", "$c")),       // 31310 literal in exclusion
			bD(bE("a", int32(0)), bE("b", bD(bE("$add", bson.A{int32(1), int32(2)})))), // 31252 expr in exclusion
			bD(bE("a", bD(bE("$add", bson.A{int32(1), int32(2)}), bE("b", int32(1))))), // 16410 expression-looking subprojection
			bD(bE("a", bD())), // 51270 empty sub-projection
		}).Draw(t, "pbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "incl") {
		for _, f := range []string{"a", "b", "c"} {
			switch rapid.IntRange(0, 3).Draw(t, "im_"+f) {
			case 1:
				spec = append(spec, bE(f, int32(1)))
			case 2:
				spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "isub_"+f), int32(1)))
			case 3:
				spec = append(spec, bE(f, genExpr(t, 2, nil)))
				// case 0: skip
			}
		}
		switch rapid.IntRange(0, 2).Draw(t, "idmode") {
		case 1:
			spec = append(spec, bE("_id", int32(0)))
		case 2:
			spec = append(spec, bE("_id", int32(1)))
		}
		if len(spec) == 0 {
			spec = append(spec, bE("a", int32(1)))
		}
		return spec
	}
	for _, f := range []string{"a", "b", "c"} {
		switch rapid.IntRange(0, 2).Draw(t, "em_"+f) {
		case 1:
			spec = append(spec, bE(f, int32(0)))
		case 2:
			spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "esub_"+f), int32(0)))
		}
	}
	if rapid.Bool().Draw(t, "exid") {
		spec = append(spec, bE("_id", int32(0)))
	}
	if len(spec) == 0 {
		spec = append(spec, bE("a", int32(0)))
	}
	return spec
}

// genUnsetSpec builds a $unset specification: a single field-name string or an array of distinct
// field names (exclusion sugar), with occasional invalids to pin the codes (non-string/array →
// 31002, empty array → 31119, a non-string array element → 31120, a dup/prefix conflict → 31250).
func genUnsetSpec(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "ukind") {
	case 0:
		return int32(5) // 31002
	case 1:
		return bson.A{} // 31119
	case 2:
		return bson.A{"a", int32(3)} // 31120
	case 3:
		return bson.A{"a", "a.b"} // 31250 path collision
	case 4:
		return rapid.SampledFrom([]string{"a", "b", "c", "_id", "a.x", "b.y"}).Draw(t, "ustr")
	default:
		fields := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a", "b", "c", "_id"}), 1, 4, rapid.ID[string]).Draw(t, "uarr")
		arr := make(bson.A, len(fields))
		for i, f := range fields {
			arr[i] = f
		}
		return arr
	}
}

// TestDiffProjectRapid: a random $project/$unset stage over a random corpus must produce the same
// documents on moncko and the oracle (value-exact, field-order-insensitive — server-constructed field
// order is a documented non-contract, testing.md §5), and an invalid spec must fail with the same
// parse-error code. A leading $sort by _id fixes the stream order before the reshape (which preserves
// it), so the result zip is deterministic even when the projection removes _id.
func TestDiffProjectRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		var reshape bson.D
		if rapid.Bool().Draw(t, "isUnset") {
			reshape = bD(bE("$unset", genUnsetSpec(t)))
		} else {
			reshape = bD(bE("$project", genProjectSpec(t)))
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), reshape}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
	})
}

func TestDiffProjectExpressionLookingSubprojection(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)

	pipeline := bson.A{bD(bE("$project", bD(bE("a", bD(bE("$add", bson.A{int32(1), int32(2)}), bE("b", int32(1)))))))}
	cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	compareResults(t, oracle, moncko, byteExactSpec())
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracle}, {"moncko", moncko}} {
		if !res.got.failed || res.got.code != int32(mongoerr.CodeFieldPathDollar) {
			t.Fatalf("%s code = failed:%v code:%d, want %d", res.backend, res.got.failed, res.got.code, mongoerr.CodeFieldPathDollar)
		}
	}
}

// TestDiffProjectDuplicateParentRawFastPath pins raw BSON projection fast-path behavior when duplicate
// projected parent occurrences consume the projection count before a later projected field is reached.
func TestDiffProjectDuplicateParentRawFastPath(t *testing.T) {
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
	doc := func() bson.Raw {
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
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		b1 := value.NewDocument()
		b1.Set("keep", value.Int32(1))
		d.Set("b", b1)
		b2 := value.NewDocument()
		b2.Set("keep", value.Int32(2))
		d.Append("b", b2)
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$unset", bson.A{"b.x", "z"}))}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectFastPathOutputStaysRawAcrossStages pins that a pure raw inclusion projection returns
// a raw-backed document, so a later raw-fast-path projection still removes duplicate fields by occurrence.
func TestDiffProjectFastPathOutputStaysRawAcrossStages(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(2))
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$project", bD(bE("a", int32(1)), bE("z", int32(1))))),
		bD(bE("$unset", "a")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectMaterializedStateSurvivesAggregateStages pins that document-preserving aggregate
// stages do not serialize away MutableDocument/cache semantics introduced by a computed stage.
func TestDiffProjectMaterializedStateSurvivesAggregateStages(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", emptyDoc())
		bdoc.Append("x", emptyDoc())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$set", bD(bE("a", int32(1))))),
		bD(bE("$match", bD(bE("a", int32(1))))),
		bD(bE("$unset", "b.x")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectMaterializedStateSurvivesUnwind pins that $unwind stays on the Document stream: if it
// serializes through BSON, the later duplicate-field $unset takes the raw fast path and leaves one x.
func TestDiffProjectMaterializedStateSurvivesUnwind(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(0))
		arrDoc := value.NewDocument()
		arrDoc.Set("x", value.NewDocument())
		arrDoc.Append("x", value.NewDocument())
		arrDoc.Set("z", value.Int32(1))
		d.Set("arr", value.Array{arrDoc})
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		arrDoc := value.NewDocument()
		arrDoc.Set("z", value.Int32(1))
		d.Set("arr", arrDoc)
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$set", bD(bE("a", int32(1))))),
		bD(bE("$unwind", "$arr")),
		bD(bE("$unset", "arr.x")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectMaterializedStateSurvivesRedact pins that a pass-through $redact keeps the Document
// stream state; BSON serialization here would make the later duplicate-field $unset leave one x.
func TestDiffProjectMaterializedStateSurvivesRedact(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", value.NewDocument())
		bdoc.Append("x", value.NewDocument())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$set", bD(bE("a", int32(1))))),
		bD(bE("$redact", "$$KEEP")),
		bD(bE("$unset", "b.x")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectMaterializedStateSurvivesSample pins that $sample keeps surviving documents on the
// Document stream; with one input and size 1, any BSON boundary would leave one duplicate x later.
func TestDiffProjectMaterializedStateSurvivesSample(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("x", value.NewDocument())
		bdoc.Append("x", value.NewDocument())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$set", bD(bE("a", int32(1))))),
		bD(bE("$sample", bD(bE("size", int32(1))))),
		bD(bE("$unset", "b.x")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectMaterializedStateSurvivesStageBoundaries pins the aggregate foundation: supported
// stage boundaries stay document-native, so a later duplicate-field projection sees materialized state.
func TestDiffProjectMaterializedStateSurvivesStageBoundaries(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	unionForeign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	defer dropColl(b, unionForeign)
	rawDoc := func(d *value.Document) bson.Raw {
		t.Helper()
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatalf("encode test doc: %v", err)
		}
		return raw
	}
	mainDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Set("start", value.Int32(1))
		d.Set("v", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("x", value.NewDocument())
		bdoc.Append("x", value.NewDocument())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}
	foreignDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(10))
		d.Set("a", value.Int32(1))
		d.Set("v", value.Int32(1))
		return rawDoc(d)
	}
	checkNoBX := func(t *testing.T, res findResult) {
		t.Helper()
		if res.failed {
			t.Fatalf("aggregate failed with code %d", res.code)
		}
		for _, raw := range res.docs {
			d, err := value.FromRaw(raw)
			if err != nil {
				t.Fatalf("decode result: %v", err)
			}
			bv, ok := d.Get("b")
			bd, isDoc := bv.(*value.Document)
			if !ok || !isDoc {
				t.Fatalf("result missing b document: %s", raw.String())
			}
			if _, has := bd.Get("x"); has {
				t.Fatalf("result still has b.x: %s", raw.String())
			}
		}
	}
	checkFacetNoBX := func(t *testing.T, res findResult) {
		t.Helper()
		if res.failed {
			t.Fatalf("aggregate failed with code %d", res.code)
		}
		if len(res.docs) != 1 {
			t.Fatalf("facet result length = %d, want 1", len(res.docs))
		}
		d, err := value.FromRaw(res.docs[0])
		if err != nil {
			t.Fatalf("decode facet result: %v", err)
		}
		pv, ok := d.Get("p")
		arr, isArr := pv.(value.Array)
		if !ok || !isArr || len(arr) != 1 {
			t.Fatalf("facet p = %#v, want one document", pv)
		}
		pd, isDoc := arr[0].(*value.Document)
		if !isDoc {
			t.Fatalf("facet p[0] = %#v, want document", arr[0])
		}
		bv, ok := pd.Get("b")
		bd, isDoc := bv.(*value.Document)
		if !ok || !isDoc {
			t.Fatalf("facet p[0] missing b document: %s", res.docs[0].String())
		}
		if _, has := bd.Get("x"); has {
			t.Fatalf("facet p[0] still has b.x: %s", res.docs[0].String())
		}
	}
	cases := []struct {
		name  string
		stage bson.D
	}{
		{"lookup", bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "a"), bE("as", "joined"))))},
		{"lookup-pipeline", bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("aa", "$a"))), bE("pipeline", bson.A{bD(bE("$match", bD(bE("$expr", bD(bE("$eq", bson.A{"$a", "$$aa"}))))))}), bE("as", "joined"))))},
		{"graphLookup", bD(bE("$graphLookup", bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("connectToField", "v"), bE("as", "g"))))},
		{"unionWith", bD(bE("$unionWith", unionForeign))},
		{"setWindowFields", bD(bE("$setWindowFields", bD(bE("sortBy", bD(bE("_id", int32(1)))), bE("output", bD(bE("n", bD(bE("$count", bD()))))))))},
		{"densify", bD(bE("$densify", bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(1), int32(2)}))))))},
		{"fill", bD(bE("$fill", bD(bE("output", bD(bE("c", bD(bE("value", int32(1)))))))))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, main)
			clearColl(t, b, foreign)
			clearColl(t, b, unionForeign)
			insertBoth(t, b, main, []bson.Raw{mainDoc()})
			insertBoth(t, b, foreign, []bson.Raw{foreignDoc()})
			cmd := bD(bE("aggregate", main), bE("pipeline", bson.A{
				bD(bE("$set", bD(bE("m", int32(1))))),
				c.stage,
				bD(bE("$unset", "b.x")),
			}), bE("cursor", bD()))
			oracle := runAggregate(t, b.oracle, cmd)
			moncko := runAggregate(t, b.moncko, cmd)
			compareResults(t, oracle, moncko, logicalSpec())
			checkNoBX(t, oracle)
			checkNoBX(t, moncko)
		})
	}
	t.Run("facet", func(t *testing.T) {
		clearColl(t, b, main)
		clearColl(t, b, foreign)
		clearColl(t, b, unionForeign)
		insertBoth(t, b, main, []bson.Raw{mainDoc()})
		cmd := bD(bE("aggregate", main), bE("pipeline", bson.A{
			bD(bE("$set", bD(bE("m", int32(1))))),
			bD(bE("$facet", bD(bE("p", bson.A{bD(bE("$unset", "b.x"))})))),
		}), bE("cursor", bD()))
		oracle := runAggregate(t, b.oracle, cmd)
		moncko := runAggregate(t, b.moncko, cmd)
		compareResults(t, oracle, moncko, logicalSpec())
		checkFacetNoBX(t, oracle)
		checkFacetNoBX(t, moncko)
	})
}

// TestDiffFacetBranchIsolation pins that native $facet branch execution deep-isolates branch inputs.
// One branch replaceRoots to a nested document and mutates it with $lookup; the sibling must not see it.
func TestDiffFacetBranchIsolation(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	rawDoc := func(d *value.Document) bson.Raw {
		t.Helper()
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatalf("encode test doc: %v", err)
		}
		return raw
	}
	mainDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		bdoc := value.NewDocument()
		bdoc.Set("k", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	foreignDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(1))
		d.Set("k", value.Int32(1))
		return rawDoc(d)
	}()
	clearColl(t, b, main)
	clearColl(t, b, foreign)
	insertBoth(t, b, main, []bson.Raw{mainDoc})
	insertBoth(t, b, foreign, []bson.Raw{foreignDoc})
	cmd := bD(bE("aggregate", main), bE("pipeline", bson.A{bD(bE("$facet", bD(
		bE("p", bson.A{
			bD(bE("$replaceRoot", bD(bE("newRoot", "$b")))),
			bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "k"), bE("foreignField", "k"), bE("as", "joined")))),
		}),
		bE("q", bson.A{bD(bE("$replaceRoot", bD(bE("newRoot", "$b"))))}),
	)))}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	compareResults(t, oracle, moncko, logicalSpec())
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracle}, {"moncko", moncko}} {
		if res.got.failed || len(res.got.docs) != 1 {
			t.Fatalf("%s result = failed:%v code:%d len:%d", res.backend, res.got.failed, res.got.code, len(res.got.docs))
		}
		d, err := value.FromRaw(res.got.docs[0])
		if err != nil {
			t.Fatalf("%s decode result: %v", res.backend, err)
		}
		qv, ok := d.Get("q")
		qa, isArr := qv.(value.Array)
		if !ok || !isArr || len(qa) != 1 {
			t.Fatalf("%s q = %#v, want one document", res.backend, qv)
		}
		qd, isDoc := qa[0].(*value.Document)
		if !isDoc {
			t.Fatalf("%s q[0] = %#v, want document", res.backend, qa[0])
		}
		if _, has := qd.Get("joined"); has {
			t.Fatalf("%s q branch saw sibling mutation: %s", res.backend, res.got.docs[0].String())
		}
	}
}

// TestDiffProjectRawStateSurvivesDensifyPassThrough pins that $densify preserves raw-backed state for
// existing documents it passes through unchanged; generated documents are separate materialized outputs.
func TestDiffProjectRawStateSurvivesDensifyPassThrough(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("v", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("x", value.NewDocument())
		bdoc.Append("x", value.NewDocument())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("v", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("x", value.NewDocument())
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$densify", bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(1), int32(2)})))))),
		bD(bE("$unset", "b.x")),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{{"oracle", oracle}, {"moncko", moncko}} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}

// TestDiffProjectRawStateAcrossStageBoundaries audits the raw-backed side of the same stage-boundary
// contract: true pass-through stages preserve raw fast-path state, while stages that mutate the input
// document materialize before a later duplicate-field projection.
func TestDiffProjectRawStateAcrossStageBoundaries(t *testing.T) {
	b := dialBackends(t)
	main := freshColl()
	foreign := freshColl()
	defer dropColl(b, main)
	defer dropColl(b, foreign)
	markedDoc := func(n int32) *value.Document {
		d := value.NewDocument()
		d.Set("n", value.Int32(n))
		return d
	}
	rawDoc := func(d *value.Document) bson.Raw {
		t.Helper()
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatalf("encode test doc: %v", err)
		}
		return raw
	}
	mainDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Set("start", value.Int32(1))
		d.Set("v", value.Int32(1))
		bdoc := value.NewDocument()
		bdoc.Set("x", markedDoc(1))
		bdoc.Append("x", markedDoc(2))
		bdoc.Set("z", value.Int32(1))
		d.Set("b", bdoc)
		arrDoc := value.NewDocument()
		arrDoc.Set("x", markedDoc(1))
		arrDoc.Append("x", markedDoc(2))
		arrDoc.Set("z", value.Int32(1))
		d.Set("arr", value.Array{arrDoc})
		return rawDoc(d)
	}
	foreignDoc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(10))
		d.Set("a", value.Int32(1))
		d.Set("v", value.Int32(1))
		return rawDoc(d)
	}
	cases := []struct {
		name  string
		stage bson.D
		unset string
	}{
		{"match", bD(bE("$match", bD(bE("a", int32(1))))), "b.x"},
		{"sort", bD(bE("$sort", bD(bE("_id", int32(1))))), "b.x"},
		{"limit", bD(bE("$limit", int32(1))), "b.x"},
		{"skip-zero", bD(bE("$skip", int32(0))), "b.x"},
		{"sample", bD(bE("$sample", bD(bE("size", int32(1))))), "b.x"},
		{"redact-keep", bD(bE("$redact", "$$KEEP")), "b.x"},
		{"unwind-array", bD(bE("$unwind", "$arr")), "arr.x"},
		{"lookup", bD(bE("$lookup", bD(bE("from", foreign), bE("localField", "a"), bE("foreignField", "a"), bE("as", "joined")))), "b.x"},
		{"lookup-pipeline", bD(bE("$lookup", bD(bE("from", foreign), bE("let", bD(bE("aa", "$a"))), bE("pipeline", bson.A{bD(bE("$match", bD(bE("$expr", bD(bE("$eq", bson.A{"$a", "$$aa"}))))))}), bE("as", "joined")))), "b.x"},
		{"graphLookup", bD(bE("$graphLookup", bD(bE("from", foreign), bE("startWith", "$start"), bE("connectFromField", "link"), bE("connectToField", "v"), bE("as", "g")))), "b.x"},
		{"setWindowFields", bD(bE("$setWindowFields", bD(bE("sortBy", bD(bE("_id", int32(1)))), bE("output", bD(bE("n", bD(bE("$count", bD())))))))), "b.x"},
		{"fill", bD(bE("$fill", bD(bE("output", bD(bE("c", bD(bE("value", int32(1))))))))), "b.x"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, main)
			clearColl(t, b, foreign)
			insertBoth(t, b, main, []bson.Raw{mainDoc()})
			insertBoth(t, b, foreign, []bson.Raw{foreignDoc()})
			cmd := bD(bE("aggregate", main), bE("pipeline", bson.A{
				c.stage,
				bD(bE("$unset", c.unset)),
			}), bE("cursor", bD()))
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd), logicalSpec())
		})
	}
}

// TestDiffProjectMaterializedInclusionCountsDuplicateOccurrences pins that inclusion projection's
// projected-field count applies on the materialized path too, not only on the raw BSON fast path.
func TestDiffProjectMaterializedInclusionCountsDuplicateOccurrences(t *testing.T) {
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
	doc := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(2))
		d.Set("z", value.Int32(1))
		return rawDoc(d)
	}()
	want := func() bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("a", value.Int32(1))
		d.Append("a", value.Int32(1))
		return rawDoc(d)
	}()
	clearAndSeedColl(t, b, coll, []bson.Raw{doc})
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
		bD(bE("$set", bD(bE("x", int32(1))))),
		bD(bE("$project", bD(bE("a", int32(1)), bE("z", int32(1))))),
	}), bE("cursor", bD()))
	oracle := runAggregate(t, b.oracle, cmd)
	moncko := runAggregate(t, b.moncko, cmd)
	for _, res := range []struct {
		backend string
		got     findResult
	}{
		{"oracle", oracle},
		{"moncko", moncko},
	} {
		if res.got.failed {
			t.Fatalf("%s aggregate failed with code %d", res.backend, res.got.code)
		}
		if len(res.got.docs) != 1 || !bytes.Equal(res.got.docs[0], want) {
			t.Fatalf("%s aggregate docs = %v, want %s", res.backend, res.got.docs, want.String())
		}
	}
	compareResults(t, oracle, moncko, byteExactSpec())
}
