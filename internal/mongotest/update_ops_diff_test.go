//go:build conformance

package mongotest

import (
	"bytes"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"pgregory.net/rapid"
)

// --- update arithmetic ($inc/$mul) differential ---
//
// A non-decimal numeric corpus: $inc/$mul STORE their result, so the differential compares result bytes.
// int/long/double results are byte-exact and are compared here; decimal update arithmetic is covered by
// the focused TestDiffUpdateArithDecimalRapid below, which avoids the double→decimal coercion byte gap.
// A non-numeric field (string/bool/date/null) is a TypeMismatch (14) write error, a missing field is
// created (= increment, or factor×0). Dates appear as a non-numeric field (→ error), not as a date-
// arithmetic operand ($inc/$mul are pure numeric).

// genIncScalar draws an update-arithmetic corpus field: int/long/double (numeric → computed), or a
// non-numeric (string/bool/date/null → TypeMismatch). No decimal (see above).
func genIncScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "ikind") {
	case 0, 1, 2:
		return value.Int32(rapid.Int32().Draw(t, "ii32"))
	case 3, 4:
		return value.Int64(rapid.Int64().Draw(t, "ii64"))
	case 5, 6:
		return value.Double(genFloat(t))
	case 7:
		return value.Str(rapid.SampledFrom([]string{"x", "5"}).Draw(t, "istr"))
	default:
		return value.Null{}
	}
}

func genIncDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 5).Draw(t, "ip_"+f) != 0 {
			d.Set(f, genIncScalar(t))
		}
	}
	return mustRawDoc(d)
}

// genNumConst draws a non-decimal numeric increment/factor (incl. 0 for the $inc-no-op / $mul-by-zero
// and negative for sign coverage).
func genNumConst(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "nc") {
	case 0:
		return rapid.Int32().Draw(t, "nci32")
	case 1:
		return int64(rapid.Int64().Draw(t, "nci64"))
	case 2:
		return genFloat(t)
	case 3:
		return int32(0)
	default:
		return rapid.SampledFrom([]int32{0, 1, 2, -1, 5}).Draw(t, "ncs")
	}
}

func genIncUpdate(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$inc", "$mul"}).Draw(t, "iop")
	path := rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).Draw(t, "ipath")
	return bD(bE(op, bD(bE(path, genNumConst(t)))))
}

// TestDiffUpdateArithRapid: random $inc/$mul over a random non-decimal numeric corpus must agree with
// the oracle on the update outcome (n/nModified/writeErrors — a non-numeric field is a TypeMismatch 14
// write error) AND on the resulting documents, value+type exact (so the int/long/double result-type
// rendering of the stored value is pinned through the wire). rapid shrinks any divergence.
func TestDiffUpdateArithRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genIncDoc(t, i)
		}
		u := genIncUpdate(t)
		var filter bson.D
		var multi, upsert bool
		if rapid.IntRange(0, 3).Draw(t, "upsert") == 0 {
			filter = bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid"))) // _id-pinned so an upsert insert is differentiable
			upsert = true
		} else {
			filter = genFilter(t, 3)
			multi = rapid.Bool().Draw(t, "multi")
		}
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, upsert)
	})
}

// genDecIncScalar draws a decimal-update corpus field. Doubles are excluded: double→decimal coercion has
// a non-contractual NaN payload/cohort boundary, while decimal/int/long operands are byte-comparable.
func genDecIncScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "dikind") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom(decimalSamples).Draw(t, "didec")
	case 4:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "dii32")))
	case 5:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "dii64")))
	case 6:
		return value.Str(rapid.SampledFrom([]string{"x", "5"}).Draw(t, "distr"))
	default:
		return value.Null{}
	}
}

func genDecIncDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 5).Draw(t, "dip_"+f) != 0 {
			d.Set(f, genDecIncScalar(t))
		}
	}
	return mustRawDoc(d)
}

func genDecNumConst(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "dnc") {
	case 0, 1, 2:
		d := rapid.SampledFrom(decimalSamples).Draw(t, "dncdec").(value.Decimal)
		return bson.NewDecimal128(d.H, d.L)
	case 3:
		return int32(rapid.IntRange(-1000, 1000).Draw(t, "dnci32"))
	case 4:
		return int64(rapid.IntRange(-100000, 100000).Draw(t, "dnci64"))
	default:
		d := dmDec("0").(value.Decimal)
		return bson.NewDecimal128(d.H, d.L)
	}
}

func genDecIncUpdate(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$inc", "$mul"}).Draw(t, "diop")
	path := rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).Draw(t, "dipath")
	return bD(bE(op, bD(bE(path, genDecNumConst(t)))))
}

// TestDiffUpdateArithDecimalRapid: random $inc/$mul with decimal/int/long operands must agree with the
// oracle on nModified and on the stored result bytes. This pins SafeNum::isIdentical's decimal rule:
// decimal cohorts compare by numeric value, but decimal NaN is not identical to itself.
func TestDiffUpdateArithDecimalRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "dndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genDecIncDoc(t, i)
		}
		u := genDecIncUpdate(t)
		var filter bson.D
		var multi, upsert bool
		if rapid.IntRange(0, 3).Draw(t, "dupsert") == 0 {
			filter = bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "dupid")))
			upsert = true
		} else {
			filter = genFilter(t, 3)
			multi = rapid.Bool().Draw(t, "dmulti")
		}
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, upsert)
	})
}

// --- findAndModify differential ---

// famOutcome is the contract-relevant projection of a findAndModify reply: the lastErrorObject fields
// (n, updatedExisting, upserted) and the returned document `value`, or a command-error code.
type famOutcome struct {
	failed          bool
	code            int32
	n               int32
	updatedExisting bson.RawValue
	upserted        bson.RawValue
	value           bson.RawValue
}

func runFindAndModify(t failer, c *mongo.Client, cmd bson.D) famOutcome {
	t.Helper()
	res, code, ok := runCmd(t, c, cmd)
	if !ok {
		return famOutcome{failed: true, code: code}
	}
	leo, _ := res.Lookup("lastErrorObject").DocumentOK()
	out := famOutcome{}
	out.n, _ = bson.Raw(leo).Lookup("n").Int32OK()
	out.updatedExisting = bson.Raw(leo).Lookup("updatedExisting")
	out.upserted = bson.Raw(leo).Lookup("upserted")
	out.value = res.Lookup("value")
	return out
}

func rawValueEqual(a, b bson.RawValue) bool { return a.Type == b.Type && bytes.Equal(a.Value, b.Value) }

func compareFAM(t failer, oracle, moncko famOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("findAndModify success differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.code, moncko.failed, moncko.code)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("findAndModify error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if oracle.n != moncko.n {
		t.Errorf("findAndModify n differs: oracle=%d moncko=%d", oracle.n, moncko.n)
	}
	if !rawValueEqual(oracle.updatedExisting, moncko.updatedExisting) {
		t.Errorf("findAndModify updatedExisting differs: oracle=(type %d) moncko=(type %d)", oracle.updatedExisting.Type, moncko.updatedExisting.Type)
	}
	if !rawValueEqual(oracle.upserted, moncko.upserted) {
		t.Errorf("findAndModify upserted differs: oracle=(type %d %v) moncko=(type %d %v)", oracle.upserted.Type, oracle.upserted, moncko.upserted.Type, moncko.upserted)
	}
	// value is the returned pre-/post-image: a server-constructed document on an update (field order is
	// a non-contract → logical compare), or null/absent (compared by raw value).
	od, ok1 := oracle.value.DocumentOK()
	md, ok2 := moncko.value.DocumentOK()
	if ok1 && ok2 {
		if !docsEqualBySpec(bson.Raw(od), bson.Raw(md), logicalSpec()) {
			t.Errorf("findAndModify value differs:\n oracle: %s\n moncko: %s", bson.Raw(od).String(), bson.Raw(md).String())
		}
	} else if !rawValueEqual(oracle.value, moncko.value) {
		t.Errorf("findAndModify value type differs: oracle=(type %d) moncko=(type %d)", oracle.value.Type, moncko.value.Type)
	}
}

// famSort draws a sort over _id (a unique scalar) so the order is total and the sort-first document
// findAndModify acts on is deterministic — mongod's sort is not stable for ties, so a non-unique sort
// key would leave the chosen document to a tie-break lib choice.
// It still exercises that findAndModify honors the sort field + direction (vs natural order).
func famSort(t *rapid.T) bson.D {
	if rapid.Bool().Draw(t, "famdesc") {
		return bD(bE("_id", -1))
	}
	return bD(bE("_id", 1))
}

// TestDiffFindAndModifyRapid: random findAndModify (remove, or update with new/upsert, over a sort with
// a total order) on a random corpus must agree with the oracle on the reply (lastErrorObject n/
// updatedExisting/upserted + the returned value document) AND on the resulting collection. Reuses
// genFilter (matcher error parity rides through) and genUpdate (the operator/replacement surface).
func TestDiffFindAndModifyRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		withSeededColl(t, b, coll, docs, func() {
			cmd := bD(bE("findAndModify", coll))
			if rapid.IntRange(0, 3).Draw(t, "upsert") == 0 {
				cmd = append(cmd, bE("query", bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid"))))) // _id-pinned upsert → deterministic _id
				cmd = append(cmd, bE("update", genUpdate(t)), bE("upsert", true))
			} else {
				cmd = append(cmd, bE("query", genFilter(t, 3)))
				if rapid.Bool().Draw(t, "remove") {
					cmd = append(cmd, bE("remove", true))
				} else {
					cmd = append(cmd, bE("update", genUpdate(t)))
				}
			}
			if rapid.Bool().Draw(t, "sort") {
				cmd = append(cmd, bE("sort", famSort(t)))
			}
			if rapid.Bool().Draw(t, "new") {
				cmd = append(cmd, bE("new", true))
			}
			compareFAM(t, runFindAndModify(t, b.oracle, cmd), runFindAndModify(t, b.moncko, cmd))
			compareMutationPostState(t,
				"post-findAndModify",
				runFindAllByID(t, b.oracle, coll),
				runFindAllByID(t, b.moncko, coll),
				docs,
				logicalSpec(constructedDocPathsFromFindAndModify(cmd)...),
			)
		})
	})
}

// TestDiffFindAndModifyPipelineRapid: a findAndModify whose `update` is the array (pipeline) form must
// agree with the oracle on the reply (n/updatedExisting/upserted + the returned pre/post-image value)
// AND on the resulting collection — findAndModify routes a pipeline update through the same executor as
// the update command (mongod's update_driver → pipeline_executor.cpp), so this pins that the
// single-document findAndModify path applies it identically (incl. new:true/false and upsert-seed).
// Distinct-key random corpus (genReshapeDoc), like TestDiffUpdatePipelineRapid. The focused
// duplicate-input cases are pinned in TestDiffUpdatePipelineDuplicateInput; the random corpus stays
// distinct-key because duplicate field names are MongoDB-undefined BSON outside those sourced cases.
func TestDiffFindAndModifyPipelineRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		withSeededColl(t, b, coll, docs, func() {
			cmd := bD(bE("findAndModify", coll))
			if rapid.IntRange(0, 3).Draw(t, "upsert") == 0 {
				cmd = append(cmd, bE("query", bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid"))))) // _id-pinned upsert → deterministic _id
				cmd = append(cmd, bE("update", genUpdatePipeline(t)), bE("upsert", true))
			} else {
				cmd = append(cmd, bE("query", genFilter(t, 3)), bE("update", genUpdatePipeline(t)))
			}
			if rapid.Bool().Draw(t, "sort") {
				cmd = append(cmd, bE("sort", famSort(t)))
			}
			if rapid.Bool().Draw(t, "new") {
				cmd = append(cmd, bE("new", true))
			}
			compareFAM(t, runFindAndModify(t, b.oracle, cmd), runFindAndModify(t, b.moncko, cmd))
			compareMutationPostState(t,
				"post-findAndModify",
				runFindAllByID(t, b.oracle, coll),
				runFindAllByID(t, b.moncko, coll),
				docs,
				logicalSpec(constructedDocPathsFromFindAndModify(cmd)...),
			)
		})
	})
}

// --- update array operators ($push/$pop/$addToSet/$pullAll) differential ---
//
// Array ops STORE without computing, so the full value space is fine (no decimal-cohort concern); the
// corpus mixes array fields (the operable case), non-array fields (TypeMismatch/BadValue parity), and
// missing fields ($push/$addToSet create, $pop/$pullAll no-op). Small overlapping int/double/string
// elements exercise $addToSet/$pullAll value-equality (int 1 == double 1.0). The result is compared
// array-order-sensitively (logicalSpec()), pinning append/remove order. $pull, $bit, and the
// $push $slice/$sort/$position modifiers are deferred (loud-unimplemented).

func genArrayElem(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "ael") {
	case 0, 1:
		return int32(rapid.IntRange(0, 3).Draw(t, "aei"))
	case 2:
		return rapid.SampledFrom([]string{"a", "b"}).Draw(t, "aes")
	case 3:
		return float64(rapid.IntRange(0, 3).Draw(t, "aed")) // value-collides with the int elements
	default:
		return nil
	}
}

func genArrayList(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "aln")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genArrayElem(t)
	}
	return a
}

func genArrayDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 4).Draw(t, "afp_"+f) == 0 {
			continue // ~25% missing (exercises create / no-op)
		}
		switch rapid.IntRange(0, 4).Draw(t, "afk_"+f) {
		case 0, 1, 2:
			d = append(d, bE(f, genArrayList(t))) // array — the operable case
		case 3:
			d = append(d, bE(f, int32(rapid.Int32().Draw(t, "asc")))) // non-array scalar → error
		default:
			d = append(d, bE(f, "x")) // non-array string → error
		}
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genArrayUpdate(t *rapid.T) bson.D {
	path := rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "apath")
	switch rapid.IntRange(0, 4).Draw(t, "auop") {
	case 0:
		return bD(bE("$push", bD(bE(path, genArrayElem(t)))))
	case 1:
		return bD(bE("$push", bD(bE(path, bD(bE("$each", genArrayList(t)))))))
	case 2:
		return bD(bE("$pop", bD(bE(path, rapid.SampledFrom([]int32{1, -1}).Draw(t, "apop")))))
	case 3:
		if rapid.Bool().Draw(t, "aeach") {
			return bD(bE("$addToSet", bD(bE(path, bD(bE("$each", genArrayList(t)))))))
		}
		return bD(bE("$addToSet", bD(bE(path, genArrayElem(t)))))
	default:
		return bD(bE("$pullAll", bD(bE(path, genArrayList(t)))))
	}
}

// TestDiffUpdateArrayRapid: random $push/$pop/$addToSet/$pullAll over a random array corpus must agree
// with the oracle on the update outcome (n/nModified/writeErrors — a non-array field is a write error)
// AND on the resulting documents (array order included). rapid shrinks any divergence.
func TestDiffUpdateArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrayDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, genFilter(t, 3), genArrayUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}
