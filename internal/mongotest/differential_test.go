//go:build conformance

package mongotest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// failer is the subset of *testing.T / *rapid.T that the differential primitive needs, so the same
// primitive serves both ordinary and rapid (property-based) tests.
type failer interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

var collSeq atomic.Int64

func freshColl() string { return "diff_" + strconv.FormatInt(collSeq.Add(1), 10) }

// oracleDown latches the first time a backend op returns an infrastructure error (the server is
// unreachable) rather than a genuine reply. Once latched, guardOracle aborts every subsequent op in
// ~0 time, so a dead oracle surfaces in seconds with a clear message instead of stacking 30s
// server-selection timeouts into a -timeout hang (with rapid re-running the property against the
// corpse while it shrinks). It is never reset: the oracle is shared via TestMain, so once it is down
// it stays down for the process.
var oracleDown atomic.Bool

// isServerError reports whether err is a genuine reply from a live server — any error implementing
// mongo.ServerError (CommandError, WriteException, WriteError, …). Anything else (server-selection
// timeout, connection refused, network error, context deadline) means the backend is unreachable:
// infrastructure, not a differential divergence. This is the boundary the differential rests on — a
// pass or a divergence is only ever reported when both backends actually replied.
func isServerError(err error) bool {
	var se mongo.ServerError
	return errors.As(err, &se)
}

// oracleFatal latches oracleDown and aborts the current test, naming the failure as infrastructure so
// a dead oracle is never misread as a moncko divergence.
func oracleFatal(t failer, op string, err error) {
	t.Helper()
	oracleDown.Store(true)
	t.Fatalf("ORACLE DOWN — infrastructure failure, not a moncko divergence: %s: %v", op, err)
}

// guardOracle aborts immediately if the oracle has already proven unreachable, so neither a long run
// nor a rapid shrink re-attempts ops against a dead server.
func guardOracle(t failer) {
	t.Helper()
	if oracleDown.Load() {
		t.Fatalf("ORACLE DOWN — infrastructure failure, not a moncko divergence (latched by an earlier op)")
	}
}

// fatalOp aborts on an op error the differential does not model: a genuine (if unexpected) server
// reply is surfaced as-is, while an infrastructure error latches oracleDown and aborts the run fast.
func fatalOp(t failer, op string, err error) {
	t.Helper()
	if isServerError(err) {
		t.Fatalf("%s: %v", op, err)
	}
	oracleFatal(t, op, err)
}

// findResult is the outcome of a differential find: an ordered document sequence on success, or a
// command-error code on failure. The contract-relevant projection (architecture §5.1) spans the
// error channel too — the two backends must agree on success-vs-failure, then on the documents or the
// code. (Folding the error channel in is what M.3b's eval-erroring operators — $divide-by-zero, type
// mismatches — will need; for M.3 it covers $switch-with-no-matching-branch and the parse errors.)
type findResult struct {
	docs   []bson.Raw
	code   int32
	failed bool
}

// runFind executes a find and projects it to a findResult: the documents, or the command-error code
// if the command (or its cursor) fails. A non-command error (infrastructure) is fatal.
func runFind(t failer, c *mongo.Client, coll string, filter bson.D, opts ...options.Lister[options.FindOptions]) findResult {
	t.Helper()
	guardOracle(t)
	ctx := context.Background()
	cur, err := c.Database("d").Collection(coll).Find(ctx, filter, opts...)
	if err == nil {
		var out []bson.Raw
		if err = cur.All(ctx, &out); err == nil {
			return findResult{docs: out}
		}
	}
	var ce mongo.CommandError
	if errors.As(err, &ce) {
		return findResult{failed: true, code: ce.Code}
	}
	fatalOp(t, "find", err)
	return findResult{}
}

// compareResults asserts the two outcomes are differentially equal: same success-vs-failure, then
// byte-identical documents in order (the cursor envelope is excluded — only the documents are
// compared) or an identical error code. A divergence here is a real moncko↔mongo difference.
func compareResults(t failer, oracle, moncko findResult) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("success/failure differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.code, moncko.failed, moncko.code)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if len(oracle.docs) != len(moncko.docs) {
		t.Errorf("result length differs: oracle=%d moncko=%d", len(oracle.docs), len(moncko.docs))
		return
	}
	for i := range oracle.docs {
		if !bytes.Equal(oracle.docs[i], moncko.docs[i]) {
			t.Errorf("doc %d differs:\n oracle: %s\n moncko: %s", i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

// compareResultsLogical is compareResults with field-order-INSENSITIVE document equality (still
// value-exact and array-order-sensitive). Update results carry server-constructed fields whose order
// mongod itself does not guarantee (a documented non-contract, testing.md §5), so a $set/upsert that
// agrees on every field+value but orders them differently is not a divergence.
func compareResultsLogical(t failer, oracle, moncko findResult) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("success/failure differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.code, moncko.failed, moncko.code)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if len(oracle.docs) != len(moncko.docs) {
		t.Errorf("result length differs: oracle=%d moncko=%d", len(oracle.docs), len(moncko.docs))
		return
	}
	for i := range oracle.docs {
		if !docLogicalEqual(oracle.docs[i], moncko.docs[i]) {
			t.Errorf("doc %d differs (field-order-insensitive):\n oracle: %s\n moncko: %s", i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

// docLogicalEqual reports whether two BSON documents are equal ignoring FIELD ORDER (recursively into
// sub-documents), but value-exact for scalars and array-order-sensitive. BSON permits duplicate field
// names, so values are matched as a multiset per key (and a byte-identical fast path short-circuits the
// common untouched-document case).
func docLogicalEqual(a, b bson.Raw) bool { return docEqualBy(a, b, valLogicalEqual) }

// docApproxEqual is docLogicalEqual with a relative tolerance on double-vs-double scalars (for the
// irrational results of $stdDevPop/$stdDevSamp and the like, whose last-bit rounding is not
// contractually reproducible across mongod's execution engines); every non-double value is exact.
func docApproxEqual(a, b bson.Raw) bool { return docEqualBy(a, b, valApproxEqual) }

// docEqualBy is the shared field-order-insensitive (per-key multiset) document comparison, parameterized
// by the per-value equality used at the leaves. A byte-identical fast path short-circuits the common
// untouched-document case.
func docEqualBy(a, b bson.Raw, valEq func(x, y bson.RawValue) bool) bool {
	if bytes.Equal(a, b) {
		return true
	}
	ae, errA := a.Elements()
	be, errB := b.Elements()
	if errA != nil || errB != nil || len(ae) != len(be) {
		return false
	}
	bm := make(map[string][]bson.RawValue, len(be))
	for _, e := range be {
		bm[e.Key()] = append(bm[e.Key()], e.Value())
	}
	for _, e := range ae {
		cands := bm[e.Key()]
		found := -1
		for i, bv := range cands {
			if valEq(e.Value(), bv) {
				found = i
				break
			}
		}
		if found < 0 {
			return false
		}
		bm[e.Key()] = append(cands[:found], cands[found+1:]...)
	}
	return true
}

func valLogicalEqual(a, b bson.RawValue) bool {
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case bson.TypeEmbeddedDocument:
		ad, _ := a.DocumentOK()
		bd, _ := b.DocumentOK()
		return docLogicalEqual(bson.Raw(ad), bson.Raw(bd))
	case bson.TypeArray:
		aa, _ := a.ArrayOK()
		ba, _ := b.ArrayOK()
		ae, errA := bson.Raw(aa).Elements()
		be, errB := bson.Raw(ba).Elements()
		if errA != nil || errB != nil || len(ae) != len(be) {
			return false
		}
		for i := range ae { // arrays are order-sensitive
			if !valLogicalEqual(ae[i].Value(), be[i].Value()) {
				return false
			}
		}
		return true
	case bson.TypeDouble:
		// A NaN double's bit pattern (sign + payload) is NOT contractual: an aggregation that yields NaN
		// ($sum/$avg/arithmetic over a NaN or Inf+-Inf input) propagates whichever NaN the accumulation
		// happens to encounter first, and mongod does not guarantee $group accumulates in the input
		// order — so two NaN results are logically equal regardless of payload (cf. the $convert NaN
		// precedent). Finite values, ±0, and ±Inf remain byte-exact.
		x, y := a.Double(), b.Double()
		if math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
		return bytes.Equal(a.Value, b.Value)
	default:
		return bytes.Equal(a.Value, b.Value) // value-exact for scalars
	}
}

// valApproxEqual mirrors valLogicalEqual but compares a double against a double with a relative
// tolerance (1e-9), so an irrational accumulation result that differs by a few ULPs between moncko and
// mongod is still equal; NaNs are equal to each other. Every other type is compared exactly, recursing
// through docApproxEqual / arrays so a tolerance applies at any depth.
func valApproxEqual(a, b bson.RawValue) bool {
	if a.Type == bson.TypeDouble && b.Type == bson.TypeDouble {
		x, y := a.Double(), b.Double()
		if x == y { // exact, including matching ±Inf and +0/-0 (where the tolerance below would be NaN/Inf)
			return true
		}
		if math.IsNaN(x) && math.IsNaN(y) {
			return true
		}
		if math.IsInf(x, 0) || math.IsInf(y, 0) {
			return false // a non-matching infinity (incl. +Inf vs -Inf, or Inf vs finite) is a real difference
		}
		return math.Abs(x-y) <= 1e-9*(1+math.Max(math.Abs(x), math.Abs(y)))
	}
	if a.Type != b.Type {
		return false
	}
	switch a.Type {
	case bson.TypeEmbeddedDocument:
		ad, _ := a.DocumentOK()
		bd, _ := b.DocumentOK()
		return docApproxEqual(bson.Raw(ad), bson.Raw(bd))
	case bson.TypeArray:
		aa, _ := a.ArrayOK()
		ba, _ := b.ArrayOK()
		ae, errA := bson.Raw(aa).Elements()
		be, errB := bson.Raw(ba).Elements()
		if errA != nil || errB != nil || len(ae) != len(be) {
			return false
		}
		for i := range ae { // arrays are order-sensitive
			if !valApproxEqual(ae[i].Value(), be[i].Value()) {
				return false
			}
		}
		return true
	default:
		return bytes.Equal(a.Value, b.Value)
	}
}

// compareResultsApprox is compareResultsLogical with a relative tolerance on double scalars
// (docApproxEqual) — for accumulators whose result is irrational ($stdDevPop/$stdDevSamp).
func compareResultsApprox(t failer, oracle, moncko findResult) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("success/failure differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.code, moncko.failed, moncko.code)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if len(oracle.docs) != len(moncko.docs) {
		t.Errorf("result length differs: oracle=%d moncko=%d", len(oracle.docs), len(moncko.docs))
		return
	}
	for i := range oracle.docs {
		if !docApproxEqual(oracle.docs[i], moncko.docs[i]) {
			t.Errorf("doc %d differs (approx):\n oracle: %s\n moncko: %s", i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

// insertBoth inserts docs into coll on both backends.
func insertBoth(t failer, b *backends, coll string, docs []bson.Raw) {
	t.Helper()
	guardOracle(t)
	ctx := context.Background()
	payload := make([]any, len(docs))
	for i, d := range docs {
		payload[i] = d
	}
	if _, err := b.oracle.Database("d").Collection(coll).InsertMany(ctx, payload); err != nil {
		fatalOp(t, "oracle insert", err)
	}
	if _, err := b.moncko.Database("d").Collection(coll).InsertMany(ctx, payload); err != nil {
		fatalOp(t, "moncko insert", err)
	}
}

// seedBoth inserts docs into a fresh collection on both backends and returns its name.
func seedBoth(t failer, b *backends, docs []bson.Raw) string {
	t.Helper()
	coll := freshColl()
	insertBoth(t, b, coll, docs)
	return coll
}

// clearColl empties coll on both backends (deleteMany{}), keeping the collection itself. It lets a
// property run reuse one collection across all checks — so the oracle does not create thousands of
// collections and exhaust its WiredTiger open-file limit (the EMFILE/WT_PANIC at high check counts).
func clearColl(t failer, b *backends, coll string) {
	t.Helper()
	guardOracle(t)
	ctx := context.Background()
	if _, err := b.oracle.Database("d").Collection(coll).DeleteMany(ctx, bson.D{}); err != nil {
		fatalOp(t, "oracle clear", err)
	}
	if _, err := b.moncko.Database("d").Collection(coll).DeleteMany(ctx, bson.D{}); err != nil {
		fatalOp(t, "moncko clear", err)
	}
}

// seedAndCompareIn is the differential primitive for find property runs: clear a caller-owned
// collection, seed docs into it on both backends, run find (with opts) on each, and assert the
// outcomes match (documents byte-exact on success, error code on failure) — composing clearColl +
// insertBoth + runFind + compareResults. Reusing one collection keeps the oracle's collection count at
// one regardless of -rapid.checks.
func seedAndCompareIn(t failer, b *backends, coll string, docs []bson.Raw, filter bson.D, opts ...options.Lister[options.FindOptions]) {
	t.Helper()
	clearColl(t, b, coll)
	insertBoth(t, b, coll, docs)
	compareResults(t, runFind(t, b.oracle, coll, filter, opts...), runFind(t, b.moncko, coll, filter, opts...))
}

// dropColl removes coll from both backends, bounding the oracle's live collection count across a long
// property run. Best-effort: a backend that does not implement drop is harmless here (its store is
// per-test and reclaimed when the test ends).
func dropColl(b *backends, coll string) {
	if oracleDown.Load() {
		return // oracle is gone; skip the best-effort cleanup rather than eat a server-selection timeout
	}
	ctx := context.Background()
	_ = b.oracle.Database("d").Collection(coll).Drop(ctx)
	_ = b.moncko.Database("d").Collection(coll).Drop(ctx)
}

// dropDatabaseBoth removes a whole database from both backends — the cleanup for tests that use a
// dedicated database (listCollections/listDatabases), so they leave nothing accumulating on a shared
// oracle. Best-effort (like dropColl): skipped once the oracle is known down.
func dropDatabaseBoth(b *backends, db string) {
	if oracleDown.Load() {
		return
	}
	ctx := context.Background()
	_ = b.oracle.Database(db).Drop(ctx)
	_ = b.moncko.Database(db).Drop(ctx)
}

// vdoc builds {_id: i, v: val} as raw BSON via the value codec — the corpus element for ordering
// differentials. _id is distinct per element, so it is a deterministic secondary sort key.
func vdoc(i int, val value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(i)))
	d.Set("v", val)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// sortByV sorts by v then _id: the _id tiebreaker makes equal-v documents come back in the same
// order on both backends (sort tie-break is otherwise a lib choice), so a byte-exact sequence
// comparison is valid even across value ties.
var sortByV = options.Find().SetSort(bson.D{{Key: "v", Value: 1}, {Key: "_id", Value: 1}})

// genInsertableScalar generates scalar values that mongo definitely accepts on insert, spanning
// several canonical ranks (NaN/±Inf/-0 and the decimal corners included). Deprecated types
// (Undefined/Symbol/DBPointer) and binary subtype 2 are excluded pending verification of mongo's
// insert acceptance / the codec TODO.
func genInsertableScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "kind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "bool"))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "int32"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "int64"))
	case 4:
		return value.Double(genFloat(t))
	case 5:
		return rapid.SampledFrom(decimalSamples).Draw(t, "decimal")
	case 6:
		return value.Str(genStr(t, "str"))
	case 7:
		return genOID(t)
	case 8:
		return value.Datetime(rapid.Int64().Draw(t, "datetime"))
	case 9:
		tsT := rapid.Uint32().Draw(t, "ts.t")
		tsI := rapid.Uint32().Draw(t, "ts.i")
		if tsT == 0 && tsI == 0 {
			tsI = 1 // a top-level Timestamp(0,0) is server-replaced on insert (non-differentiable, like a generated _id); see TestDiffEmptyTimestamp
		}
		return value.Timestamp{T: tsT, I: tsI}
	case 10:
		return value.MinKey{} // the bottom of the canonical total order
	case 11:
		return value.MaxKey{} // the top of the canonical total order
	default:
		return value.Binary{
			Subtype: rapid.SampledFrom([]byte{0, 1, 3, 4, 5}).Draw(t, "subtype"),
			Data:    rapid.SliceOfN(rapid.Byte(), 0, 8).Draw(t, "bindata"),
		}
	}
}

// TestDiffOrderingRapid: the property-based ordering differential — random cross-rank corpora must
// sort identically on both backends. rapid shrinks any divergence to a minimal corpus.
func TestDiffOrderingRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl() // one reused collection across all checks (see clearColl)
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(2, 12).Draw(t, "n")
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			docs[i] = vdoc(i, genInsertableScalar(t))
		}
		seedAndCompareIn(t, b, coll, docs, bson.D{}, sortByV)
	})
}

// idDoc builds {_id: i} (no v) — the missing-field corpus element.
func idDoc(i int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(i)))
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// bE / bD build a keyed bson element / document, so deeply-nested $expr filters stay readable and
// vet-clean (no unkeyed composite literals).
func bE(k string, v any) bson.E { return bson.E{Key: k, Value: v} }
func bD(es ...bson.E) bson.D {
	if len(es) == 0 {
		return bson.D{} // a non-nil empty document {}, not a nil bson.D (which marshals to null)
	}
	return es
}

// exprD wraps an expression document as a {$expr: …} filter.
func exprD(inner bson.D) bson.D { return bD(bE("$expr", inner)) }

// abDoc builds {_id:id, a, b} as raw BSON via the value codec. A Missing field is a tombstone (the
// field is omitted), so the same call serves the "field absent" corpus rows.
func abDoc(id int, a, b value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("a", a)
	d.Set("b", b)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genInvalidExpr produces a {$expr: …} body that is malformed at PARSE time and so must be rejected
// with the SAME error code on both backends. $expr validation is data-independent (architecture §3 —
// parse IS validation), so each case fails the find command (ok:0) before any document is examined.
// Each strategy emits exactly ONE top-level malformation (so there is a single, deterministic parse
// error to compare) over valid genExpr sub-parts where an operand is needed; genExpr is total and never
// itself parse-errors, so the wrapper's malformation is the sole fault. The eval/optimize-time
// $switch-no-default codes (40066/40069) are data-dependent and are covered on the delete path, not here.
func genInvalidExpr(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 8).Draw(t, "invalid") {
	case 0: // 16020 — a fixed-arity comparison op (exactly 2) given the wrong operand count
		op := rapid.SampledFrom([]string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp"}).Draw(t, "cmpop")
		k := rapid.SampledFrom([]int{0, 1, 3, 4}).Draw(t, "arity")
		args := make(bson.A, k)
		for i := range args {
			args[i] = genExpr(t, 1, nil)
		}
		return exprD(bD(bE(op, args)))
	case 1: // 16020 — $not is exactly 1; an array of 0/2/3 trips arity
		k := rapid.SampledFrom([]int{0, 2, 3}).Draw(t, "notarity")
		args := make(bson.A, k)
		for i := range args {
			args[i] = genExpr(t, 1, nil)
		}
		return exprD(bD(bE("$not", args)))
	case 2: // 168 — an operator name mongo does not register (kept off the real/unimplemented surface)
		op := rapid.SampledFrom([]string{"$nosuchop", "$notanop", "$zzzfake", "$bogusxyz"}).Draw(t, "unkop")
		return exprD(bD(bE(op, genExpr(t, 1, nil))))
	case 3: // 17276 — reference to an undefined user variable
		v := rapid.SampledFrom([]string{"nope", "undef", "missingvar"}).Draw(t, "undef")
		op := rapid.SampledFrom([]string{"$gt", "$lt", "$eq"}).Draw(t, "vop")
		return exprD(bD(bE(op, bson.A{"$$" + v, genExpr(t, 1, nil)})))
	case 4: // 15983 — an expression object with more than one field
		return exprD(bD(bE("$gt", bson.A{1, 2}), bE("$lt", bson.A{3, 4})))
	case 5: // 1257300 — $ifNull with fewer than two arguments
		k := rapid.SampledFrom([]int{0, 1}).Draw(t, "ifnulln")
		args := make(bson.A, k)
		for i := range args {
			args[i] = genExpr(t, 1, nil)
		}
		return exprD(bD(bE("$ifNull", args)))
	case 6: // $cond object form: drop a required key (17080/17081/17082) or add an unknown one (17083)
		switch rapid.IntRange(0, 3).Draw(t, "condbad") {
		case 0:
			return exprD(bD(bE("$cond", bD(bE("then", genExpr(t, 1, nil)), bE("else", genExpr(t, 1, nil)))))) // 17080
		case 1:
			return exprD(bD(bE("$cond", bD(bE("if", genExpr(t, 1, nil)), bE("else", genExpr(t, 1, nil)))))) // 17081
		case 2:
			return exprD(bD(bE("$cond", bD(bE("if", genExpr(t, 1, nil)), bE("then", genExpr(t, 1, nil)))))) // 17082
		default:
			return exprD(bD(bE("$cond", bD(bE("if", genExpr(t, 1, nil)), bE("then", genExpr(t, 1, nil)), bE("else", genExpr(t, 1, nil)), bE("bogus", 1))))) // 17083
		}
	case 7: // $let shape: missing vars (16876) / missing in (16877) / unknown arg (16875) / not object (16874)
		switch rapid.IntRange(0, 3).Draw(t, "letbad") {
		case 0:
			return exprD(bD(bE("$let", bD(bE("in", genExpr(t, 1, nil)))))) // 16876
		case 1:
			return exprD(bD(bE("$let", bD(bE("vars", bD(bE("m", genExpr(t, 1, nil)))))))) // 16877
		case 2:
			return exprD(bD(bE("$let", bD(bE("vars", bD(bE("m", genExpr(t, 1, nil)))), bE("in", genExpr(t, 1, nil)), bE("bogus", 1))))) // 16875
		default:
			return exprD(bD(bE("$let", rapid.SampledFrom([]any{int32(5), "x", true}).Draw(t, "notobj")))) // 16874
		}
	default: // $switch shape: not object (40060) / branches not array (40061) / branch not object (40062) /
		// branch missing case (40064) / branch missing then (40065)
		switch rapid.IntRange(0, 4).Draw(t, "switchbad") {
		case 0:
			return exprD(bD(bE("$switch", rapid.SampledFrom([]any{int32(5), "x", true}).Draw(t, "swnotobj")))) // 40060
		case 1:
			return exprD(bD(bE("$switch", bD(bE("branches", int32(5)))))) // 40061
		case 2:
			return exprD(bD(bE("$switch", bD(bE("branches", bson.A{int32(5)}))))) // 40062
		case 3:
			return exprD(bD(bE("$switch", bD(bE("branches", bson.A{bD(bE("then", genExpr(t, 1, nil)))}))))) // 40064 (no case)
		default:
			return exprD(bD(bE("$switch", bD(bE("branches", bson.A{bD(bE("case", genExpr(t, 1, nil)))}))))) // 40065 (no then)
		}
	}
}

// TestDiffExprErrorsRapid: $expr parse-time validation is data-independent (architecture §3 — parse IS
// validation) and must raise the SAME error code on moncko and the oracle. The generator spans the M.3
// parse-validation surface (arity 16020, unknown-op 168, undefined-var 17276, one-field 15983, $ifNull
// ≥2 1257300, and the $cond/$let/$switch shape codes); both backends must reject every generated body
// with an identical command-error code. rapid shrinks any divergence to a minimal malformed expression.
func TestDiffExprErrorsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := seedBoth(t, b, []bson.Raw{abDoc(1, value.Int32(5), value.Int32(3))}) // non-empty; errors are data-independent
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		body := genInvalidExpr(t) // a {$expr: <malformed>} filter
		o := runFind(t, b.oracle, coll, body)
		m := runFind(t, b.moncko, coll, body)
		if !o.failed || !m.failed { // both must reject it (not silently match-all)
			t.Fatalf("expected both backends to fail: filter=%v oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
				body, o.failed, o.code, m.failed, m.code)
		}
		compareResults(t, o, m) // asserts the codes are equal
	})
}

// --- rapid expr generators (co-designed with the operator set, architecture §5.3) ---

// exprFields is the field namespace shared by the corpus and the expression generator, so the
// generated $a/$b/$c paths resolve to real (sometimes-absent) fields.
var exprFields = []string{"a", "b", "c"}

// genInsertableValue generates a value mongo accepts on insert: a genInsertableScalar, or (within the
// depth bound) an array or document of them. Stays on the insertable/round-trippable image, like
// genInsertableScalar (no deprecated kinds, no binary subtype 2).
func genInsertableValue(t *rapid.T, depth int) value.Value {
	if depth <= 0 || rapid.IntRange(0, 2).Draw(t, "leaf") != 0 {
		return genInsertableScalar(t)
	}
	if rapid.Bool().Draw(t, "arr") {
		n := rapid.IntRange(0, 4).Draw(t, "n")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genInsertableValue(t, depth-1)
		}
		return a
	}
	d := value.NewDocument()
	for range rapid.IntRange(0, 4).Draw(t, "nf") {
		d.Append(genNestedKey(t), genInsertableValue(t, depth-1))
	}
	return d
}

// genNestedKey biases nested-document field names toward x/y — the sub-keys the path ($a.x/$b.y) and
// $elemMatch-object generators target — so those forms actually resolve into the corpus instead of
// only ever exercising the missing-path branch. A random key still appears ~1/3 of the time.
func genNestedKey(t *rapid.T) string {
	if rapid.IntRange(0, 2).Draw(t, "keykind") == 0 {
		return genKey(t)
	}
	return rapid.SampledFrom([]string{"x", "y"}).Draw(t, "xy")
}

// genExprDoc builds {_id, a?, b?, c?} — each of a/b/c is present ~90% of the time (so missing-path
// behaviour is exercised) and holds a random insertable value.
func genExprDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range exprFields {
		if rapid.IntRange(0, 9).Draw(t, "present_"+f) != 0 {
			d.Set(f, genInsertableValue(t, 2))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genConst draws a scalar constant for an expression operand. The deep value-model corners come from
// the corpus (genInsertableValue); constants stay modest — enough to drive comparisons and branches.
func genConst(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "const") {
	case 0:
		return nil
	case 1:
		return rapid.Bool().Draw(t, "cbool")
	case 2:
		return rapid.Int32().Draw(t, "cint32")
	case 3:
		return genFloat(t)
	case 4:
		return rapid.SampledFrom([]string{"", "a", "b", "5", "z"}).Draw(t, "cstr")
	default:
		return int64(rapid.IntRange(-5, 5).Draw(t, "csmall"))
	}
}

// genExprLeaf draws a leaf operand: a field path (incl. a dotted one for the collect traversal), an
// in-scope variable reference, or a constant.
func genExprLeaf(t *rapid.T, vars []string) any {
	switch rapid.IntRange(0, 3).Draw(t, "leafkind") {
	case 0, 1:
		return rapid.SampledFrom([]string{"$a", "$b", "$c", "$a.x", "$b.y"}).Draw(t, "fieldpath")
	case 2:
		if len(vars) > 0 {
			return "$$" + rapid.SampledFrom(vars).Draw(t, "varref")
		}
		return genConst(t)
	default:
		return genConst(t)
	}
}

// genExpr generates a structurally-valid, total aggregation expression over EXACTLY the operators M.3
// implements (§5.3 — the generator spans the supported surface and never beyond it, so a divergence
// is a real bug, not an unimplemented stub). It never produces an eval error: $switch always gets a
// default, and only in-scope variables are referenced. vars are the user variables in lexical scope.
func genExpr(t *rapid.T, depth int, vars []string) any {
	if depth <= 0 || rapid.IntRange(0, 2).Draw(t, "leaf") == 0 {
		return genExprLeaf(t, vars)
	}
	switch rapid.IntRange(0, 10).Draw(t, "op") {
	case 0:
		op := rapid.SampledFrom([]string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte", "$cmp"}).Draw(t, "cmpop")
		return bD(bE(op, bson.A{genExpr(t, depth-1, vars), genExpr(t, depth-1, vars)}))
	case 1:
		return bD(bE("$and", genExprArr(t, depth-1, vars)))
	case 2:
		return bD(bE("$or", genExprArr(t, depth-1, vars)))
	case 3:
		return bD(bE("$not", bson.A{genExpr(t, depth-1, vars)}))
	case 4:
		return bD(bE("$cond", bson.A{genExpr(t, depth-1, vars), genExpr(t, depth-1, vars), genExpr(t, depth-1, vars)}))
	case 5:
		return bD(bE("$cond", bD(
			bE("if", genExpr(t, depth-1, vars)),
			bE("then", genExpr(t, depth-1, vars)),
			bE("else", genExpr(t, depth-1, vars)))))
	case 6:
		n := rapid.IntRange(2, 3).Draw(t, "ifnulln")
		args := make(bson.A, n)
		for i := range args {
			args[i] = genExpr(t, depth-1, vars)
		}
		return bD(bE("$ifNull", args))
	case 7:
		nb := rapid.IntRange(1, 3).Draw(t, "nbranches")
		branches := make(bson.A, nb)
		for i := range branches {
			branches[i] = bD(bE("case", genExpr(t, depth-1, vars)), bE("then", genExpr(t, depth-1, vars)))
		}
		// Always supply a default → the expression never errors at eval (no 40066); this keeps the
		// rapid differential on the value channel. The no-default path is covered by an anchor case.
		return bD(bE("$switch", bD(bE("branches", branches), bE("default", genExpr(t, depth-1, vars)))))
	case 8:
		name := rapid.SampledFrom([]string{"u", "v", "w"}).Draw(t, "varname")
		inner := append(append([]string{}, vars...), name) // body sees the new var; binding value does not
		return bD(bE("$let", bD(
			bE("vars", bD(bE(name, genExpr(t, depth-1, vars)))),
			bE("in", genExpr(t, depth-1, inner)))))
	case 9:
		// $expr as an aggregation expression is the identity wrapper {$expr: X} ≡ X
		// (expression.cpp:parseParenthesisExprObj); threading it through arbitrary positions exercises
		// it across every genExpr consumer (find $expr = classic, $project/$group/$addFields = SBE).
		return bD(bE("$expr", genExpr(t, depth-1, vars)))
	default:
		return bD(bE("$literal", genConst(t)))
	}
}

func genExprArr(t *rapid.T, depth int, vars []string) bson.A {
	n := rapid.IntRange(1, 3).Draw(t, "nargs")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genExpr(t, depth-1, vars)
	}
	return a
}

// TestDiffExprRapid: random well-typed {$expr: …} filters over random corpora must select identical
// documents on moncko and the oracle. The generator spans exactly the implemented operator surface
// (§5.3); rapid shrinks any divergence to a minimal corpus + filter. This drives the value total order
// through the expr layer across wide structure — far past the hand-crafted anchors above.
func TestDiffExprRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl() // one reused collection across all checks (see clearColl)
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		filter := bD(bE("$expr", genExpr(t, 3, nil)))
		seedAndCompareIn(t, b, coll, docs, filter, byID)
	})
}

// TestDiffEmptyTimestamp: a top-level Timestamp(0,0) is a server-generated value — mongod (and now
// moncko) replace it with a cluster timestamp on insert (object_replace_executor.cpp:78). The exact
// value is non-deterministic (each server's own clock), so it is NOT byte-differentiable — like a
// generated _id; the contract both backends honor is that the stored field is no longer Timestamp(0,0).
// A NESTED empty timestamp and an _id empty timestamp are exempt → preserved byte-identically.
func TestDiffEmptyTimestamp(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	tsDoc := func(id int, key string, v value.Value) bson.Raw {
		d := value.NewDocument()
		d.Set("_id", value.Int32(int32(id)))
		d.Set(key, v)
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		return raw
	}
	docs := []bson.Raw{
		tsDoc(1, "ts", value.Timestamp{T: 0, I: 0}),               // top-level empty → replaced on both
		tsDoc(2, "arr", value.Array{value.Timestamp{T: 0, I: 0}}), // nested empty → preserved
		tsDoc(3, "ts", value.Timestamp{T: 0, I: 5}),               // value ≠ 0 → preserved
	}
	coll := seedBoth(t, b, docs)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	read := func(name string, c *mongo.Client) []bson.Raw {
		cur, err := c.Database("d").Collection(coll).Find(ctx, bson.D{}, byID)
		if err != nil {
			t.Fatalf("%s find: %v", name, err)
		}
		var out []bson.Raw
		if err := cur.All(ctx, &out); err != nil {
			t.Fatalf("%s cursor: %v", name, err)
		}
		return out
	}
	o, m := read("oracle", b.oracle), read("moncko", b.moncko)
	if len(o) != 3 || len(m) != 3 {
		t.Fatalf("expected 3 docs, got oracle=%d moncko=%d", len(o), len(m))
	}
	// _id:1 — the top-level empty timestamp must be replaced (non-(0,0)) on BOTH; the value is each
	// server's own clock, so it is asserted, not byte-compared.
	for _, r := range []struct {
		name string
		doc  bson.Raw
	}{{"oracle", o[0]}, {"moncko", m[0]}} {
		tt, ii, ok := r.doc.Lookup("ts").TimestampOK()
		if !ok {
			t.Errorf("%s: _id:1 'ts' is not a timestamp: %s", r.name, r.doc.String())
		} else if tt == 0 && ii == 0 {
			t.Errorf("%s: _id:1 top-level Timestamp(0,0) was not replaced: %s", r.name, r.doc.String())
		}
	}
	// _id:2 (nested empty) and _id:3 (non-empty) — exempt, preserved byte-identically on both.
	for i := 1; i <= 2; i++ {
		if !bytes.Equal(o[i], m[i]) {
			t.Errorf("doc _id:%d differs:\n oracle: %s\n moncko: %s", i+1, o[i].String(), m[i].String())
		}
	}
}

// insertOutcome is the contract-relevant projection of an insert reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with the inserted count and the per-statement write-error codes —
// paralleling deleteOutcome/updateOutcome.
type insertOutcome struct {
	failed   bool
	cmdErr   int32
	n        int32
	errCodes []int32
}

// runInsert sends a raw insert command (so ordered batches and explicit-_id documents the driver
// helpers won't emit can be exercised) and projects the reply, distinguishing a command-level error
// (ok:0), per-statement write errors (ok:1 + writeErrors, e.g. duplicate-_id 11000), and success.
func runInsert(t failer, c *mongo.Client, coll string, docs []bson.Raw, ordered bool) insertOutcome {
	t.Helper()
	guardOracle(t)
	payload := make(bson.A, len(docs))
	for i, d := range docs {
		payload[i] = d
	}
	cmd := bD(bE("insert", coll), bE("documents", payload), bE("ordered", ordered))
	res, err := c.Database("d").RunCommand(context.Background(), cmd).Raw()
	if err != nil {
		var we mongo.WriteException
		if errors.As(err, &we) {
			out := insertOutcome{}
			for _, w := range we.WriteErrors {
				out.errCodes = append(out.errCodes, int32(w.Code))
			}
			return out
		}
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return insertOutcome{failed: true, cmdErr: ce.Code}
		}
		fatalOp(t, "insert", err)
		return insertOutcome{}
	}
	out := insertOutcome{}
	out.n, _ = res.Lookup("n").Int32OK()
	if arr, ok := res.Lookup("writeErrors").ArrayOK(); ok {
		elems, _ := bson.Raw(arr).Elements()
		for _, e := range elems {
			doc, _ := e.Value().DocumentOK()
			if code, ok := bson.Raw(doc).Lookup("code").Int32OK(); ok {
				out.errCodes = append(out.errCodes, code)
			}
		}
	}
	return out
}

func compareInsertOutcome(t failer, oracle, moncko insertOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("insert command success differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr)
		return
	}
	if oracle.failed {
		if oracle.cmdErr != moncko.cmdErr {
			t.Errorf("insert command error code differs: oracle=%d moncko=%d", oracle.cmdErr, moncko.cmdErr)
		}
		return
	}
	if oracle.n != moncko.n {
		t.Errorf("nInserted differs: oracle=%d moncko=%d", oracle.n, moncko.n)
	}
	if !slices.Equal(oracle.errCodes, moncko.errCodes) {
		t.Errorf("insert writeError codes differ: oracle=%v moncko=%v", oracle.errCodes, moncko.errCodes)
	}
}

// TestDiffInsertRapid: a random batch of insertable documents (explicit Int32 _id drawn from a small
// range so intra-batch and cross-batch duplicate-_id collisions occur, plus random insertable-value
// fields) must agree on moncko and the oracle on the insert outcome (inserted count + the per-statement
// 11000 duplicate-key write errors, for both ordered and unordered batches) AND on the resulting stored
// documents byte-exact. This drives the whole value-kind space through the insert→find round-trip
// (byte-fidelity through the server, §5 byteExact) far past the single-field ordering corpus, and pins
// the ordered/unordered duplicate-key semantics. rapid shrinks any divergence to a minimal batch.
func TestDiffInsertRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "id"))))
			for _, f := range []string{"a", "b"} {
				if rapid.Bool().Draw(t, "has_"+f) {
					d.Set(f, genInsertableValue(t, 2))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		ordered := rapid.Bool().Draw(t, "ordered")
		compareInsertOutcome(t, runInsert(t, b.oracle, coll, docs, ordered), runInsert(t, b.moncko, coll, docs, ordered))
		// The surviving stored documents must be byte-identical (passthrough docs; no top-level
		// Timestamp(0,0) is generated, so server replacement never perturbs the bytes).
		compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
	})
}

// deleteOutcome is the contract-relevant projection of a delete reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with the deleted count and the per-statement write-error codes.
type deleteOutcome struct {
	failed   bool
	cmdErr   int32
	n        int32
	errCodes []int32
}

// runDelete sends a raw delete command (so limit/filter shapes the driver helpers won't emit can be
// exercised) and projects the reply. A command-level error (ok:0) is surfaced by the driver; a reply
// with ok:1 may still carry per-statement writeErrors.
func runDelete(t failer, c *mongo.Client, coll string, deletes bson.A, ordered bool) deleteOutcome {
	t.Helper()
	guardOracle(t)
	ctx := context.Background()
	cmd := bD(bE("delete", coll), bE("deletes", deletes), bE("ordered", ordered))
	res, err := c.Database("d").RunCommand(ctx, cmd).Raw()
	if err != nil {
		// A reply carrying per-statement writeErrors (ok:1) surfaces as a WriteException; a command-
		// level failure (ok:0) surfaces as a CommandError. The deleted count on the WriteException path
		// is verified via the resulting-collection compare, not here.
		var we mongo.WriteException
		if errors.As(err, &we) {
			out := deleteOutcome{}
			for _, w := range we.WriteErrors {
				out.errCodes = append(out.errCodes, int32(w.Code))
			}
			return out
		}
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return deleteOutcome{failed: true, cmdErr: ce.Code}
		}
		fatalOp(t, "delete", err)
		return deleteOutcome{}
	}
	out := deleteOutcome{}
	if n, ok := res.Lookup("n").Int32OK(); ok {
		out.n = n
	}
	if arr, ok := res.Lookup("writeErrors").ArrayOK(); ok {
		elems, _ := bson.Raw(arr).Elements()
		for _, e := range elems {
			doc, _ := e.Value().DocumentOK()
			if code, ok := bson.Raw(doc).Lookup("code").Int32OK(); ok {
				out.errCodes = append(out.errCodes, code)
			}
		}
	}
	return out
}

func compareDeleteOutcome(t failer, oracle, moncko deleteOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("delete command success differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr)
		return
	}
	if oracle.failed {
		if oracle.cmdErr != moncko.cmdErr {
			t.Errorf("delete command error code differs: oracle=%d moncko=%d", oracle.cmdErr, moncko.cmdErr)
		}
		return
	}
	if oracle.n != moncko.n {
		t.Errorf("nDeleted differs: oracle=%d moncko=%d", oracle.n, moncko.n)
	}
	if !slices.Equal(oracle.errCodes, moncko.errCodes) {
		t.Errorf("writeError codes differ: oracle=%v moncko=%v", oracle.errCodes, moncko.errCodes)
	}
}

// seedDeleteCompareIn runs a generated delete (one statement) against a reused, freshly-cleared
// collection on both backends and asserts the full outcome (command/write-error parity + deleted count,
// via compareDeleteOutcome) AND the surviving documents match. Reuses runDelete so the matcher surface
// ($nosuchop -> write-error) and the limit validation (limit != 0/1 -> command error) ride the delete path.
func seedDeleteCompareIn(t failer, b *backends, coll string, docs []bson.Raw, deletes bson.A) {
	t.Helper()
	clearColl(t, b, coll)
	insertBoth(t, b, coll, docs)
	compareDeleteOutcome(t, runDelete(t, b.oracle, coll, deletes, true), runDelete(t, b.moncko, coll, deletes, true))
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
}

// TestDiffDeleteRapid: random delete statements (a generated filter; limit 0/1 plus the occasional
// invalid limit) over random corpora must agree on moncko and the oracle on the deleted count, the
// command/write-error code, and the surviving documents. Reuses genFilter, so the whole matcher surface
// rides the delete path; $nosuchop yields write-error parity and an invalid limit yields command-error
// parity for free.
func TestDiffDeleteRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		limit := rapid.SampledFrom([]int{0, 1, 2}).Draw(t, "limit") // 2 is invalid -> command-error parity
		deletes := bson.A{bD(bE("q", genDeleteFilter(t)), bE("limit", limit))}
		seedDeleteCompareIn(t, b, coll, docs, deletes)
	})
}

// genDeleteFilter draws a delete predicate: usually a normal generated filter, occasionally a $expr
// that throws (a $switch with no default). When the case is non-constant it fails 40066 at eval on a
// document its case rejects (partial delete + write error); when the case constant-folds to false it
// fails 40069 at optimize time (whole command fails) — both paths must agree with mongo, so this
// exercises the expression optimizer as well as the partial-delete path.
func genDeleteFilter(t *rapid.T) bson.D {
	if rapid.IntRange(0, 5).Draw(t, "throwexpr") == 0 {
		return bD(bE("$expr", bD(bE("$switch", bD(
			bE("branches", bson.A{bD(bE("case", genExpr(t, 2, nil)), bE("then", true))}))))))
	}
	return genFilter(t, 3)
}

// runCmd runs a command on database "d" and returns its reply (on success) or the command-error code.
func runCmd(t failer, c *mongo.Client, cmd bson.D) (bson.Raw, int32, bool) {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("d").RunCommand(context.Background(), cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nil, ce.Code, false
		}
		fatalOp(t, "runCmd", err)
		return nil, 0, false
	}
	return res, 0, true
}

// TestDiffCreateDrop: create and drop must agree on moncko and the oracle — the drop reply for an
// existing collection ({nIndexesWas, ns, ok}), the no-op success for a nonexistent one ({ok}),
// idempotent create, and that drop empties the collection.
// collState is one value of the target-state dimension a create/drop case is enumerated over: the
// collection is absent, exists-but-empty, or exists-with-documents. Crossing this dimension (rather than
// hand-picking representative cases) is what keeps the enumeration complete over the modeled state.
type collState int

const (
	collAbsent collState = iota
	collEmpty
	collWithDocs
)

func (s collState) String() string {
	return [...]string{"absent", "empty", "withDocs"}[s]
}

// setupCollState brings coll on BOTH backends into the given state via the wire (create / create+insert),
// so the create/drop case under test runs against an identical starting point on each.
func setupCollState(t *testing.T, b *backends, coll string, s collState) {
	switch s {
	case collEmpty:
		if _, _, ook := runCmd(t, b.oracle, bD(bE("create", coll))); !ook {
			t.Fatalf("setup: oracle create %q failed", coll)
		}
		if _, _, mok := runCmd(t, b.moncko, bD(bE("create", coll))); !mok {
			t.Fatalf("setup: moncko create %q failed", coll)
		}
	case collWithDocs:
		insertBoth(t, b, coll, []bson.Raw{vdoc(1, value.Int32(1)), vdoc(2, value.Int32(2))})
	}
}

// TestDiffCreateDrop enumerates create and drop over the full target-state dimension {absent, empty,
// withDocs} rather than hand-picked examples, so the discrete create/drop semantics are covered
// completely without a churning state machine: create is idempotent on an existing collection and drop
// distinguishes existing (reply {nIndexesWas, ns, ok}) from absent ({ok}). Both backends must agree on
// the reply and on the resulting (always-empty) collection.
func TestDiffCreateDrop(t *testing.T) {
	b := dialBackends(t)

	createBoth := func(coll string) {
		_, oc, ook := runCmd(t, b.oracle, bD(bE("create", coll)))
		_, mc, mok := runCmd(t, b.moncko, bD(bE("create", coll)))
		if ook != mok || oc != mc {
			t.Errorf("create %q: oracle ok=%v code=%d, moncko ok=%v code=%d", coll, ook, oc, mok, mc)
		}
	}
	// dropBoth compares the full drop outcome: success/failure, and (on success) ns and nIndexesWas
	// with both their value and BSON type.
	dropBoth := func(coll string) {
		o, oc, ook := runCmd(t, b.oracle, bD(bE("drop", coll)))
		m, mc, mok := runCmd(t, b.moncko, bD(bE("drop", coll)))
		if ook != mok || oc != mc {
			t.Errorf("drop %q: oracle ok=%v code=%d, moncko ok=%v code=%d", coll, ook, oc, mok, mc)
			return
		}
		if !ook {
			return
		}
		if ons, _ := o.Lookup("ns").StringValueOK(); ons != mustStr(m.Lookup("ns")) {
			t.Errorf("drop %q ns differs: oracle=%q moncko=%q", coll, ons, mustStr(m.Lookup("ns")))
		}
		oi, mi := o.Lookup("nIndexesWas"), m.Lookup("nIndexesWas")
		if oi.Type != mi.Type || !bytes.Equal(oi.Value, mi.Value) {
			t.Errorf("drop %q nIndexesWas differs: oracle=(type %d) moncko=(type %d)", coll, oi.Type, mi.Type)
		}
	}

	for _, s := range []collState{collAbsent, collEmpty, collWithDocs} {
		t.Run("create/"+s.String(), func(t *testing.T) {
			c := freshColl()
			defer dropColl(b, c)
			setupCollState(t, b, c, s)
			createBoth(c) // absent → creates; existing → idempotent ok:1 (mongod makes create on an existing collection a no-op success)
		})
		t.Run("drop/"+s.String(), func(t *testing.T) {
			c := freshColl()
			defer dropColl(b, c)
			setupCollState(t, b, c, s)
			dropBoth(c) // existing → {nIndexesWas, ns, ok}; absent → {ok}
			compareResults(t, runFind(t, b.oracle, c, bson.D{}), runFind(t, b.moncko, c, bson.D{}))
		})
	}
}

func mustStr(rv bson.RawValue) string { s, _ := rv.StringValueOK(); return s }

// TestDiffUnknownField: strict commands must reject an unknown top-level field identically (mongod's
// IDLUnknownField, 40415), while hello/isMaster (strict:false) tolerate it. Pure differential
// agreement — both backends must give the same ok/code — so it pins both the rejection and the
// deliberate handshake leniency without hardcoding which is which.
func TestDiffUnknownField(t *testing.T) {
	b := dialBackends(t)
	coll := seedBoth(t, b, []bson.Raw{vdoc(1, value.Int32(1))})
	defer dropColl(b, coll)
	cases := map[string]bson.D{
		"find":     bD(bE("find", coll), bE("nosuchfield", 1)),
		"count":    bD(bE("count", coll), bE("nosuchfield", 1)),
		"distinct": bD(bE("distinct", coll), bE("key", "a"), bE("nosuchfield", 1)),
		"insert":   bD(bE("insert", coll), bE("nosuchfield", 1), bE("documents", bson.A{bD(bE("x", 1))})),
		"delete":   bD(bE("delete", coll), bE("nosuchfield", 1), bE("deletes", bson.A{bD(bE("q", bD()), bE("limit", 1))})),
		"create":   bD(bE("create", freshColl()), bE("nosuchfield", 1)),
		"drop":     bD(bE("drop", coll), bE("nosuchfield", 1)),
		"ping":     bD(bE("ping", 1), bE("nosuchfield", 1)),
		"hello":    bD(bE("hello", 1), bE("nosuchfield", 1)),    // strict:false → tolerated on both
		"isMaster": bD(bE("isMaster", 1), bE("nosuchfield", 1)), // strict:false → tolerated on both
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			_, oc, ook := runCmd(t, b.oracle, cmd)
			_, mc, mok := runCmd(t, b.moncko, cmd)
			if ook != mok || oc != mc {
				t.Errorf("%s unknown-field: oracle ok=%v code=%d, moncko ok=%v code=%d", name, ook, oc, mok, mc)
			}
		})
	}
}

// TestDiffRename enumerates renameCollection over the FULL cross-product of the state dimensions
// mongod's command branches on — srcExists × dstExists × sameNs × dropTarget — rather than hand-picked
// examples. The dimensions are grounded in rename_collection{_cmd}.cpp's validation order: the command
// handler rejects sameNs (rename-to-self) with IllegalOperation 20 BEFORE the catalog source-existence
// check (26), then target-exists-without-dropTarget is NamespaceExists 48, and dropTarget replaces.
// Crossing sameNs as a dimension is exactly what makes the rename-to-self case impossible to forget. For
// each combination both backends must agree on the reply (ok/code) and on the resulting documents in
// both namespaces. It is an admin command whose arguments are full namespaces.
func TestDiffRename(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	admin := func(c *mongo.Client, cmd bson.D) (int32, bool) {
		err := c.Database("admin").RunCommand(ctx, cmd).Err()
		if err == nil {
			return 0, true
		}
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return ce.Code, false
		}
		t.Fatalf("rename: %v", err)
		return 0, false
	}

	for _, srcExists := range []bool{false, true} {
		for _, dstExists := range []bool{false, true} {
			for _, sameNs := range []bool{false, true} {
				for _, dropTarget := range []bool{false, true} {
					// sameNs collapses dst into src (one collection), so dstExists must equal srcExists;
					// skip the contradictory setups rather than build an impossible state.
					if sameNs && dstExists != srcExists {
						continue
					}
					name := fmt.Sprintf("src=%v/dst=%v/same=%v/drop=%v", srcExists, dstExists, sameNs, dropTarget)
					t.Run(name, func(t *testing.T) {
						src := freshColl()
						dst := src
						if !sameNs {
							dst = freshColl()
						}
						defer dropColl(b, src)
						defer dropColl(b, dst)
						if srcExists {
							insertBoth(t, b, src, []bson.Raw{vdoc(1, value.Int32(1))})
						}
						if dstExists && !sameNs {
							insertBoth(t, b, dst, []bson.Raw{vdoc(9, value.Int32(9))})
						}
						cmd := bD(bE("renameCollection", "d."+src), bE("to", "d."+dst), bE("dropTarget", dropTarget))
						oc, ook := admin(b.oracle, cmd)
						mc, mok := admin(b.moncko, cmd)
						if ook != mok || oc != mc {
							t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", name, ook, oc, mok, mc)
						}
						// The resulting documents in both namespaces must match regardless of outcome (a moved/
						// replaced target, or both namespaces untouched after a rejected rename).
						compareResults(t, runFind(t, b.oracle, dst, bD(), byID), runFind(t, b.moncko, dst, bD(), byID))
						if !sameNs {
							compareResults(t, runFind(t, b.oracle, src, bD(), byID), runFind(t, b.moncko, src, bD(), byID))
						}
					})
				}
			}
		}
	}
}

// TestDiffDropDatabase: dropDatabase removes a database (its reply, and the absence of every
// collection's documents afterward) identically on both backends. Each subtest uses a dedicated
// database so it does not disturb "d". Covers a single collection, multiple collections (all dropped),
// an absent database (idempotent), and a re-drop (idempotent).
func TestDiffDropDatabase(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	seed := func(t *testing.T, db string, colls ...string) {
		for _, c := range colls {
			if _, err := b.oracle.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
				t.Fatalf("oracle seed %s.%s: %v", db, c, err)
			}
			if _, err := b.moncko.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
				t.Fatalf("moncko seed %s.%s: %v", db, c, err)
			}
		}
	}
	drop := func(c *mongo.Client, db string) (bool, int32) {
		err := c.Database(db).RunCommand(ctx, bD(bE("dropDatabase", 1))).Err()
		if err == nil {
			return true, 0
		}
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return false, ce.Code
		}
		t.Fatalf("dropDatabase %s: %v", db, err)
		return false, 0
	}
	count := func(c *mongo.Client, db, coll string) int {
		cur, err := c.Database(db).Collection(coll).Find(ctx, bson.D{})
		if err != nil {
			t.Fatalf("find %s.%s: %v", db, coll, err)
		}
		var out []bson.Raw
		if err := cur.All(ctx, &out); err != nil {
			t.Fatalf("cursor: %v", err)
		}
		return len(out)
	}
	// dropAndVerify drops db on both backends, asserts the replies agree, and asserts every named
	// collection is empty on both afterward.
	dropAndVerify := func(t *testing.T, db string, colls ...string) {
		oo, oc := drop(b.oracle, db)
		mo, mc := drop(b.moncko, db)
		if oo != mo || oc != mc {
			t.Errorf("dropDatabase %s: oracle ok=%v code=%d, moncko ok=%v code=%d", db, oo, oc, mo, mc)
		}
		for _, coll := range colls {
			if o, m := count(b.oracle, db, coll), count(b.moncko, db, coll); o != m || o != 0 {
				t.Errorf("after dropDatabase %s, %s docs remain: oracle=%d moncko=%d", db, coll, o, m)
			}
		}
	}

	t.Run("single-collection", func(t *testing.T) {
		db := "ddb_" + freshColl()
		defer dropDatabaseBoth(b, db)
		seed(t, db, "c")
		dropAndVerify(t, db, "c")
	})
	t.Run("multiple-collections", func(t *testing.T) {
		db := "ddb_" + freshColl()
		defer dropDatabaseBoth(b, db)
		seed(t, db, "a", "b", "c")
		dropAndVerify(t, db, "a", "b", "c")
	})
	t.Run("absent-database", func(t *testing.T) {
		dropAndVerify(t, "ddb_"+freshColl()) // never created → idempotent {ok} on both
	})
	t.Run("idempotent-redrop", func(t *testing.T) {
		db := "ddb_" + freshColl()
		defer dropDatabaseBoth(b, db)
		seed(t, db, "c")
		dropAndVerify(t, db, "c")
		dropAndVerify(t, db, "c") // dropping the now-absent database is still ok
	})
}

// TestDiffListCollections: listCollections must report the same collection name set on moncko and the
// oracle (order and the server-generated uuid are excluded). Uses a dedicated database so the set is
// exactly the created collections. Covers full, nameOnly, and a name filter.
func TestDiffListCollections(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	db := "lc_" + freshColl()
	defer dropDatabaseBoth(b, db)
	for _, c := range []string{"alpha", "beta", "gamma"} {
		if _, err := b.oracle.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("oracle seed %s: %v", c, err)
		}
		if _, err := b.moncko.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("moncko seed %s: %v", c, err)
		}
	}
	names := func(c *mongo.Client, cmd bson.D) []string {
		res, err := c.Database(db).RunCommand(ctx, cmd).Raw()
		if err != nil {
			t.Fatalf("listCollections: %v", err)
		}
		cur, _ := res.Lookup("cursor").DocumentOK()
		fb, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
		elems, _ := bson.Raw(fb).Elements()
		out := make([]string, 0, len(elems))
		for _, e := range elems {
			ed, _ := e.Value().DocumentOK()
			n, _ := bson.Raw(ed).Lookup("name").StringValueOK()
			out = append(out, n)
		}
		slices.Sort(out)
		return out
	}
	cases := map[string]bson.D{
		"full":              bD(bE("listCollections", 1)),
		"nameOnly":          bD(bE("listCollections", 1), bE("nameOnly", true)),
		"nameFilter":        bD(bE("listCollections", 1), bE("filter", bD(bE("name", "beta"))), bE("nameOnly", true)),
		"nameFilterNoMatch": bD(bE("listCollections", 1), bE("filter", bD(bE("name", "nonesuch"))), bE("nameOnly", true)),
	}
	for name, cmd := range cases {
		t.Run(name, func(t *testing.T) {
			if o, m := names(b.oracle, cmd), names(b.moncko, cmd); !slices.Equal(o, m) {
				t.Errorf("collection names differ: oracle=%v moncko=%v", o, m)
			}
		})
	}
}

// TestDiffListDatabases: the system databases (admin/config/local) and any freshly-created user
// database must appear in listDatabases on BOTH backends — moncko pre-creates the system databases so
// the name set matches mongod's. (The full set is compared by containment, since the oracle and moncko
// accumulate the same user databases across the suite; sizeOnDisk/empty are environment state.) Covers
// the nameOnly and full forms (same name set) and the absence of a never-created database.
func TestDiffListDatabases(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	dbs := []string{"lda_" + freshColl(), "ldb_" + freshColl()}
	for _, db := range dbs {
		defer dropDatabaseBoth(b, db)
	}
	for _, db := range dbs {
		if _, err := b.oracle.Database(db).Collection("c").InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("oracle seed %s: %v", db, err)
		}
		if _, err := b.moncko.Database(db).Collection("c").InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("moncko seed %s: %v", db, err)
		}
	}
	dbNames := func(c *mongo.Client, nameOnly bool) []string {
		res, err := c.Database("admin").RunCommand(ctx, bD(bE("listDatabases", 1), bE("nameOnly", nameOnly))).Raw()
		if err != nil {
			t.Fatalf("listDatabases: %v", err)
		}
		arr, _ := res.Lookup("databases").ArrayOK()
		elems, _ := bson.Raw(arr).Elements()
		out := make([]string, 0, len(elems))
		for _, e := range elems {
			ed, _ := e.Value().DocumentOK()
			n, _ := bson.Raw(ed).Lookup("name").StringValueOK()
			out = append(out, n)
		}
		return out
	}
	check := func(t *testing.T, nameOnly bool) {
		o, m := dbNames(b.oracle, nameOnly), dbNames(b.moncko, nameOnly)
		for _, db := range append([]string{"admin", "config", "local"}, dbs...) {
			if !slices.Contains(o, db) {
				t.Errorf("oracle listDatabases missing %q (got %v)", db, o)
			}
			if !slices.Contains(m, db) {
				t.Errorf("moncko listDatabases missing %q (got %v)", db, m)
			}
		}
		absent := "ldz_" + freshColl() // never created → must be listed by neither backend
		if slices.Contains(o, absent) || slices.Contains(m, absent) {
			t.Errorf("never-created db %q listed: oracle=%v moncko=%v", absent, slices.Contains(o, absent), slices.Contains(m, absent))
		}
	}
	t.Run("nameOnly", func(t *testing.T) { check(t, true) })
	t.Run("full", func(t *testing.T) { check(t, false) }) // full form lists the same name set
}

// updateOutcome is the contract-relevant projection of an update reply: a command-level failure (ok:0)
// with its code, or success (ok:1) with n/nModified, whether an upsert occurred, and the per-statement
// write-error codes.
type updateOutcome struct {
	failed   bool
	cmdErr   int32
	n, nMod  int32
	upserted bool
	errCodes []int32
}

// runUpdate sends a raw update command and projects the reply, distinguishing a command-level error
// (ok:0), per-statement write errors (ok:1 + writeErrors), and success — paralleling runDelete.
func runUpdate(t failer, c *mongo.Client, coll string, updates bson.A) updateOutcome {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("d").RunCommand(context.Background(), bD(bE("update", coll), bE("updates", updates))).Raw()
	if err != nil {
		var we mongo.WriteException
		if errors.As(err, &we) {
			out := updateOutcome{}
			for _, w := range we.WriteErrors {
				out.errCodes = append(out.errCodes, int32(w.Code))
			}
			return out
		}
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return updateOutcome{failed: true, cmdErr: ce.Code}
		}
		fatalOp(t, "update", err)
		return updateOutcome{}
	}
	out := updateOutcome{}
	out.n, _ = res.Lookup("n").Int32OK()
	out.nMod, _ = res.Lookup("nModified").Int32OK()
	_, out.upserted = res.Lookup("upserted").ArrayOK()
	if arr, ok := res.Lookup("writeErrors").ArrayOK(); ok {
		elems, _ := bson.Raw(arr).Elements()
		for _, e := range elems {
			doc, _ := e.Value().DocumentOK()
			if code, ok := bson.Raw(doc).Lookup("code").Int32OK(); ok {
				out.errCodes = append(out.errCodes, code)
			}
		}
	}
	return out
}

func compareUpdateOutcome(t failer, oracle, moncko updateOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("update command success differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
			oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr)
		return
	}
	if oracle.failed {
		if oracle.cmdErr != moncko.cmdErr {
			t.Errorf("update command error code differs: oracle=%d moncko=%d", oracle.cmdErr, moncko.cmdErr)
		}
		return
	}
	if oracle.n != moncko.n || oracle.nMod != moncko.nMod || oracle.upserted != moncko.upserted {
		t.Errorf("update result differs: oracle(n=%d,nMod=%d,ups=%v) moncko(n=%d,nMod=%d,ups=%v)",
			oracle.n, oracle.nMod, oracle.upserted, moncko.n, moncko.nMod, moncko.upserted)
	}
	if !slices.Equal(oracle.errCodes, moncko.errCodes) {
		t.Errorf("update writeError codes differ: oracle=%v moncko=%v", oracle.errCodes, moncko.errCodes)
	}
}

// seedUpdateCompareIn runs one generated update against a reused, freshly-cleared collection on both
// backends and asserts the full outcome (command/write-error parity, n/nModified/upserted) AND the
// resulting collection match.
func seedUpdateCompareIn(t failer, b *backends, coll string, docs []bson.Raw, filter bson.D, u any, multi, upsert bool) {
	t.Helper()
	clearColl(t, b, coll)
	insertBoth(t, b, coll, docs)
	updates := bson.A{bD(bE("q", filter), bE("u", u), bE("multi", multi), bE("upsert", upsert))}
	compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, updates), runUpdate(t, b.moncko, coll, updates))
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	// Field-order-insensitive: an update's $set/upsert-constructed documents have a non-contractual field
	// order (testing.md §5); values and array order are still exact.
	compareResultsLogical(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
}

// --- rapid update generator: the U.1a operator surface ($set/$unset/$min/$max/$rename) and the
// replacement form, over the corpus fields (a divergence is a real bug, never an unimplemented stub). ---

var updateFields = []string{"a", "b", "c"}

func genUpdatePath(t *rapid.T) string {
	return rapid.SampledFrom([]string{"a", "b", "c", "a.x", "b.y", "c.d"}).Draw(t, "upath")
}

func genUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 6).Draw(t, "uop") {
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
	default: // multi-operator: $set + $setOnInsert on distinct fields ($setOnInsert applies only on upsert-insert).
		pair := rapid.SampledFrom([][2]string{{"a", "b"}, {"b", "c"}, {"a", "c"}, {"c", "a"}, {"b", "a"}}).Draw(t, "soipair")
		return bD(bE("$set", bD(bE(pair[0], genConst(t)))), bE("$setOnInsert", bD(bE(pair[1], genConst(t)))))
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
			// Upsert with an _id-pinned filter so an inserted document has a deterministic _id (a general
			// filter would make mongo synthesize a random ObjectID — non-differentiable). upid may or may
			// not match the corpus (_id 0..n-1), exercising both upsert-update and upsert-insert.
			filter = bD(bE("_id", rapid.IntRange(0, 12).Draw(t, "upid")))
			upsert = true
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
			k := rapid.IntRange(1, 2).Draw(t, "punsetn")
			arr := make(bson.A, k)
			for i := range arr {
				arr[i] = rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).Draw(t, "punsetf")
			}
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
	n := rapid.IntRange(1, 3).Draw(t, "pn")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genUpdatePipelineStage(t)
	}
	return a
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

// TestDiffUpdatePipelineIdImmutable pins the _id rules of a pipeline-style update (object_replace_
// executor.cpp): the original _id is kept when the output omits it, restated _id (same value) is a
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
// document_diff_serialization.cpp DocumentSubDiffNode::addChild, the SERVER-76934 fix): a pipeline
// update whose output document carries a duplicate field name at one level cannot be expressed as a v2
// delta and is rejected. The corpus stays distinct-key (duplicate field names in the INPUT are
// MongoDB-undefined — see TestDiffUpdatePipelineRapid); the duplicate is introduced only in the OUTPUT,
// via a $literal object (a bare object literal cannot carry duplicate keys), which is the well-defined
// case mongod's own pipeline_executor_test.cpp covers. Each case asserts error-code parity against the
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
		if got.failed != want.failed || got.cmdErr != want.cmdErr || got.n != want.n || got.nMod != want.nMod || got.upserted != want.upserted || !slices.Equal(got.errCodes, want.errCodes) {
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
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{nestedTailDup()},
		},
		{
			name:     "dotted_set_then_unset_rejects_tail_duplicate_deletes",
			doc:      nestedTailDup(),
			u:        bson.A{bD(bE("$set", bD(bE("b.y", int32(0))))), bD(bE("$unset", "b.x"))},
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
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
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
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
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
			wantDocs: []bson.Raw{topDupBeforeSurvivor()},
		},
		{
			name:     "top_level_tail_duplicate_deletes_reject",
			doc:      topTailDup(),
			u:        bson.A{bD(bE("$unset", "a"))},
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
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
			want:     updateOutcome{errCodes: []int32{dupFieldCode}},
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
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			insertBoth(t, b, coll, []bson.Raw{c.doc})
			updates := bson.A{bD(bE("q", bD(bE("_id", int32(0)))), bE("u", c.u), bE("multi", false), bE("upsert", false))}
			oracle := runUpdate(t, b.oracle, coll, updates)
			moncko := runUpdate(t, b.moncko, coll, updates)
			assertOutcome(c.name, "oracle", oracle, c.want)
			assertOutcome(c.name, "moncko", moncko, c.want)
			compareUpdateOutcome(t, oracle, moncko)
			ofind := runFind(t, b.oracle, coll, bD(), byID)
			mfind := runFind(t, b.moncko, coll, bD(), byID)
			assertDocs(c.name, "oracle", ofind, c.wantDocs)
			assertDocs(c.name, "moncko", mfind, c.wantDocs)
			compareResults(t, ofind, mfind)
		})
	}
}

// --- rapid matcher generator (architecture §5.3): a filter over the corpus fields, spanning the
// implemented match operators + an occasional invalid one (error parity by differential agreement). ---

func genConstArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 3).Draw(t, "narr")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genConst(t)
	}
	return a
}

// matcherRegexPatterns: RE2-valid patterns biased to hit the corpus strings (genStr = [a-zA-Z0-9 ]).
// Kept valid-only so the matcher differential stays on the match channel (invalid-regex error-code
// parity is exercised separately).
var matcherRegexPatterns = []string{"^a", "b", "[0-9]", "x.*", "5", "a.c", "[a-z]+", "", ".*", "z$"}

// genRegexLiteral draws a BSON regex literal (the /pat/opts form) for the $in/$all/$not paths.
func genRegexLiteral(t *rapid.T) bson.Regex {
	return bson.Regex{
		Pattern: rapid.SampledFrom(matcherRegexPatterns).Draw(t, "relit"),
		Options: rapid.SampledFrom([]string{"", "i", "m", "s"}).Draw(t, "relitopts"),
	}
}

// genInArray draws an $in/$nin list whose elements are constants and (occasionally) regex literals —
// a regex element matches string elements by pattern (mongo: InMatchExpression::_regexes).
func genInArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 3).Draw(t, "ninarr")
	a := make(bson.A, n)
	for i := range a {
		if rapid.IntRange(0, 2).Draw(t, "inregex") == 0 {
			a[i] = genRegexLiteral(t)
		} else {
			a[i] = genConst(t)
		}
	}
	return a
}

// genElemMatchBody draws a $elemMatch argument: object form (a sub-predicate on an element field x/y,
// exercising document descent) or value form (operators applied to the element directly).
func genElemMatchBody(t *rapid.T) bson.D {
	if rapid.Bool().Draw(t, "emobj") {
		f := rapid.SampledFrom([]string{"x", "y"}).Draw(t, "emfield")
		if rapid.Bool().Draw(t, "emeq") {
			return bD(bE(f, genConst(t)))
		}
		op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq", "$ne"}).Draw(t, "emsubop")
		return bD(bE(f, bD(bE(op, genConst(t)))))
	}
	return genElemValueBody(t)
}

// genAllArray draws a $all argument array, spanning the three faithful shapes (expression_parser.cpp:
// 1508): the $elemMatch-keyed mode (every element {$elemMatch:…}); the value/regex mode (constants,
// regex literals, bare {k:v} objects → equality); and two invalid shapes for error-code parity — a
// $elemMatch element mixed with a non-$elemMatch one ("$all/$elemMatch has to be consistent"), and a
// $-operator object element ("no $ expressions in $all").
func genAllArray(t *rapid.T) bson.A {
	switch rapid.IntRange(0, 4).Draw(t, "allmode") {
	case 0:
		n := rapid.IntRange(1, 2).Draw(t, "allemn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = bD(bE("$elemMatch", genElemMatchBody(t)))
		}
		return a
	case 1:
		// inconsistent: a leading $elemMatch element followed by a non-$elemMatch one.
		return bson.A{bD(bE("$elemMatch", genElemMatchBody(t))), genConst(t)}
	case 2:
		// a path-accepting-keyword object element → "no $ expressions in $all".
		switch rapid.IntRange(0, 2).Draw(t, "allbad") {
		case 0:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$eq", "$gte", "$lte"}).Draw(t, "allbadcmp")
			return bson.A{bD(bE(op, genConst(t)))}
		case 1:
			return bson.A{bD(bE("$in", genConstArray(t)))}
		default:
			// $elemMatch NOT first (a leading scalar selects value/regex mode), so it is read as a
			// forbidden operator object, not as $elemMatch mode.
			return bson.A{genConst(t), bD(bE("$elemMatch", genElemMatchBody(t)))}
		}
	default:
		// value/regex mode: constants, regex literals, and bare {k:v} objects (equality).
		n := rapid.IntRange(0, 3).Draw(t, "allvn")
		a := make(bson.A, n)
		for i := range a {
			switch rapid.IntRange(0, 3).Draw(t, "allelem") {
			case 0:
				a[i] = genRegexLiteral(t)
			case 1:
				a[i] = bD(bE(rapid.SampledFrom([]string{"x", "y"}).Draw(t, "allbk"), genConst(t)))
			default:
				a[i] = genConst(t)
			}
		}
		return a
	}
}

// genElemValueBody builds a $elemMatch value-form body — operators applied directly to each array
// element. Spans comparisons plus the per-element forms $exists and $not (object body, multi-op body,
// and regex literal), occasionally ANDing a comparison with one of them (distinct keys) to exercise
// the per-element conjunction.
func genElemValueBody(t *rapid.T) bson.D {
	pred := func() bson.E {
		switch rapid.IntRange(0, 5).Draw(t, "emvkind") {
		case 0:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq", "$ne"}).Draw(t, "emvcmp")
			return bE(op, genConst(t))
		case 1:
			return bE("$exists", rapid.Bool().Draw(t, "emvexists"))
		case 2:
			op := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte", "$eq"}).Draw(t, "emvnotop")
			return bE("$not", bD(bE(op, genConst(t)))) // $not: {$op: c} per element
		case 3:
			// $not with a two-operator body → NOT(AND(...)) per element.
			return bE("$not", bD(
				bE("$gte", genConst(t)),
				bE("$lte", genConst(t))))
		case 4:
			return bE("$not", genRegexLiteral(t)) // $not: /re/ per element
		default:
			return bE("$regex", rapid.SampledFrom(matcherRegexPatterns).Draw(t, "emvre"))
		}
	}
	if rapid.Bool().Draw(t, "emvcombo") {
		// A comparison ANDed with $exists or $not — guaranteed-distinct keys.
		cmp := rapid.SampledFrom([]string{"$gt", "$lt", "$gte", "$lte"}).Draw(t, "emvcombocmp")
		if rapid.Bool().Draw(t, "emvcomboexists") {
			return bD(bE(cmp, genConst(t)), bE("$exists", rapid.Bool().Draw(t, "emvcomboex")))
		}
		nop := rapid.SampledFrom([]string{"$gt", "$lt", "$eq"}).Draw(t, "emvcombonot")
		return bD(bE(cmp, genConst(t)), bE("$not", bD(bE(nop, genConst(t)))))
	}
	return bD(pred())
}

// genFieldPredicate generates the right-hand side of a {field: …} clause: an equality value or one of
// the path/array operators.
func genFieldPredicate(t *rapid.T) any {
	switch rapid.IntRange(0, 13).Draw(t, "pred") {
	case 0:
		return genConst(t) // equality
	case 1:
		op := rapid.SampledFrom([]string{"$eq", "$ne", "$gt", "$gte", "$lt", "$lte"}).Draw(t, "cmpop")
		return bD(bE(op, genConst(t)))
	case 2:
		return bD(bE("$in", genInArray(t)))
	case 3:
		return bD(bE("$nin", genInArray(t)))
	case 4:
		return bD(bE("$exists", rapid.Bool().Draw(t, "exists")))
	case 5:
		return bD(bE("$type", rapid.SampledFrom([]any{"string", "double", "int", "long", "bool", "array", "object", "null", "number", "date"}).Draw(t, "type")))
	case 6:
		return bD(bE("$size", rapid.IntRange(0, 5).Draw(t, "size")))
	case 7:
		return bD(bE("$mod", bson.A{rapid.IntRange(1, 5).Draw(t, "modd"), rapid.IntRange(0, 4).Draw(t, "modr")}))
	case 8:
		return bD(bE("$all", genAllArray(t)))
	case 9:
		return bD(bE("$elemMatch", genElemMatchBody(t)))
	case 10:
		if rapid.Bool().Draw(t, "notregex") {
			return bD(bE("$not", genRegexLiteral(t))) // {$not: /re/} — negate the regex match
		}
		return bD(bE("$not", bD(bE(rapid.SampledFrom([]string{"$gt", "$lt", "$eq", "$in"}).Draw(t, "notop"), genConst(t)))))
	case 11:
		re := bD(bE("$regex", rapid.SampledFrom([]any{"^a", "b", "[0-9]", "x.*", "5"}).Draw(t, "re")))
		if opts := rapid.SampledFrom([]string{"", "i", "m", "s"}).Draw(t, "reopts"); opts != "" {
			re = append(re, bE("$options", opts))
		}
		return re
	case 12:
		op := rapid.SampledFrom([]string{"$bitsAllSet", "$bitsAnySet", "$bitsAllClear", "$bitsAnyClear"}).Draw(t, "bitsop")
		if rapid.Bool().Draw(t, "bitsmask") {
			return bD(bE(op, rapid.IntRange(0, 255).Draw(t, "bitsmaskv"))) // numeric bitmask
		}
		n := rapid.IntRange(0, 4).Draw(t, "nbits")
		pos := make(bson.A, n)
		for i := range pos {
			pos[i] = rapid.IntRange(0, 63).Draw(t, "bitpos") // bit positions in [0,63]
		}
		return bD(bE(op, pos))
	default:
		return bD(bE("$nosuchop", 1)) // invalid operator → both backends must error with the same code
	}
}

// genFilter generates a match filter over the corpus fields (a/b/c/a.x), spanning logical operators,
// $expr, and the field predicates. vars depth bounds the nesting.
func genFilter(t *rapid.T, depth int) bson.D {
	if depth > 0 && rapid.IntRange(0, 3).Draw(t, "logical") == 0 {
		op := rapid.SampledFrom([]string{"$and", "$or", "$nor"}).Draw(t, "logop")
		n := rapid.IntRange(1, 3).Draw(t, "nclauses")
		clauses := make(bson.A, n)
		for i := range clauses {
			clauses[i] = genFilter(t, depth-1)
		}
		return bD(bE(op, clauses))
	}
	if rapid.IntRange(0, 6).Draw(t, "exprclause") == 0 {
		return bD(bE("$expr", genExpr(t, 2, nil)))
	}
	field := rapid.SampledFrom([]string{"a", "b", "c", "a.x"}).Draw(t, "field")
	return bD(bE(field, genFieldPredicate(t)))
}

// TestDiffFindRapid: random match filters over random corpora must select identical documents on
// moncko and the oracle — the property-based differential for the matcher (M.1/M.2). The generator
// spans the operator surface and occasionally emits an invalid operator, so byte-exact result parity
// AND error-code parity are both checked by agreement. rapid shrinks any divergence.
func TestDiffFindRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		seedAndCompareIn(t, b, coll, docs, genFilter(t, 3), byID)
	})
}

// TestDiffCountRapid: the count command must agree with the oracle on the matching-document count for a
// random filter over a random corpus, across random skip/limit (incl. negative limit, which mongod
// treats by absolute value — countParseLimit). Reuses genFilter, so the matcher surface (and its
// invalid-operator error parity) rides the count path; the {n} reply field is compared by BSON type +
// bytes so the int32-when-it-fits reply type is pinned, not just the magnitude.
func TestDiffCountRapid(t *testing.T) {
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
		q := genFilter(t, 3)
		skip := rapid.IntRange(0, 3).Draw(t, "skip")
		limit := rapid.IntRange(-3, 3).Draw(t, "limit") // negative exercises the abs-value rule
		cmd := bD(bE("count", coll), bE("query", q), bE("skip", skip), bE("limit", limit))
		oRes, oc, ook := runCmd(t, b.oracle, cmd)
		mRes, mc, mok := runCmd(t, b.moncko, cmd)
		if ook != mok || oc != mc {
			t.Fatalf("count success/code differs: filter=%v skip=%d limit=%d oracle ok=%v code=%d, moncko ok=%v code=%d",
				q, skip, limit, ook, oc, mok, mc)
		}
		if !ook {
			return
		}
		on, mn := oRes.Lookup("n"), mRes.Lookup("n")
		if on.Type != mn.Type || !bytes.Equal(on.Value, mn.Value) {
			t.Errorf("count n differs: filter=%v skip=%d limit=%d oracle=(type %d, %v) moncko=(type %d, %v)",
				q, skip, limit, on.Type, on, mn.Type, mn)
		}
	})
}

// runDistinct runs the distinct command and projects it: the decoded distinct values on success, or the
// command-error code on failure.
func runDistinct(t failer, c *mongo.Client, coll, key string, q bson.D) (failed bool, code int32, vals []value.Value) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("distinct", coll), bE("key", key), bE("query", q)))
	if !ok {
		return true, code, nil
	}
	arr, _ := res.Lookup("values").ArrayOK()
	elems, _ := bson.Raw(arr).Elements()
	vals = make([]value.Value, 0, len(elems))
	for _, e := range elems {
		v, err := value.Decode(e.Value())
		if err != nil {
			t.Fatalf("decode distinct value: %v", err)
		}
		vals = append(vals, v)
	}
	return false, 0, vals
}

// TestDiffDistinctRapid: the distinct command must agree with the oracle on the set of distinct values
// of a key path over the documents matching a random filter — across scalar, array (expanded), and
// dotted-into-array (a.x/b.y) keys. The values are compared as a SET under value equality (each side
// sorted by the canonical order, then element-wise value.Compare==0): mongod's distinct deduplicates by
// value (1 and 1.0 collapse) and the specific numeric REPRESENTATION it keeps is collection-scan-order
// dependent (a documented non-contract), so the contractual projection is the value set, not the bytes.
// Reuses genFilter, so the matcher's error parity rides the distinct path too.
func TestDiffDistinctRapid(t *testing.T) {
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
		key := rapid.SampledFrom([]string{"a", "b", "c", "a.x", "b.y", "_id"}).Draw(t, "key")
		var q bson.D
		if rapid.Bool().Draw(t, "filtered") {
			q = genFilter(t, 2)
		} else {
			q = bD()
		}
		of, oc, ov := runDistinct(t, b.oracle, coll, key, q)
		mf, mc, mv := runDistinct(t, b.moncko, coll, key, q)
		if of != mf || (of && oc != mc) {
			t.Fatalf("distinct key=%q filter=%v success/code differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
				key, q, of, oc, mf, mc)
		}
		if of {
			return
		}
		slices.SortStableFunc(ov, value.Compare)
		slices.SortStableFunc(mv, value.Compare)
		if len(ov) != len(mv) {
			t.Errorf("distinct key=%q filter=%v value count differs: oracle=%d %v moncko=%d %v", key, q, len(ov), ov, len(mv), mv)
			return
		}
		for i := range ov {
			if value.Compare(ov[i], mv[i]) != 0 {
				t.Errorf("distinct key=%q filter=%v value %d differs: oracle=%v moncko=%v", key, q, i, ov[i], mv[i])
			}
		}
	})
}

// --- driver-shape parity ($count via CountDocuments, ReplaceOne, Distinct, index helpers) ---

// runCountDocuments drives the driver's CountDocuments helper — which is an aggregation
// [{$match}, {$skip?}, {$limit?}, {$group:{_id:1, n:{$sum:1}}}] pipeline, NOT the count command — and
// projects the count, or the command-error code on failure.
func runCountDocuments(t failer, c *mongo.Client, coll string, filter bson.D, skip, limit int64) (failed bool, code int32, n int64) {
	t.Helper()
	guardOracle(t)
	opt := options.Count()
	if skip > 0 {
		opt.SetSkip(skip)
	}
	if limit > 0 {
		opt.SetLimit(limit)
	}
	n, err := c.Database("d").Collection(coll).CountDocuments(context.Background(), filter, opt)
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return true, ce.Code, 0
		}
		fatalOp(t, "countDocuments", err)
	}
	return false, 0, n
}

// TestDiffCountDocumentsRapid: the driver's CountDocuments (an aggregate $match→$group{_id:1,
// n:{$sum:1}} shape, with optional $skip/$limit) must agree with the oracle on the count, or on the
// command-error code for an invalid filter. This exercises the aggregate count path the driver emits,
// distinct from the raw count command (TestDiffCountRapid), including mongod's SBE missing-vs-MinKey
// comparison quirk on this shape.
func TestDiffCountDocumentsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				docs[i] = genExprDoc(t, i)
			}
			insertBoth(t, b, coll, docs)
		}
		q := genFilter(t, 3)
		skip := int64(rapid.IntRange(0, 4).Draw(t, "skip"))
		limit := int64(rapid.IntRange(0, 6).Draw(t, "limit")) // 0 → no limit
		of, oc, on := runCountDocuments(t, b.oracle, coll, q, skip, limit)
		mf, mc, mn := runCountDocuments(t, b.moncko, coll, q, skip, limit)
		if of != mf || (of && oc != mc) {
			t.Fatalf("countDocuments success/code differs: filter=%v skip=%d limit=%d oracle=(failed=%v,code=%d) moncko=(failed=%v,code=%d)",
				q, skip, limit, of, oc, mf, mc)
		}
		if !of && on != mn {
			t.Errorf("countDocuments n differs: filter=%v skip=%d limit=%d oracle=%d moncko=%d", q, skip, limit, on, mn)
		}
	})
}

func TestDiffCountDocumentsSBEMissingMinKey(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	d := value.NewDocument()
	d.Set("_id", value.Int32(0))
	d.Set("m", value.MinKey{})
	raw, err := d.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	insertBoth(t, b, coll, []bson.Raw{raw})
	filter := bD(bE("$expr", bD(bE("$lt", bson.A{"$a", "$m"}))))
	of, oc, on := runCountDocuments(t, b.oracle, coll, filter, 0, 0)
	mf, mc, mn := runCountDocuments(t, b.moncko, coll, filter, 0, 0)
	if of != mf || oc != mc || on != mn || on != 1 {
		t.Fatalf("countDocuments SBE missing/MinKey differs: oracle=(failed=%v,code=%d,n=%d) moncko=(failed=%v,code=%d,n=%d)", of, oc, on, mf, mc, mn)
	}
}

// replaceResult is the contract-relevant projection of a driver ReplaceOne reply.
type replaceResult struct {
	failed                      bool
	code                        int32
	matched, modified, upserted int64
	upsertedID                  string
}

// driverReplaceOne drives the driver's ReplaceOne helper (a single-document replacement update — the
// wire shape the driver emits for ReplaceOne, with optional upsert) and projects the UpdateResult.
func driverReplaceOne(t failer, c *mongo.Client, coll string, filter, replacement bson.D, upsert bool) replaceResult {
	t.Helper()
	guardOracle(t)
	opt := options.Replace()
	if upsert {
		opt.SetUpsert(true)
	}
	res, err := c.Database("d").Collection(coll).ReplaceOne(context.Background(), filter, replacement, opt)
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return replaceResult{failed: true, code: ce.Code}
		}
		var we mongo.WriteException
		if errors.As(err, &we) && len(we.WriteErrors) > 0 {
			return replaceResult{failed: true, code: int32(we.WriteErrors[0].Code)}
		}
		fatalOp(t, "replaceOne", err)
	}
	out := replaceResult{matched: res.MatchedCount, modified: res.ModifiedCount, upserted: res.UpsertedCount}
	if res.UpsertedID != nil {
		out.upsertedID = fmt.Sprintf("%v", res.UpsertedID)
	}
	return out
}

// driverDistinctSet drives the driver's Distinct helper and returns the value set (canonical-sorted).
func driverDistinctSet(t failer, c *mongo.Client, coll, key string) []value.Value {
	t.Helper()
	guardOracle(t)
	raw, err := c.Database("d").Collection(coll).Distinct(context.Background(), key, bD()).Raw()
	if err != nil {
		fatalOp(t, "distinct", err)
	}
	elems, _ := bson.Raw(raw).Elements()
	out := make([]value.Value, 0, len(elems))
	for _, e := range elems {
		v, derr := value.Decode(e.Value())
		if derr != nil {
			t.Fatalf("decode distinct value: %v", derr)
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, value.Compare)
	return out
}

// TestDiffDriverShapes confirms the exact command shapes the Go driver's high-level helpers emit —
// ReplaceOne (replacement update), Distinct (over nested/array fields), and the index helpers
// (CreateOne incl. unique / List / DropOne) — produce identical results on moncko and the oracle.
// The underlying semantics are also covered by the raw-command differentials; this pins the driver
// encodings end-to-end. The index subtest reuses one collection (DDL churn — testing.md §7).
func TestDiffDriverShapes(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})

	t.Run("ReplaceOne", func(t *testing.T) {
		coll := seedBoth(t, b, []bson.Raw{
			abDoc(1, value.Int32(10), value.Str("x")),
			abDoc(2, value.Int32(20), value.Str("y")),
		})
		defer dropColl(b, coll)
		cases := []struct {
			name        string
			filter, rep bson.D
			upsert      bool
		}{
			{"match", bD(bE("_id", int32(1))), bD(bE("a", int32(99))), false},
			{"nomatch", bD(bE("_id", int32(77))), bD(bE("a", int32(1))), false},
			{"upsert-insert", bD(bE("_id", int32(5))), bD(bE("a", int32(7))), true},
			{"upsert-match", bD(bE("_id", int32(2))), bD(bE("a", int32(8))), true},
		}
		for _, c := range cases {
			o := driverReplaceOne(t, b.oracle, coll, c.filter, c.rep, c.upsert)
			m := driverReplaceOne(t, b.moncko, coll, c.filter, c.rep, c.upsert)
			if o != m {
				t.Errorf("%s: ReplaceOne result differs: oracle=%+v moncko=%+v", c.name, o, m)
			}
		}
		compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
	})

	t.Run("Distinct", func(t *testing.T) {
		mk := func(id int, a value.Value, arr value.Array) bson.Raw {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(id)))
			d.Set("a", a)
			d.Set("arr", arr)
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			return raw
		}
		sub := func(x int32) *value.Document { d := value.NewDocument(); d.Set("x", value.Int32(x)); return d }
		coll := seedBoth(t, b, []bson.Raw{
			mk(1, sub(1), value.Array{value.Int32(1), value.Int32(2)}),
			mk(2, sub(2), value.Array{value.Int32(2), value.Int32(3)}),
			mk(3, sub(1), value.Array{value.Int32(1)}),
		})
		defer dropColl(b, coll)
		for _, key := range []string{"a", "a.x", "arr", "_id"} {
			ov, mv := driverDistinctSet(t, b.oracle, coll, key), driverDistinctSet(t, b.moncko, coll, key)
			if len(ov) != len(mv) {
				t.Errorf("Distinct key=%q count differs: oracle=%v moncko=%v", key, ov, mv)
				continue
			}
			for i := range ov {
				if value.Compare(ov[i], mv[i]) != 0 {
					t.Errorf("Distinct key=%q value %d differs: oracle=%v moncko=%v", key, i, ov[i], mv[i])
				}
			}
		}
	})

	t.Run("Indexes", func(t *testing.T) {
		coll := freshColl()
		insertBoth(t, b, coll, []bson.Raw{abDoc(1, value.Int32(1), value.Int32(2))})
		defer dropColl(b, coll)
		models := []mongo.IndexModel{
			{Keys: bson.D{{Key: "a", Value: 1}}},
			{Keys: bson.D{{Key: "a", Value: 1}, {Key: "b", Value: -1}}},
			{Keys: bson.D{{Key: "u", Value: 1}}, Options: options.Index().SetUnique(true)},
		}
		// CreateOne: the generated index names must match.
		for _, mdl := range models {
			on, oerr := b.oracle.Database("d").Collection(coll).Indexes().CreateOne(ctx, mdl)
			mn, merr := b.moncko.Database("d").Collection(coll).Indexes().CreateOne(ctx, mdl)
			if (oerr == nil) != (merr == nil) {
				t.Fatalf("CreateOne %v: error parity differs: oracle=%v moncko=%v", mdl.Keys, oerr, merr)
			}
			if on != mn {
				t.Errorf("CreateOne %v: name differs: oracle=%q moncko=%q", mdl.Keys, on, mn)
			}
		}
		// List: the index spec set (name → spec) must match.
		listSpecs := func(c *mongo.Client) map[string]bson.Raw {
			cur, err := c.Database("d").Collection(coll).Indexes().List(ctx)
			if err != nil {
				fatalOp(t, "listIndexes", err)
			}
			var specs []bson.Raw
			if err := cur.All(ctx, &specs); err != nil {
				fatalOp(t, "listIndexes cursor", err)
			}
			m := make(map[string]bson.Raw, len(specs))
			for _, s := range specs {
				name, _ := s.Lookup("name").StringValueOK()
				m[name] = s
			}
			return m
		}
		om, mm := listSpecs(b.oracle), listSpecs(b.moncko)
		if len(om) != len(mm) {
			t.Errorf("List: index count differs: oracle=%d moncko=%d", len(om), len(mm))
		}
		for name, os := range om {
			ms, ok := mm[name]
			if !ok {
				t.Errorf("List: index %q on oracle, absent on moncko", name)
				continue
			}
			if !docLogicalEqual(os, ms) {
				t.Errorf("List: spec %q differs:\n oracle: %s\n moncko: %s", name, os.String(), ms.String())
			}
		}
		// DropOne: dropping by name must succeed on both.
		for _, name := range []string{"a_1", "u_1"} {
			oerr := b.oracle.Database("d").Collection(coll).Indexes().DropOne(ctx, name)
			merr := b.moncko.Database("d").Collection(coll).Indexes().DropOne(ctx, name)
			if (oerr == nil) != (merr == nil) {
				t.Errorf("DropOne %q: error parity differs: oracle=%v moncko=%v", name, oerr, merr)
			}
		}
		if len(listSpecs(b.oracle)) != len(listSpecs(b.moncko)) {
			t.Errorf("post-drop index count differs")
		}
	})
}

// --- arithmetic ($add/$subtract/$multiply/$divide/$mod) differential ---
//
// A dedicated corpus + generator spanning the full numeric surface: int32/int64/double (overflow and
// Int->Long->Double promotion), decimal128 (incl. NaN/±Inf), and dates (date arithmetic in $add/
// $subtract), plus non-numeric (string/bool) and null operands to pin type-mismatch and null-
// propagation parity. The arithmetic result TYPE/representation is not yet observable (no $project), so
// this drives the arithmetic through $expr comparisons (value + error parity); the int/long/double
// result-type rendering and the decimal value are additionally pinned by the value-layer unit tests.

// genArithScalar draws an arithmetic corpus field value: full-range int32/int64/double (rich overflow
// and Int->Long->Double promotion), decimal128 (incl. NaN/±Inf via decimalSamples) and dates (date
// arithmetic), plus occasional non-numeric (string/bool) and null operands.
func genArithScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "akind") {
	case 0, 1, 2:
		return value.Int32(rapid.Int32().Draw(t, "ai32"))
	case 3, 4:
		return value.Int64(rapid.Int64().Draw(t, "ai64"))
	case 5, 6:
		return value.Double(genFloat(t))
	case 7, 8:
		return rapid.SampledFrom(decimalSamples).Draw(t, "adec")
	case 9:
		return value.Datetime(rapid.Int64Range(-1<<40, 1<<40).Draw(t, "adate"))
	case 10:
		return value.Str(rapid.SampledFrom([]string{"x", "5", ""}).Draw(t, "astr"))
	case 11:
		return value.Bool(rapid.Bool().Draw(t, "abool"))
	default:
		return value.Null{}
	}
}

func genArithDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range []string{"a", "b", "c"} {
		if rapid.IntRange(0, 9).Draw(t, "ap_"+f) != 0 { // ~90% present, exercises missing-operand null too
			d.Set(f, genArithScalar(t))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genArithConst draws a numeric constant operand; 0 appears so $divide/$mod-by-zero is exercised
// (constant-folded at optimize → parse-time error; both backends must agree), and decimal constants
// drive constant-folded decimal arithmetic.
func genArithConst(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "aconst") {
	case 0:
		return rapid.Int32().Draw(t, "ci32")
	case 1:
		return int64(rapid.Int64().Draw(t, "ci64"))
	case 2:
		return genFloat(t)
	case 3:
		return int32(0)
	case 4:
		d := rapid.SampledFrom(decimalSamples).Draw(t, "cdec").(value.Decimal)
		return bson.NewDecimal128(d.H, d.L)
	default:
		return rapid.SampledFrom([]int32{0, 1, 2, -1, 7}).Draw(t, "csmall")
	}
}

func genArithArr(t *rapid.T, depth, lo, hi int) bson.A {
	n := rapid.IntRange(lo, hi).Draw(t, "an")
	a := make(bson.A, n)
	for i := range a {
		a[i] = genArith(t, depth)
	}
	return a
}

// genArith generates a structurally-valid arithmetic expression over EXACTLY the implemented operators
// ($add/$multiply variadic; $subtract/$divide/$mod binary), with leaves of field paths ($a/$b/$c) or
// numeric constants. It can error at eval (divide/mod by zero, a non-numeric field) — that error parity
// is part of the contract.
func genArith(t *rapid.T, depth int) any {
	if depth <= 0 || rapid.IntRange(0, 2).Draw(t, "aleaf") == 0 {
		if rapid.Bool().Draw(t, "afield") {
			return rapid.SampledFrom([]string{"$a", "$b", "$c"}).Draw(t, "afp")
		}
		return genArithConst(t)
	}
	switch rapid.IntRange(0, 4).Draw(t, "aop") {
	case 0:
		return bD(bE("$add", genArithArr(t, depth-1, 1, 3)))
	case 1:
		return bD(bE("$multiply", genArithArr(t, depth-1, 1, 3)))
	case 2:
		return bD(bE("$subtract", genArithArr(t, depth-1, 2, 2)))
	case 3:
		return bD(bE("$divide", genArithArr(t, depth-1, 2, 2)))
	default:
		return bD(bE("$mod", genArithArr(t, depth-1, 2, 2)))
	}
}

// TestDiffArithmeticRapid: random arithmetic expressions compared via $expr over a random numeric corpus
// must select identical documents on moncko and the oracle (value parity), and when an operand makes the
// arithmetic raise (divide/mod by zero → BadValue/16610, non-numeric → TypeMismatch/16611) both backends
// must fail with the same code (error parity). rapid shrinks any divergence to a minimal corpus + expr.
func TestDiffArithmeticRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArithDoc(t, i)
		}
		cmp := rapid.SampledFrom([]string{"$eq", "$ne", "$lt", "$lte", "$gt", "$gte"}).Draw(t, "cmp")
		filter := exprD(bD(bE(cmp, bson.A{genArith(t, 3), genArith(t, 3)})))
		seedAndCompareIn(t, b, coll, docs, filter, byID)
	})
}

// --- decimal arithmetic BYTE-fidelity differential ($add/$subtract/$multiply/$divide over decimals) ---

// genDecArithNum draws a decimal128 (incl. decimal NaN/±Inf, which encode canonically) or an int/long
// (exact coercion). Doubles are deliberately EXCLUDED from the byte test: mongod's double→decimal
// coercion assigns a non-contractual NaN payload (Intel BID) and uses a 15-digit cohort, so double⊕
// decimal byte-fidelity isn't a clean contract — its VALUE is covered by TestDiffArithmeticRapid.
func genDecArithNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "dk") {
	case 0, 1, 2:
		return rapid.SampledFrom(decimalSamples).Draw(t, "dad")
	case 3:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "dai")))
	default:
		return value.Int64(int64(rapid.IntRange(-100000, 100000).Draw(t, "dal")))
	}
}

// TestDiffDecimalArithBytesRapid: a $project computing $add/$subtract/$multiply/$divide/$mod where at least
// one operand is a decimal must produce a BYTE-IDENTICAL decimal result on moncko and the oracle — the
// IEEE cohort (coefficient AND exponent), not just the value. This is the decimal-update-bytes win from
// the ericlagergren backend (which preserves mongod's Intel-BID result cohort for +,-,*,/) plus the
// source-grounded bid128_fmod cohort encoder for $mod. A leading $sort fixes the stream so a divide/mod
// by zero error code is deterministic.
func TestDiffDecimalArithBytesRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("a", genDecArithNum(t))
			// b is always a decimal, so every op promotes to a decimal result (byte-comparable).
			d.Set("b", rapid.SampledFrom(decimalSamples).Draw(t, "bdec"))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$add", "$subtract", "$multiply", "$divide", "$mod"}).Draw(t, "dop")
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, bson.A{"$a", "$b"})))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- math operators ($abs/$ceil/$floor/$sqrt/$exp/$ln/$log10/$log/$pow) differential ---

// genMathNum draws an int32/int64/double for a math operand (NO decimal — decimal math is loud-
// unimplemented, docs/issues/decimal-math-ops.md). It spans the edges: int32/int64 min/max (int64 min
// trips $abs's 28680), NaN/±Inf/-0/fractional doubles, and small positive values (a clean $ln/$log
// domain) plus negatives (which trip $sqrt 28714 / the log positivity codes).
func genMathNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "mk") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-100, 100).Draw(t, "mi")))
	case 1:
		return value.Int32(math.MinInt32)
	case 2:
		return value.Int64(int64(rapid.IntRange(-100, 100).Draw(t, "ml")))
	case 3:
		return value.Int64(math.MinInt64) // $abs → 28680
	case 4:
		return value.Int64(math.MaxInt64)
	case 5:
		return value.Double(genFloat(t)) // incl NaN/±Inf/-0
	case 6:
		return value.Double(float64(rapid.IntRange(-50, 50).Draw(t, "mf")) + 0.5)
	case 7:
		return value.Double(float64(rapid.IntRange(1, 20).Draw(t, "mp"))) // positive
	default:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "ms")))
	}
}

// genMathField draws a math-corpus field: numeric, null, missing, or a non-numeric string (→ 28765).
func genMathField(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0:
		return nil, false // missing
	case 1:
		return value.Null{}, true
	case 2:
		return value.Str(rapid.SampledFrom([]string{"x", "5"}).Draw(t, label+"s")), true // non-numeric
	default:
		return genMathNum(t), true
	}
}

func genMathDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v, ok := genMathField(t, "n"); ok {
		d.Set("n", v)
	}
	if v, ok := genMathField(t, "m"); ok {
		d.Set("m", v)
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genMathSpecExact draws an EXACT math op: $abs/$ceil/$floor (type-preserving, no rounding) or $sqrt
// (IEEE correctly-rounded, same on Go and C++). Results are byte-identical, compared with
// compareResultsLogical.
func genMathSpecExact(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "meop") {
	case 0:
		return bD(bE("r", bD(bE("$abs", "$n"))))
	case 1:
		return bD(bE("r", bD(bE("$ceil", "$n"))))
	case 2:
		return bD(bE("r", bD(bE("$floor", "$n"))))
	default:
		return bD(bE("r", bD(bE("$sqrt", "$n"))))
	}
}

// genMathSpecTranscendental draws a libm transcendental: $exp/$ln/$log10/$log/$pow. These are NOT
// correctly-rounded by IEEE, so Go's math and C++'s libm can differ in the last ULP — compared within a
// relative tolerance.
func genMathSpecTranscendental(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 4).Draw(t, "mtop") {
	case 0:
		return bD(bE("r", bD(bE("$exp", "$n"))))
	case 1:
		return bD(bE("r", bD(bE("$ln", "$n"))))
	case 2:
		return bD(bE("r", bD(bE("$log10", "$n"))))
	case 3:
		return bD(bE("r", bD(bE("$log", bson.A{"$n", "$m"}))))
	default:
		return bD(bE("r", bD(bE("$pow", bson.A{"$n", "$m"}))))
	}
}

// TestDiffMathRapid: a random TRANSCENDENTAL math expression ($exp/$ln/$log10/$log/$pow) over
// int/long/double operands must agree with the oracle on the result within a double tolerance (libm vs Go
// math are not correctly-rounded, so the last ULP can differ), or on the argument/domain error code
// (28765/28766/28761/28762-28764). A leading $sort fixes the stream so a content-dependent error code is
// deterministic. Decimal is excluded (decimal-math-ops.md). The exact ops ($abs/$ceil/$floor/$sqrt) are
// byte-exact and split into TestDiffMathExactRapid.
func TestDiffMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genMathDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genMathSpecTranscendental(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsApprox(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffMathExactRapid: $abs/$ceil/$floor (type-preserving, no rounding) and $sqrt (IEEE
// correctly-rounded) must agree with the oracle BYTE-EXACTLY (compareResultsLogical), or on the
// argument/domain error code ($abs's 28680 on INT_MIN/LLONG_MIN, $sqrt's 28714 on a negative,
// $abs/$ceil/$floor/$sqrt's 28765 on a non-numeric). The corpus and error structure are shared with
// TestDiffMathRapid.
func TestDiffMathExactRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genMathDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genMathSpecExact(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- trigonometric operators differential ---

// genTrigField draws a trig-corpus field. Doubles are CURATED (domain boundaries ±1/1, ±Inf, NaN, -0,
// and a few moderate values) rather than arbitrary: arbitrary large doubles diverge between libm and
// Go math via argument reduction (sin/cos) or near asymptotes (tan), which is not a correctness gap.
// Decimal is excluded (decimal-math-ops.md). null/missing/non-numeric exercise the null and 28765 paths.
func genTrigField(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 6).Draw(t, label) {
	case 0:
		return nil, false // missing
	case 1:
		return value.Null{}, true
	case 2:
		return value.Str("x"), true // non-numeric → 28765
	case 3:
		return value.Double(rapid.SampledFrom([]float64{
			math.Inf(1), math.Inf(-1), math.NaN(), math.Copysign(0, -1),
			-2.5, -1.5, -1, -0.5, 0, 0.5, 1, 1.5, 2.5, 10,
		}).Draw(t, label+"d")), true
	case 4:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, label+"i"))), true
	default:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, label+"l"))), true
	}
}

func genTrigDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	if v, ok := genTrigField(t, "n"); ok {
		d.Set("n", v)
	}
	if v, ok := genTrigField(t, "m"); ok {
		d.Set("m", v)
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func genTrigSpec(t *rapid.T) bson.D {
	if rapid.IntRange(0, 9).Draw(t, "isatan2") == 0 {
		return bD(bE("r", bD(bE("$atan2", bson.A{"$n", "$m"}))))
	}
	op := rapid.SampledFrom([]string{
		"$sin", "$cos", "$tan", "$asin", "$acos", "$atan", "$atanh", "$acosh",
		"$sinh", "$cosh", "$tanh", "$asinh", "$degreesToRadians", "$radiansToDegrees",
	}).Draw(t, "top")
	return bD(bE("r", bD(bE(op, "$n"))))
}

// TestDiffTrigRapid: a random trig expression over int/long/double operands must agree with the oracle
// on the result within a double tolerance, or on the domain/type error code (50989 out-of-bounds,
// 28765 non-numeric, 51044/51045 for $atan2). NaN passes through the bound check; ±Inf is out of
// bounds for $sin/$cos/$tan. A leading $sort fixes the stream for deterministic error codes.
func TestDiffTrigRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genTrigDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genTrigSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsApprox(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- decimal MATH-operator BYTE-fidelity differential ($abs/$ceil/$floor/$exp/$ln/$log10/$sqrt/$pow) ---

func dmDec(s string) value.Value {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("dmDec " + s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}

// genDecMathNum draws a decimal operand spanning perfect squares (sqrt exactness), positives (ln/log10
// domain), negatives/zero (domain errors), and the curated decimalSamples (incl. NaN/±Inf).
func genDecMathNum(t *rapid.T) value.Value {
	fixed := []value.Value{
		dmDec("0"), dmDec("1"), dmDec("2"), dmDec("3"), dmDec("4"), dmDec("16.00"), dmDec("2.25"),
		dmDec("1.44"), dmDec("100"), dmDec("0.25"), dmDec("10"), dmDec("2.5"), dmDec("0.5"),
		dmDec("-1"), dmDec("-2.5"), dmDec("625.0000"), dmDec("1.5"), dmDec("1000"),
	}
	if rapid.IntRange(0, 2).Draw(t, "dmsrc") == 0 {
		return rapid.SampledFrom(decimalSamples).Draw(t, "dms")
	}
	return rapid.SampledFrom(fixed).Draw(t, "dmf")
}

// genDecMathSpec applies a decimal-supported math op to $n. Only the EXACT ops ($abs/$ceil/$floor) and
// correctly-rounded $sqrt are byte-exact; the transcendentals ($exp/$ln/$log10/$pow/$log) and trig are
// loud-unimplemented for decimal (ericlagergren is 1 ULP off mongod — decimal-math-ops.md), so they
// never appear here.
func genDecMathSpec(t *rapid.T) bson.D {
	op := rapid.SampledFrom([]string{"$abs", "$ceil", "$floor", "$sqrt"}).Draw(t, "dmop")
	return bD(bE("r", bD(bE(op, "$n"))))
}

// TestDiffDecimalMathRapid: a decimal $abs/$ceil/$floor/$sqrt must produce a BYTE-IDENTICAL decimal
// result (cohort and all) on moncko and the oracle, or the same domain-error code (sqrt of a negative
// → 28714). abs/ceil/floor are exact; sqrt is correctly-rounded and re-quantized to mongod's cohort for
// exact roots. A leading $sort fixes the stream.
func TestDiffDecimalMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("n", genDecMathNum(t))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", genDecMathSpec(t))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $round / $trunc differential (int/long/double/decimal, with precision) ---

// genRoundNum draws a value for $round/$trunc: a numeric int/long/double (genMathNum) or a decimal
// (genDecMathNum), plus an occasional non-numeric/null to exercise the 51081/null paths.
func genRoundNum(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "rnk") {
	case 0:
		return value.Str("x") // non-numeric → 51081
	case 1:
		return value.Null{} // → null
	case 2, 3, 4:
		return genDecMathNum(t)
	default:
		return genMathNum(t)
	}
}

// genRoundPrecision draws the optional precision argument: omitted, a valid value, an out-of-range
// value (51083), a non-integral double (51082), a >int32 long (51082), or a non-numeric (16004).
func genRoundPrecision(t *rapid.T) (any, bool) {
	switch rapid.IntRange(0, 8).Draw(t, "rp") {
	case 0, 1:
		return nil, false // omit (1-arg form)
	case 2, 3, 4:
		// Valid precision. Kept modest: an extreme precision makes a DECIMAL input's quantize over-extend
		// past 34 significant digits, where the eric and Intel-BID backends disagree on the
		// trailing-zero exponent (e.g. round(NumberDecimal("1"), 34) → "1.000…0" on mongod vs "1" here) —
		// the same backend boundary as decimal-math-ops.md. (A double result doesn't carry the exponent,
		// so doubles — drawn at the full float64 range via genMathNum/genFloat — are byte-exact at any
		// precision; the boundary is decimal-only.)
		return int32(rapid.IntRange(-12, 12).Draw(t, "rpv")), true
	case 5:
		return rapid.SampledFrom([]int32{-21, 101, -100, 200}).Draw(t, "rpoor"), true // 51083
	case 6:
		return 2.5, true // non-integral → 51082
	case 7:
		return int64(5000000000), true // > int32 → 51082
	default:
		return "x", true // non-numeric precision → 16004
	}
}

// TestDiffRoundTruncRapid: $round/$trunc over int/long/double/decimal with an optional precision must
// produce a BYTE-IDENTICAL result (compareResultsLogical) or the same error code (28667 arity / 51081
// non-numeric value / 51082 precision not 32-bit-integral / 51083 precision out of [-20,100] / 16004
// non-numeric precision). Doubles too: mongod rounds a double as Decimal128(double, 34 digits).quantize().
// toDouble(), and moncko mirrors that (SetFloat64 → Quantize → Float64) — quantize and the decimal↔double
// conversions are correctly-rounded, so the eric and Intel-BID backends agree exactly (the 1-ULP
// divergence in decimal-math-ops.md is only for decimal transcendentals). A leading $sort fixes the
// stream so a content-dependent error code is deterministic.
func TestDiffRoundTruncRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genRoundNum(t); !value.IsMissing(v) {
				d.Set("n", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$round", "$trunc"}).Draw(t, "rtop")
		var inner any = "$n"
		if prec, has := genRoundPrecision(t); has {
			inner = bson.A{"$n", prec}
		}
		// occasional wrong arity → 28667
		if rapid.IntRange(0, 9).Draw(t, "rtarity") == 0 {
			inner = bson.A{"$n", 1, 2}
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, inner)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- set operators ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset) differential ---

// genSetScalarV draws a small scalar in a tiny cross-type domain (-2..2 as int32/int64/double, plus a
// few strings/bools/null) so value-equal elements collide ACROSS number types — exercising the value
// comparator's cross-type dedup (1 == 1.0 == NumberLong(1)) that mongod's ordered ValueSet uses, and
// pinning which representation survives.
func genSetScalarV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "ssv") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "ssvi")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-2, 2).Draw(t, "ssvl")))
	case 2:
		return value.Double(float64(rapid.IntRange(-2, 2).Draw(t, "ssvd")))
	case 3:
		return value.Str(rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "ssvs"))
	case 4:
		return value.Bool(rapid.Bool().Draw(t, "ssvb"))
	default:
		return value.Null{}
	}
}

// genSetFieldV draws a corpus field value: usually an array of small scalars, but sometimes a bare
// scalar / null / absent field to exercise the non-array (17043/17044/17047/17048/17049/17046/17042) and
// null-propagation paths.
func genSetFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "sfv") {
	case 0:
		return value.Null{}
	case 1:
		return genSetScalarV(t) // non-array scalar
	case 2:
		return value.Missing{} // field absent
	default:
		n := rapid.IntRange(0, 4).Draw(t, "sfn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSetScalarV(t)
		}
		return a
	}
}

// genSetScalarB mirrors genSetScalarV in the BSON domain, for inline constant operands.
func genSetScalarB(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "ssb") {
	case 0:
		return int32(rapid.IntRange(-2, 2).Draw(t, "ssbi"))
	case 1:
		return int64(rapid.IntRange(-2, 2).Draw(t, "ssbl"))
	case 2:
		return float64(rapid.IntRange(-2, 2).Draw(t, "ssbd"))
	case 3:
		return rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "ssbs")
	case 4:
		return rapid.Bool().Draw(t, "ssbb")
	default:
		return nil
	}
}

// genSetOperand draws one operand for a set expression: a field path into the corpus (resolves to its
// array/non-array/null/missing value at runtime — the runtime error and null paths) or an inline
// constant (an array literal, or a bare scalar/null — the constant-operand paths, incl. $setEquals's
// optimize-time 5887502).
func genSetOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "sop") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "sfp")
	case 4:
		return genSetScalarB(t) // constant non-array
	default:
		n := rapid.IntRange(0, 4).Draw(t, "scn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a // constant array
	}
}

// TestDiffSetOpsRapid: the set expressions must agree with the oracle byte-for-byte on the result —
// $setUnion/$setIntersection return a SORTED, value-deduped array (mongod's ordered ValueSet, dedup
// keeping the first-inserted representation among value-equal cross-type elements), $setDifference an
// lhs-ordered deduped array, $setEquals/$setIsSubset a bool — or on the same error/null. A leading $sort
// makes a content-dependent error code deterministic.
func TestDiffSetOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}).Draw(t, "setop")
		var nops int
		switch op {
		case "$setDifference", "$setIsSubset":
			nops = 2 // fixed arity
		case "$setEquals":
			nops = rapid.IntRange(2, 3).Draw(t, "nops") // >= 2
		default:
			nops = rapid.IntRange(1, 3).Draw(t, "nops") // variadic
		}
		operands := make(bson.A, nops)
		for i := range operands {
			operands[i] = genSetOperand(t)
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, operands)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- string operators ($concat/$strLenBytes/$strLenCP) differential ---

// genStrFieldV draws a string-op corpus value: ASCII / multibyte / empty strings (the success path and
// the byte-vs-codepoint length distinction) plus a number / bool / null / missing (the type-error
// 16702/34473/34471 and the $concat null-propagation paths).
func genStrFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "sfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-5, 5).Draw(t, "sfi")))
	case 3:
		return value.Bool(rapid.Bool().Draw(t, "sfb"))
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abc", "ABC", "héllo", "naïve", "日本語", "  x  "}).Draw(t, "sfs"))
	}
}

// genStrOperand draws a $concat/$strLen operand: a corpus field path, an inline constant (string /
// number / null — exercising the constant-fold paths at Optimize), or a $literal (a verbatim string).
func genStrOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "sop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "sfp")
	case 3:
		return rapid.SampledFrom([]any{"x", "", "héllo", int32(3), nil}).Draw(t, "sconst")
	default:
		return bD(bE("$literal", rapid.SampledFrom([]any{"lit", "$x"}).Draw(t, "slit")))
	}
}

// TestDiffStringLenConcatRapid: $concat (nullish arg → null; non-string → 16702) and $strLenBytes/
// $strLenCP (a non-string argument, nullish included, errors 34473/34471; byte vs code-point length)
// over a string/number/null corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffStringLenConcatRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genStrFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$strLenBytes", "$strLenCP", "$concat"}).Draw(t, "strop")
		var expr any
		if op == "$concat" {
			n := rapid.IntRange(0, 3).Draw(t, "nops")
			operands := make(bson.A, n)
			for i := range operands {
				operands[i] = genStrOperand(t)
			}
			expr = bD(bE(op, operands))
		} else {
			expr = bD(bE(op, genStrOperand(t)))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genCaseFieldV draws a corpus value for the coercing case operators: strings (mixed case + multibyte,
// to pin ASCII-only folding), the full numeric span (int/long/double incl. the %g-precision-6 corners
// and random doubles, decimal), null/missing (→ ""), and a bool (→ the 16007 no-coercion error). Dates
// and timestamps are excluded — their string coercion rides with the date subsystem.
func genCaseFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 12).Draw(t, "cfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Bool(rapid.Bool().Draw(t, "cfb")) // → 16007 (no string coercion)
	case 3:
		return value.Int32(int32(rapid.IntRange(-1000, 1000).Draw(t, "cfi")))
	case 4:
		return value.Int64(rapid.Int64().Draw(t, "cfl"))
	case 5, 6:
		return value.Double(rapid.SampledFrom([]float64{0, 5.0, 5.5, -2.5, 0.1, 1.0 / 3.0, 1e20, 1e-7, 123456789012345.0, math.Copysign(0, -1), -0.000123456789, 99999.9}).Draw(t, "cfd"))
	case 7:
		return value.Double(genFloat(t)) // random double → stress %g rounding
	case 8:
		return dmDec(rapid.SampledFrom([]string{"5.00", "1.5", "-3.14", "0", "10", "100.000", "0.001"}).Draw(t, "cfdec"))
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "ABC", "Héllo", "NAÏVE", "Mixed123", "日本ABC", "  Trim  ", "z9"}).Draw(t, "cfs"))
	}
}

// TestDiffStringCaseRapid: $toLower/$toUpper (coerce the argument to a string — numbers via %g, decimal
// via its canonical string, null/missing → "" — then ASCII-fold case; a non-coercible type errors 16007)
// and $strcasecmp (coerce both, ASCII-uppercase, compare → -1/0/1) over a string/number/decimal/null
// corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffStringCaseRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genCaseFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$toLower", "$toUpper", "$strcasecmp"}).Draw(t, "caseop")
		var expr any
		if op == "$strcasecmp" {
			expr = bD(bE(op, bson.A{genStrOperand(t), genStrOperand(t)}))
		} else {
			expr = bD(bE(op, genStrOperand(t)))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genSubstrStr draws the substring input field: ASCII / multibyte strings (so byte indices can split a
// UTF-8 character — 28656/28657 — while code-point indices do not), a number (coerced to its string),
// null/missing (→ ""), and a bool (→ the 16007 no-coercion error).
func genSubstrStr(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "sss") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2:
		return value.Int32(int32(rapid.IntRange(-5, 500).Draw(t, "ssi")))
	case 3:
		return value.Bool(true)
	default:
		return value.Str(rapid.SampledFrom([]string{"", "a", "abcdef", "héllo", "naïve café", "日本語AB", "Z"}).Draw(t, "sssv"))
	}
}

// genSubstrIdx draws a substr index/length operand: small in-range ints/longs, doubles (incl. fractional
// — truncated by $substrBytes but rejected 34451/34453 by $substrCP — and 1e19, out of int64 range →
// $substrBytes 31109 / out of int32 → $substrCP integral error), and non-numeric (16034/16035 vs
// 34450/34452).
func genSubstrIdx(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "sidx") {
	case 0:
		return int32(rapid.IntRange(-3, 12).Draw(t, "sii"))
	case 1:
		return int64(rapid.IntRange(-3, 12).Draw(t, "sil"))
	case 2, 3:
		return rapid.SampledFrom([]float64{0, 1, 2, 3, 2.5, -1.5, 3.9, 1e19}).Draw(t, "sid")
	case 4:
		return rapid.SampledFrom([]any{"x", nil, true}).Draw(t, "sinn")
	default:
		return int32(rapid.IntRange(0, 8).Draw(t, "sin"))
	}
}

// TestDiffSubstrRapid: $substrBytes/$substr (byte offsets; coerceToLong index/length; negative length →
// rest; 28656/28657 mid-character; 16034/16035 non-numeric) and $substrCP (code-point offsets; index/
// length must be int32-integral, 34450-34455; negative length errors) over a string/multibyte/number
// corpus must agree with the oracle byte-for-byte (value + error code).
func TestDiffSubstrRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genSubstrStr(t); !value.IsMissing(v) {
				d.Set("s", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$substrBytes", "$substr", "$substrCP"}).Draw(t, "subop")
		strOperand := rapid.SampledFrom([]any{"$s", "héllo", "abcdef", int32(123)}).Draw(t, "sstr")
		expr := bD(bE(op, bson.A{strOperand, genSubstrIdx(t), genSubstrIdx(t)}))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffSplitRapid: $split (byte-wise split on a non-empty separator → array of pieces; either nullish
// arg → null; non-string input/separator → 40085/40086; empty separator → 40087) must agree with the
// oracle byte-for-byte (array value + error code). The corpus mixes strings with/without the separator,
// multibyte strings (byte-wise split), trailing/leading/empty pieces, numbers (→ 40085/40086), and null.
func TestDiffSplitRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		input := rapid.SampledFrom([]any{"$a", "a,b,c", "a,,b", ",x,", "héllo", "noSep", ""}).Draw(t, "spin")
		sep := rapid.SampledFrom([]any{",", "l", "x", "", "$a", int32(3), nil}).Draw(t, "spsep")
		expr := bD(bE("$split", bson.A{input, sep}))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffTrimRapid: $trim/$ltrim/$rtrim must agree with the oracle byte-for-byte (value + error code).
// The object form is exercised over: the default whitespace set (ASCII run, NBSP, the Unicode spaces) vs
// an explicit 'chars' code-point set (ASCII + multibyte), nullish input/chars (→ null), a non-string
// input/chars (→ 50699/50700), a missing 'input' (→ 50695), and an unknown argument (→ 50694).
func TestDiffTrimRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$trim", "$ltrim", "$rtrim"}).Draw(t, "trimop")
		// input: a corpus field path or a constant with surrounding whitespace / trim chars.
		input := rapid.SampledFrom([]any{"$a", "  hi  ", "\t\n x \x00", "  pad  ", "xyaxyx", "ééxéé", "nopad", ""}).Draw(t, "trin")
		// build the {input, chars?} spec, sometimes with an unknown field or a missing input.
		var spec bson.D
		switch rapid.IntRange(0, 6).Draw(t, "trshape") {
		case 0:
			spec = bD(bE("input", input)) // default whitespace
		case 1:
			spec = bD(bE("input", input), bE("chars", rapid.SampledFrom([]any{"xy", "é", " ", "", "$a", int32(3), nil}).Draw(t, "trchars")))
		case 2:
			spec = bD(bE("chars", "x")) // missing input → 50695
		case 3:
			spec = bD(bE("input", input), bE("bogus", int32(1))) // unknown arg → 50694
		default:
			spec = bD(bE("input", input))
		}
		expr := bD(bE(op, spec))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffIndexOfRapid: $indexOfBytes (byte index) and $indexOfCP (code-point index) of a token within
// input[start:end), or -1 — over ASCII/multibyte strings with optional start/end bounds. Must agree with
// the oracle byte-for-byte (int result or error code): nullish input → null; non-string input/token →
// 40091/40092 (bytes) or 40093/40094 (CP); a non-integral/negative bound → 40096/40097.
func TestDiffIndexOfRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$indexOfBytes", "$indexOfCP"}).Draw(t, "ioop")
		input := rapid.SampledFrom([]any{"$a", "héllo", "abcabc", "日本語ab", "", "naïve"}).Draw(t, "ioin")
		token := rapid.SampledFrom([]any{"l", "b", "é", "ab", "", "x", "$a", int32(3)}).Draw(t, "iotok")
		operands := bson.A{input, token}
		// optionally append a start (and end) bound
		nbounds := rapid.IntRange(0, 2).Draw(t, "ionb")
		for k := 0; k < nbounds; k++ {
			operands = append(operands, rapid.SampledFrom([]any{int32(0), int32(1), int32(3), int32(10), int32(-1), 2.5}).Draw(t, "iob"))
		}
		expr := bD(bE(op, operands))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffReplaceRapid: $replaceOne/$replaceAll (object form {input, find, replacement}; byte-wise
// replace; any nullish arg → null; a non-string non-nullish arg → 51746/51745/51744; missing fields →
// 51749/51748/51747; unknown arg → 51750) must agree with the oracle byte-for-byte (value + error code).
// An empty 'find' (byte-wise insertion around every byte for $replaceAll) over multibyte input is
// included.
func TestDiffReplaceRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genStrFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$replaceOne", "$replaceAll"}).Draw(t, "rpop")
		input := rapid.SampledFrom([]any{"$a", "héllo", "aXaXa", "日本", "abcabc", ""}).Draw(t, "rpin")
		find := rapid.SampledFrom([]any{"a", "X", "", "é", "abc", "$a", int32(3), nil}).Draw(t, "rpfind")
		repl := rapid.SampledFrom([]any{"-", "[r]", "", "$a", nil}).Draw(t, "rprep")
		var spec bson.D
		switch rapid.IntRange(0, 6).Draw(t, "rpshape") {
		case 0:
			spec = bD(bE("find", find), bE("replacement", repl)) // missing input → 51749
		case 1:
			spec = bD(bE("input", input), bE("replacement", repl)) // missing find → 51748
		case 2:
			spec = bD(bE("input", input), bE("find", find)) // missing replacement → 51747
		case 3:
			spec = bD(bE("input", input), bE("find", find), bE("replacement", repl), bE("bogus", int32(1))) // unknown → 51750
		default:
			spec = bD(bE("input", input), bE("find", find), bE("replacement", repl))
		}
		expr := bD(bE(op, spec))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// safeFindPatterns are RE2-compatible, NON-ANCHORED patterns (no ^/$/\b) for $regexFind/$regexFindAll —
// the suffix-slice iteration anchors ^ to the slice, so anchored patterns are excluded — including some
// with capture groups, plus the two uncompilable patterns "(" and "[" (51111). They were verified to
// agree with mongod's PCRE on match positions and captures (probe).
var safeFindPatterns = []string{"b", "[0-9]", "x.*", "ell", "abc", ".*", "[a-z]+", "a", "a.c", "(a)(b)", "([0-9]+)", "(x.)", "l", "[a-z]", "", "(", "["}

// TestDiffRegexFindRapid: $regexFind (first match document {match, idx, captures} or null) and
// $regexFindAll (the array of them) must agree with the oracle — match substring, code-point idx, and
// capture groups (null for an unmatched group) — over RE2-safe non-anchored patterns and ASCII/multibyte
// inputs, or on the argument-error code. Compared field-order-insensitively (the match docs are
// server-constructed) but array-order-sensitively (match order is contractual).
func TestDiffRegexFindRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(0, 8).Draw(t, "ndocs")
		if n > 0 {
			docs := make([]bson.Raw, n)
			for i := range docs {
				d := value.NewDocument()
				d.Set("_id", value.Int32(int32(i)))
				switch rapid.IntRange(0, 4).Draw(t, "sk") {
				case 0:
					// s missing
				case 1:
					d.Set("s", value.Null{})
				case 2:
					d.Set("s", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "sint")))) // non-string → 51104
				default:
					d.Set("s", value.Str(rapid.SampledFrom([]string{"hello", "abc123", "axbxc", "aaa", "héllo", "naïve", "", "a1b2c3", "xyz"}).Draw(t, "sstr")))
				}
				raw, err := d.ToRaw()
				if err != nil {
					panic(err)
				}
				docs[i] = raw
			}
			insertBoth(t, b, coll, docs)
		}

		op := rapid.SampledFrom([]string{"$regexFind", "$regexFindAll"}).Draw(t, "rfop")
		input := rapid.SampledFrom([]any{"$s", "hello", "abc123", "axbxc", "aaa", "héllo", ""}).Draw(t, "rfin")
		inner := bD(bE("input", input))
		switch rapid.IntRange(0, 4).Draw(t, "rfregexkind") {
		case 0, 1:
			inner = append(inner, bE("regex", rapid.SampledFrom(safeFindPatterns).Draw(t, "rfpat")))
			if o := rapid.SampledFrom([]string{"", "", "i", "s"}).Draw(t, "rfopt"); o != "" {
				inner = append(inner, bE("options", o))
			}
		case 2:
			inner = append(inner, bE("regex", bson.Regex{Pattern: rapid.SampledFrom(safeFindPatterns).Draw(t, "rflpat"), Options: rapid.SampledFrom([]string{"", "i", "s"}).Draw(t, "rflflag")}))
		default:
			inner = append(inner, bE("regex", nil)) // nullish regex → null / []
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, inner)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genBitFieldV draws a bitwise-op corpus value: int/long (the operable types, exercising the int∘int→int
// vs any-long→long result rule and sign-extension), a double (→ TypeMismatch), a string/bool (→
// TypeMismatch for the variadic ops; 28765 for $bitNot's numeric() check), and null/missing (→ null).
func genBitFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "bfv") {
	case 0:
		return value.Missing{}
	case 1:
		return value.Null{}
	case 2, 3:
		return value.Int32(rapid.Int32().Draw(t, "bfi"))
	case 4, 5:
		return value.Int64(rapid.Int64().Draw(t, "bfl"))
	case 6:
		return value.Double(genFloat(t))
	case 7:
		return value.Str("x")
	default:
		return value.Bool(true)
	}
}

// genBitOperand draws a bitwise operand: a corpus field path; an inline int/long constant (a Go int32
// marshals to NumberInt, int64 to NumberLong — pinning the result-type rule); or, occasionally, an inline
// non-integer constant (double/string) — these exercise the associative/commutative constant-merge at
// optimize, which surfaces a TypeMismatch at parse from a constant run even when a dynamic operand would
// be nullish at runtime.
func genBitOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "bop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "bfp")
	case 3:
		return rapid.SampledFrom([]any{int32(0), int32(-1), int32(12), int32(5), int32(255)}).Draw(t, "bci")
	case 4:
		return rapid.SampledFrom([]any{int64(0), int64(-1), int64(7), int64(255), int64(4294967295)}).Draw(t, "bcl")
	default:
		return rapid.SampledFrom([]any{1.5, "x", true}).Draw(t, "bcbad") // non-integer constant → merge-time TypeMismatch
	}
}

// TestDiffBitwiseRapid: $bitAnd/$bitOr/$bitXor (variadic, fold from -1/0/0; nullish → null; non-int/long →
// TypeMismatch 14; NumberLong iff any operand is long) and $bitNot (single int/long; non-numeric → 28765,
// double/decimal → 14) over an int/long/double/null corpus must agree with the oracle byte-for-byte
// (NumberInt/NumberLong value + error code).
func TestDiffBitwiseRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genBitFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$bitAnd", "$bitOr", "$bitXor", "$bitNot"}).Draw(t, "bitop")
		var expr any
		if op == "$bitNot" {
			expr = bD(bE(op, genBitOperand(t)))
		} else {
			n := rapid.IntRange(0, 3).Draw(t, "nops")
			operands := make(bson.A, n)
			for i := range operands {
				operands[i] = genBitOperand(t)
			}
			expr = bD(bE(op, operands))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffTypeOpsRapid: $type (BSON type name; missing → "missing"), $isArray, $isNumber, $binarySize
// (string/BinData byte length, nullish → null, else 51276), and $bsonSize (document objsize, nullish →
// null, else 31393) over a corpus of arbitrary-typed fields (the full genValue space, incl. subdocuments,
// arrays, BinData) must agree with the oracle byte-for-byte (value + error code). $$ROOT and a missing
// field path are included.
func TestDiffTypeOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c", "d"} {
				if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present (so "missing" is exercised)
					d.Set(f, genValue(2).Draw(t, "v_"+f))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom([]string{"$type", "$isArray", "$isNumber", "$binarySize", "$bsonSize"}).Draw(t, "top")
		operand := rapid.SampledFrom([]any{"$a", "$b", "$c", "$d", "$nope", "$$ROOT"}).Draw(t, "toperand")
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE(op, operand)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genFieldArg draws the 'field' operand for $getField/$setField/$unsetField: a bare constant name (a
// literal field name), a {$literal: name} (incl. dotted/$-prefixed, which is still a literal name), a
// field-path "$fn" (dynamic — valid for $getField, rejected 4161108 by $setField), a non-string constant
// (3041704 for $getField / 4161107 for $setField), or a non-constant expression ($concat — 4161106 for
// $setField; evaluates to a string for $getField).
func genFieldArg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "fa") {
	case 0, 1:
		return rapid.SampledFrom([]any{"a", "b", "c", "z"}).Draw(t, "fabare")
	case 2:
		return bD(bE("$literal", rapid.SampledFrom([]any{"a", "a.b", "$weird"}).Draw(t, "falit")))
	case 3:
		return "$fn"
	case 4:
		return int32(5)
	default:
		return bD(bE("$concat", bson.A{"a", "b"}))
	}
}

// TestDiffGetSetFieldRapid: $getField (literal field read; field may be dynamic, 3041704 if non-string;
// input missing→missing/null→null/non-object→missing), $setField (constant-string field set/append,
// $$REMOVE removes, input nullish→null/non-object→4161105, field validation 4161106-4161108), and
// $unsetField must agree with the oracle byte-for-byte (value/document + error code). $setField output
// preserves field order (in-place update, append, remove), so the comparison is byte-exact.
func TestDiffGetSetFieldRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			sub := value.NewDocument()
			for _, k := range []string{"a", "b", "c"} {
				if rapid.IntRange(0, 3).Draw(t, "sp_"+k) != 0 {
					sub.Set(k, genValue(1).Draw(t, "sv_"+k))
				}
			}
			d.Set("dd", sub)
			d.Set("fn", value.Str(rapid.SampledFrom([]string{"a", "b", "c", "z"}).Draw(t, "fn")))
			d.Set("x", genValue(0).Draw(t, "x")) // a scalar (used as a non-object input / a set value)
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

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
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- array manipulation/search ($reverseArray/$slice/$indexOfArray) differential ---

// genArrayOperandB draws an operand that should be an array: a field path into the corpus (resolving to
// an array / non-array / null / missing) or an inline constant (array literal, or a bare scalar/null to
// exercise the non-array and constant-fold paths).
func genArrayOperandB(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "aop") {
	case 0, 1, 2:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "afp")
	case 3:
		return genSetScalarB(t) // constant non-array / null
	default:
		n := rapid.IntRange(0, 4).Draw(t, "acn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a
	}
}

// genSliceIntArg draws a $slice position/count argument: usually a small integer (negative is valid for
// the 2-arg count and 3-arg start; non-positive in the 3-arg count is the 28729 path) and occasionally a
// non-numeric (28725/28727) or non-integral (28726/28728) value.
func genSliceIntArg(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "sia") {
	case 0:
		return "x"
	case 1:
		return 1.5
	default:
		return int32(rapid.IntRange(-4, 4).Draw(t, "siav"))
	}
}

// genIdxArg draws a $indexOfArray start/end index: usually a small non-negative integer, occasionally a
// negative (40097) or non-integral (40096) value.
func genIdxArg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "idxa") {
	case 0:
		return 1.5
	case 1:
		return int32(rapid.IntRange(-3, -1).Draw(t, "idxn"))
	default:
		return int32(rapid.IntRange(0, 4).Draw(t, "idxv"))
	}
}

// TestDiffArrayOpsRapid: $reverseArray/$slice/$indexOfArray must agree with the oracle byte-for-byte on
// the result (reversed/sliced array, or the int index / -1) or on the same error/null. $indexOfArray's
// search uses the value comparator (cross-type numeric), so a small scalar domain makes matches frequent.
// A leading $sort makes a content-dependent error code deterministic.
func TestDiffArrayOpsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		var expr bson.D
		switch rapid.SampledFrom([]string{"$reverseArray", "$slice", "$indexOfArray"}).Draw(t, "aop") {
		case "$reverseArray":
			expr = bD(bE("$reverseArray", genArrayOperandB(t)))
		case "$slice":
			args := bson.A{genArrayOperandB(t), genSliceIntArg(t)}
			if rapid.Bool().Draw(t, "slice3") {
				args = append(args, genSliceIntArg(t))
			}
			expr = bD(bE("$slice", args))
		default: // $indexOfArray
			args := bson.A{genArrayOperandB(t), genSetScalarB(t)}
			if rapid.Bool().Draw(t, "idxStart") {
				args = append(args, genIdxArg(t))
				if rapid.Bool().Draw(t, "idxEnd") {
					args = append(args, genIdxArg(t))
				}
			}
			expr = bD(bE("$indexOfArray", args))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $range differential ---

// genRangeField draws a $range corpus field: a small number, or a string/null/absent value to exercise
// the non-numeric (34443/34445/34447) path via a field-path argument.
func genRangeField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "rf") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return value.Str("x")
	case 3:
		return value.Double(float64(rapid.IntRange(-8, 8).Draw(t, "rfd")))
	case 4:
		return value.Int64(int64(rapid.IntRange(-8, 8).Draw(t, "rfl")))
	default:
		return value.Int32(int32(rapid.IntRange(-8, 8).Draw(t, "rfi")))
	}
}

// genRangeArg draws a $range argument: a field path, a small integer (the common case), a large ±2e9
// magnitude (so the over-large-result ExceededMemoryLimit guard fires — mongod errors before allocating),
// or a non-numeric / non-integral constant (the 3444x paths). A small integer can be 0, exercising the
// non-zero-step check (34449) when drawn for the step argument.
func genRangeArg(t *rapid.T) any {
	switch rapid.IntRange(0, 11).Draw(t, "ra") {
	case 0:
		return "$a"
	case 1:
		return "$b"
	case 2:
		return "x" // non-numeric
	case 3:
		return 1.5 // non-integral
	case 4:
		return rapid.SampledFrom([]int32{-2000000000, 2000000000}).Draw(t, "rabig")
	default:
		return int32(rapid.IntRange(-8, 8).Draw(t, "rav"))
	}
}

// TestDiffRangeRapid: $range must agree with the oracle byte-for-byte on the generated int32 array, or on
// the same error — numeric/32-bit-integral start/end/step (34443-34448), non-zero step (34449), and the
// ExceededMemoryLimit guard for an over-large result.
func TestDiffRangeRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 4).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b"} {
				if v := genRangeField(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		args := bson.A{genRangeArg(t), genRangeArg(t)}
		if rapid.Bool().Draw(t, "range3") {
			args = append(args, genRangeArg(t))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$range", args)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $reduce differential ---

// genReduceElem draws a small $reduce input element (int/double/string/null) — a tight domain so $add /
// $cond folds stay in range and cross-type-number behaviour is exercised.
func genReduceElem(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "re") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "rei")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "rel")))
	case 2:
		return value.Double(float64(rapid.IntRange(-3, 3).Draw(t, "red")))
	case 3:
		return value.Str(rapid.SampledFrom([]string{"a", "b"}).Draw(t, "res"))
	default:
		return value.Null{}
	}
}

// genReduceField draws a $reduce corpus field: usually an array of small elements, sometimes a
// non-array / null / absent value (the 40080 and null paths).
func genReduceField(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "rfld") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return genReduceElem(t)
	default:
		n := rapid.IntRange(0, 4).Draw(t, "rfn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genReduceElem(t)
		}
		return a
	}
}

// genReduceIn draws the 'in' expression, combining $$value (accumulator) and $$this (element): identity,
// last element, sum, collect-into-array, or running max — covering total folds and ones that error on a
// type clash (both engines error identically).
func genReduceIn(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "rin") {
	case 0:
		return "$$value"
	case 1:
		return "$$this"
	case 2:
		return bD(bE("$add", bson.A{"$$value", "$$this"}))
	case 3:
		return bD(bE("$concatArrays", bson.A{"$$value", bson.A{"$$this"}}))
	default:
		return bD(bE("$cond", bson.A{bD(bE("$gt", bson.A{"$$this", "$$value"})), "$$this", "$$value"}))
	}
}

// TestDiffReduceRapid: $reduce must agree with the oracle byte-for-byte on the fold result, or on the
// same error/null — exercising $$this/$$value binding, the empty-input (returns initialValue) and
// nullish-input (null) / non-array (40080) paths.
func TestDiffReduceRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genReduceField(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			d.Set("b", genReduceElem(t))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// input operand: usually the array field, sometimes an inline constant array / non-array.
		var input any = "$a"
		switch rapid.IntRange(0, 4).Draw(t, "rinput") {
		case 0:
			input = genSetScalarB(t) // constant non-array / null
		case 1:
			n := rapid.IntRange(0, 4).Draw(t, "ricn")
			a := make(bson.A, n)
			for i := range a {
				a[i] = genSetScalarB(t)
			}
			input = a
		}
		// initialValue: 0, 1, [], a small scalar, or the $b field.
		initial := rapid.SampledFrom([]any{int32(0), int32(1), bson.A{}, "$b"}).Draw(t, "rinit")
		expr := bD(bE("$reduce", bD(bE("input", input), bE("initialValue", initial), bE("in", genReduceIn(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $sortArray differential ---

// genSortArrayElem draws a $sortArray element: a small scalar or a small document {x?, y?} (so by-field
// sorts exercise present/absent/non-document keys, which extract to null).
func genSortArrayElem(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "saScalar") {
		return genSetScalarV(t)
	}
	d := value.NewDocument()
	if rapid.Bool().Draw(t, "saHasX") {
		d.Set("x", genSortKeyVal(t))
	}
	if rapid.Bool().Draw(t, "saHasY") {
		d.Set("y", genSortKeyVal(t))
	}
	return d
}

// genSortKeyVal draws a $sortArray by-field key value: usually a scalar, sometimes a small array — so the
// differential confirms $sortArray compares the WHOLE field value (no multikey min/max, unlike find/sort).
func genSortKeyVal(t *rapid.T) value.Value {
	if rapid.IntRange(0, 3).Draw(t, "skvArr") == 0 {
		n := rapid.IntRange(0, 3).Draw(t, "skvN")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSetScalarV(t)
		}
		return a
	}
	return genSetScalarV(t)
}

// genSortArrayFieldV draws the $sortArray corpus field: usually a small array of mixed scalar/document
// elements, sometimes a non-array / null / absent value (the 2942504 and null paths).
func genSortArrayFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 7).Draw(t, "saf") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return genSetScalarV(t)
	default:
		n := rapid.IntRange(0, 6).Draw(t, "san")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genSortArrayElem(t)
		}
		return a
	}
}

// genSortBy draws a sortBy: whole-element 1/-1, a one- or two-field {field: ±1} spec, or an invalid spec
// (number not ±1 → 2942506, wrong type → 2942507, empty/non-±1 field → 2942505).
func genSortBy(t *rapid.T) any {
	switch rapid.IntRange(0, 9).Draw(t, "sb") {
	case 0:
		return 1
	case 1:
		return -1
	case 2:
		return bD(bE("x", 1))
	case 3:
		return bD(bE("x", -1))
	case 4:
		return bD(bE("y", 1))
	case 5:
		return bD(bE("x", 1), bE("y", -1))
	case 6:
		return 2 // 2942506
	case 7:
		return "x" // 2942507
	case 8:
		return bD() // empty → 2942505
	default:
		return bD(bE("x", 2)) // field not ±1 → 2942505
	}
}

// TestDiffSortArrayRapid: $sortArray must agree with the oracle byte-for-byte on the sorted array, or on
// the same error/null. Arrays stay small (<=6) so mongod's std::sort runs as a stable insertion sort,
// matching moncko's stable sort even for value-equal cross-type elements.
func TestDiffSortArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genSortArrayFieldV(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		expr := bD(bE("$sortArray", bD(bE("input", "$a"), bE("sortBy", genSortBy(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $zip differential ---

// genZipInput draws a $zip input operand: a field path into the corpus (array / non-array / null /
// missing), an inline constant array, or a constant non-array/null (the 34468 and null paths).
func genZipInput(t *rapid.T) any {
	switch rapid.IntRange(0, 7).Draw(t, "zi") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom([]any{"$a", "$b", "$c"}).Draw(t, "zfp")
	case 4:
		return genSetScalarB(t) // constant non-array / null
	default:
		n := rapid.IntRange(0, 4).Draw(t, "zcn")
		a := make(bson.A, n)
		for i := range a {
			a[i] = genSetScalarB(t)
		}
		return a
	}
}

// TestDiffZipRapid: $zip must agree with the oracle byte-for-byte on the transposed array, or on the same
// error/null — exercising useLongestLength, defaults (incl. the 34466/34467 misuse paths), and the
// nullish-input (null) / non-array-input (34468) runtime paths.
func TestDiffZipRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if v := genSetFieldV(t); !value.IsMissing(v) {
					d.Set(f, v)
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		ninputs := rapid.IntRange(1, 3).Draw(t, "ninputs")
		inputs := make(bson.A, ninputs)
		for i := range inputs {
			inputs[i] = genZipInput(t)
		}
		spec := bson.D{bE("inputs", inputs)}
		if rapid.Bool().Draw(t, "zHaveLongest") {
			spec = append(spec, bE("useLongestLength", rapid.Bool().Draw(t, "zLongest")))
		}
		// defaults: matching length, wrong length (34467 / 34466), or none.
		switch rapid.IntRange(0, 4).Draw(t, "zdef") {
		case 0:
			defs := make(bson.A, ninputs)
			for i := range defs {
				defs[i] = rapid.SampledFrom([]any{int32(0), nil, "d", int64(7)}).Draw(t, "zd")
			}
			spec = append(spec, bE("defaults", defs))
		case 1:
			defs := make(bson.A, ninputs+1) // wrong length
			for i := range defs {
				defs[i] = int32(0)
			}
			spec = append(spec, bE("defaults", defs))
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$zip", spec)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- find/sort over a multikey (array) sort field differential ---

// genFindSortElem draws an element of the sort-field array: a small scalar or a {x: <scalar|array>}
// document (so a dotted "a.x" sort exercises multikey expansion and present/absent sub-keys).
func genFindSortElem(t *rapid.T) value.Value {
	if rapid.Bool().Draw(t, "fseScalar") {
		return genSetScalarV(t)
	}
	d := value.NewDocument()
	if rapid.Bool().Draw(t, "fseHasX") {
		d.Set("x", genSetScalarV(t))
	}
	return d
}

// genFindSortA draws the sort-field value: a small array of mixed scalar/document elements, an empty
// array (undefined), a scalar, null, or absent (the missing→null and empty→undefined sort-key rules).
func genFindSortA(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "fsa") {
	case 0:
		return value.Null{}
	case 1:
		return value.Missing{}
	case 2:
		return value.Array{} // empty array → undefined
	case 3:
		return genSetScalarV(t)
	default:
		n := rapid.IntRange(0, 4).Draw(t, "fsn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genFindSortElem(t)
		}
		return a
	}
}

// genSortNestedC draws the find-sort corpus's nested field `c`: absent, a scalar (c.x/c.y miss → null),
// an array of {x?, y?} subdocuments (c.x and c.y share the single array `c` → correlated multikey, NOT
// parallel), or an object {x?, y?} whose members may themselves be arrays (c.x and c.y are then DISTINCT
// arrays → parallel arrays). So a {c.x, c.y} sort exercises both the correlated and the parallel branch.
func genSortNestedC(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 4).Draw(t, "cshape") {
	case 0:
		return value.Missing{}
	case 1:
		return genSetScalarV(t)
	case 2: // object with possibly-array members → c.x, c.y are distinct arrays (parallel) or scalars
		d := value.NewDocument()
		if v := genFindSortA(t); !value.IsMissing(v) {
			d.Set("x", v)
		}
		if v := genFindSortA(t); !value.IsMissing(v) {
			d.Set("y", v)
		}
		return d
	default: // array of {x?, y?} subdocs → c.x, c.y share array c → correlated, not parallel
		n := rapid.IntRange(0, 3).Draw(t, "cn")
		a := make(value.Array, n)
		for i := range a {
			sd := value.NewDocument()
			if rapid.Bool().Draw(t, "cex") {
				sd.Set("x", genSetScalarV(t))
			}
			if rapid.Bool().Draw(t, "cey") {
				sd.Set("y", genSetScalarV(t))
			}
			a[i] = sd
		}
		return a
	}
}

// genSortSpec draws a find sort over array-capable fields, always ending in _id:1 so a successful order
// is total (tie-break is a lib choice — testing.md §9): a single field, a dotted field, two top-level
// fields (parallel when both are arrays), a shared/divergent dotted pair (c.x, c.y), or a mixed pair.
func genSortSpec(t *rapid.T) bson.D {
	dir := func(name string) int32 { return rapid.SampledFrom([]int32{1, -1}).Draw(t, name) }
	switch rapid.IntRange(0, 4).Draw(t, "ssort") {
	case 0:
		return bD(bE("a", dir("d0")), bE("_id", 1))
	case 1:
		return bD(bE("a.x", dir("d1")), bE("_id", 1))
	case 2:
		return bD(bE("a", dir("d2a")), bE("b", dir("d2b")), bE("_id", 1))
	case 3:
		return bD(bE("c.x", dir("d3x")), bE("c.y", dir("d3y")), bE("_id", 1))
	default:
		return bD(bE("a", dir("d4a")), bE("c.x", dir("d4c")), bE("_id", 1))
	}
}

// TestDiffFindSortArrayRapid: find with a sort over array-valued fields must agree with mongod's
// SortKeyGenerator — the minimum multikey key (min element ascending / max descending), correlated
// across fields sharing one array prefix, empty array as undefined (below null), missing field as null —
// OR, when a document's sort fields reach two distinct arrays, the same "parallel arrays" BadValue. A
// trailing _id:1 (a unique scalar) makes any successful order total.
func TestDiffFindSortArrayRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if v := genFindSortA(t); !value.IsMissing(v) {
				d.Set("a", v)
			}
			if v := genFindSortA(t); !value.IsMissing(v) {
				d.Set("b", v)
			}
			if v := genSortNestedC(t); !value.IsMissing(v) {
				d.Set("c", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		sortD := genSortSpec(t)
		of := runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortD))
		mf := runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortD))
		compareResults(t, of, mf)
	})
}

// TestDiffSortParallelArrays pins the parallel-array sort rejection (BadValue "cannot sort with keys that
// are parallel arrays") at all three sort call sites — find, aggregate $sort, and findAndModify — which
// share one pre-check (find.go sortLess). A document with two distinct top-level arrays under a compound
// sort {a:1,b:1} must error identically on both backends (findAndModify generates the sort key for every
// matched document, so it rejects even though the chosen document is not the parallel one); the control
// (one array + a scalar) is not parallel and orders by the multikey minimum.
func TestDiffSortParallelArrays(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mk := func(id int, a, bv any) bson.Raw {
		raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("a", a), bE("b", bv)))
		if err != nil {
			panic(err)
		}
		return raw
	}
	sortAB := bson.D{{Key: "a", Value: 1}, {Key: "b", Value: 1}, {Key: "_id", Value: 1}}

	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{
		mk(0, int32(1), int32(2)),
		mk(1, bson.A{1, 2}, bson.A{3, 4}), // two distinct arrays → parallel
		mk(2, int32(5), int32(6)),
	})
	compareResults(t,
		runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortAB)),
		runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortAB)))
	agg := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", sortAB))}), bE("cursor", bD()))
	compareResults(t, runAggregate(t, b.oracle, agg), runAggregate(t, b.moncko, agg))
	fam := bD(bE("findAndModify", coll), bE("query", bD()), bE("sort", sortAB), bE("remove", true))
	compareFAM(t, runFindAndModify(t, b.oracle, fam), runFindAndModify(t, b.moncko, fam))

	// Control: one array + a scalar is NOT parallel — the multikey minimum orders the documents.
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{
		mk(0, bson.A{3, 1}, int32(9)), // min element 1 (ascending)
		mk(1, bson.A{2}, int32(8)),
		mk(2, int32(5), int32(7)),
	})
	compareResults(t,
		runFind(t, b.oracle, coll, bD(), options.Find().SetSort(sortAB)),
		runFind(t, b.moncko, coll, bD(), options.Find().SetSort(sortAB)))
}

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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		if !docLogicalEqual(bson.Raw(od), bson.Raw(md)) {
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
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genExprDoc(t, i)
		}
		insertBoth(t, b, coll, docs)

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
		compareResultsLogical(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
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
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genReshapeDoc(t, i)
		}
		insertBoth(t, b, coll, docs)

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
		compareResultsLogical(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
	})
}

// --- update array operators ($push/$pop/$addToSet/$pullAll) differential ---
//
// Array ops STORE without computing, so the full value space is fine (no decimal-cohort concern); the
// corpus mixes array fields (the operable case), non-array fields (TypeMismatch/BadValue parity), and
// missing fields ($push/$addToSet create, $pop/$pullAll no-op). Small overlapping int/double/string
// elements exercise $addToSet/$pullAll value-equality (int 1 == double 1.0). The result is compared
// array-order-sensitively (compareResultsLogical), pinning append/remove order. $pull, $bit, and the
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

// --- aggregate pipeline ($match/$sort/$limit/$skip/$count) differential ---

// runAggregate runs an aggregate command and projects the cursor's first batch to a findResult (the
// corpus is small, so the whole result fits one batch), or the command-error code on failure.
func runAggregate(t failer, c *mongo.Client, cmd bson.D) findResult {
	t.Helper()
	res, code, ok := runCmd(t, c, cmd)
	if !ok {
		return findResult{failed: true, code: code}
	}
	cur, _ := res.Lookup("cursor").DocumentOK()
	fb, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(fb).Elements()
	out := make([]bson.Raw, 0, len(elems))
	for _, e := range elems {
		d, _ := e.Value().DocumentOK()
		out = append(out, bson.Raw(d))
	}
	return findResult{docs: out}
}

// genPipeline builds a pipeline over the implemented stage slice ($match/$sort/$limit/$skip/$count),
// plus an occasional unknown stage to pin the 16436 parse error. $sort is over _id only (a unique
// scalar) so the order is total (mongod's sort is not stable for ties).
func genPipeline(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "nstages")
	p := make(bson.A, 0, n)
	for i := 0; i < n; i++ {
		switch rapid.IntRange(0, 5).Draw(t, "stage") {
		case 0:
			p = append(p, bD(bE("$match", genFilter(t, 3))))
		case 1:
			p = append(p, bD(bE("$sort", bD(bE("_id", rapid.SampledFrom([]int{1, -1}).Draw(t, "sdir"))))))
		case 2:
			p = append(p, bD(bE("$limit", rapid.IntRange(1, 6).Draw(t, "lim"))))
		case 3:
			p = append(p, bD(bE("$skip", rapid.IntRange(0, 4).Draw(t, "skp"))))
		case 4:
			p = append(p, bD(bE("$count", rapid.SampledFrom([]string{"n", "total", "cnt"}).Draw(t, "cf"))))
		default:
			p = append(p, bD(bE("$nosuchstage", 1))) // unrecognized → 16436 on both
		}
	}
	return p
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffAggregateSwitchNoDefaultCodes pins mongod's observable split: explicit no-default $switch
// reports classic 40066 in reshape stages, but 7158303 once evaluated by $group's SBE path.
func TestDiffAggregateSwitchNoDefaultCodes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{vdoc(0, value.Int32(1))})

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
			compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{vdoc(0, value.Int32(1))})

	noMatchSwitch := bD(bE("$switch", bD(bE("branches", bson.A{
		bD(bE("case", bD(bE("$eq", bson.A{"$v", int32(99)}))), bE("then", true)),
	}))))
	want := int32(mongoerr.CodeSwitchNoMatchNoDflt)
	filter := bD(bE("$expr", noMatchSwitch))
	oracleFind := runFind(t, b.oracle, coll, filter)
	monckoFind := runFind(t, b.moncko, coll, filter)
	compareResults(t, oracleFind, monckoFind)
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
		if !slices.Equal(res.got.errCodes, []int32{want}) {
			t.Fatalf("%s update writeErrors = %v, want [%d]", res.backend, res.got.errCodes, want)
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
		n := rapid.IntRange(0, 5).Draw(t, "alen")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genGroupScalar(t)
		}
		d.Set("arr", a)
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
			nn := rapid.IntRange(0, 4).Draw(t, "n_"+f)
			arr := make(value.Array, nn)
			for i := range arr {
				arr[i] = genGroupScalar(t)
			}
			d.Set(f, arr)
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
	n := rapid.IntRange(0, 4).Draw(t, "npairs")
	arr := make(bson.A, n)
	for i := range arr {
		arr[i] = genPairElem(t, arrayFormat)
	}
	return arr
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		n := rapid.IntRange(0, 4).Draw(t, "rn")
		a := make(value.Array, n)
		for i := range a {
			a[i] = genReshapeValue(t, depth-1)
		}
		return a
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
			compareResultsLogical(t, oracle, moncko)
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
		compareResultsLogical(t, oracle, moncko)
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
	compareResultsLogical(t, oracle, moncko)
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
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
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{doc})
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
	compareResults(t, oracle, moncko)
}

// --- $group differential ---

// genGroupDoc builds a corpus document for $group: a unique _id, an always-present small-int group key g
// (so the group key is a sortable scalar — off the multikey-sort gap), an accumulator input n (numeric or
// missing) for $sum/$avg, and an arbitrary scalar v for the comparison/collection accumulators
// ($min/$max/$first/$last/$push).
func genGroupDoc(t *rapid.T, id int, decimalMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "g"))))
	if rapid.IntRange(0, 3).Draw(t, "npresent") != 0 { // ~1/4 missing
		d.Set("n", genGroupSumInput(t, decimalMode))
	}
	if rapid.IntRange(0, 9).Draw(t, "vpresent") != 0 {
		d.Set("v", genGroupScalar(t))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// sumDoubles is a magnitude-spread double corpus for the $sum/$avg accumulator: fractions that compound
// rounding (0.1/0.2/0.3), values straddling the 2^53 exact-integer boundary, far-apart magnitudes
// (1e16 vs 0.1 — where naive left-to-right summation loses the small term but DoubleDoubleSummation
// keeps it), overflow-to-Inf magnitudes, and the NaN/±Inf/−0 specials.
var sumDoubles = []float64{
	0, 0.1, 0.2, 0.3, -0.1, 1.5, -2.5, 1, -1, 3.14159, 1e16, -1e16, 1e15, 1e8, 1e-8, 123456.789,
	9007199254740992, 9007199254740993, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64,
	math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1),
}

var sumFiniteDoubles = []float64{
	0, 0.1, 0.2, 0.3, -0.1, 1.5, -2.5, 1, -1, 3.14159, 1e16, -1e16, 1e15, 1e8, 1e-8, 123456.789,
	9007199254740992, 9007199254740993, math.MaxFloat64, -math.MaxFloat64, math.SmallestNonzeroFloat64,
	math.Copysign(0, -1),
}

// genSumInput draws a non-decimal numeric accumulator input: small/large int32 and int64 (exercising
// the exact getLong recovery and the int64-overflow→double path) and doubles from the magnitude-spread
// corpus plus fully random doubles (exercising the DoubleDoubleSummation compensation).
func genSumInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "nkind") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "n32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "n64")))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "n32big"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "n64big"))
	case 4, 5:
		return value.Double(rapid.SampledFrom(sumDoubles).Draw(t, "ndbl"))
	default:
		return value.Double(genFloat(t))
	}
}

func genFiniteSumInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "nfkind") {
	case 0:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "nf32")))
	case 1:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "nf64")))
	case 2:
		return value.Int32(rapid.Int32().Draw(t, "nf32big"))
	case 3:
		return value.Int64(rapid.Int64().Draw(t, "nf64big"))
	default:
		return value.Double(rapid.SampledFrom(sumFiniteDoubles).Draw(t, "nfdbl"))
	}
}

func genFiniteDecimal(t *rapid.T) value.Value {
	return rapid.SampledFrom([]value.Value{
		dmDec("0"), dmDec("1"), dmDec("-1"), dmDec("1.5"), dmDec("1.50"), dmDec("0.1"),
		dmDec("3.14159"), dmDec("9223372036854775808"), dmDec("1.0000000000000000000000000000001"),
	}).Draw(t, "ngdec")
}

func genGroupSumInput(t *rapid.T, decimalMode bool) value.Value {
	if !decimalMode {
		return genSumInput(t)
	}
	if rapid.IntRange(0, 3).Draw(t, "ngdecimal") == 0 {
		return genFiniteDecimal(t)
	}
	return genFiniteSumInput(t)
}

// genGroupScalar draws an accumulator-value scalar from the real BSON types. It omits only the
// MinKey/MaxKey sentinels: mongod mangles them into an empty document {} when they pass through a
// re-serializing stage inside a server-built array (e.g. {$push}→$sort), a non-contractual artifact of
// those internal-use-only types (moncko preserves them). Decimal is included — a decimal that ties in
// value with a double/int in $min/$max is handled by the keep-last accumulator rule. The types fully
// exercise $min/$max/$first/$last/$push.
func genGroupScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "gskind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "gsbool"))
	case 2:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "gsi32")))
	case 3:
		return value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "gsi64")))
	case 4:
		return value.Double(genFloat(t))
	case 5:
		return value.Str(genStr(t, "gsstr"))
	case 6:
		return genOID(t)
	case 7:
		return value.Datetime(int64(rapid.IntRange(-100000, 100000).Draw(t, "gsdt")))
	default:
		return rapid.SampledFrom(decimalSamples).Draw(t, "gsdec")
	}
}

// genGroupSpec builds a $group specification: an _id group key ("$g", null, or a constant) and a
// random subset of the implemented accumulators ($sum/$avg over the non-decimal numeric field n, $min/$max/
// $first/$last/$push over the scalar field v, $count, and a constant $sum). Occasionally it emits a
// deliberately invalid spec to pin the parse-error codes (missing _id 15955, _id twice 15948,
// accumulator-not-object 40234, two accumulators 40238, unknown accumulator 15952, $count-with-args
// 14). Known-but-unimplemented accumulators are never generated — the oracle implements them, so they
// are an implementation gap, not a parity case.
func genGroupSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "ginvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("c", bD(bE("$sum", int32(1))))),                                    // 15955 no _id
			bD(bE("_id", "$g"), bE("_id", "$g")),                                     // 15948 _id twice
			bD(bE("_id", "$g"), bE("c", int32(5))),                                   // 40234 accumulator not object
			bD(bE("_id", "$g"), bE("c", bD(bE("$sum", int32(1)), bE("$min", "$v")))), // 40238 two accumulators
			bD(bE("_id", "$g"), bE("c", bD(bE("$nope", int32(1))))),                  // 15952 unknown accumulator
			bD(bE("_id", "$g"), bE("c", bD(bE("$concatArrays", "$v")))),              // 15952 (array expression, not an accumulator in v8.0)
			bD(bE("_id", "$g"), bE("c", bD(bE("$setUnion", "$v")))),                  // 15952 (likewise)
			bD(bE("_id", "$g"), bE("c", bD(bE("$count", int32(1))))),                 // 14 $count takes no args
		}).Draw(t, "gbad")
	}
	spec := bson.D{}
	switch rapid.IntRange(0, 2).Draw(t, "idkind") {
	case 1:
		spec = append(spec, bE("_id", nil)) // single group
	default:
		spec = append(spec, bE("_id", "$g"))
	}
	accs := []struct {
		name, op string
		arg      any
	}{
		{"s", "$sum", "$n"}, {"av", "$avg", "$n"}, {"mn", "$min", "$v"}, {"mx", "$max", "$v"},
		{"f", "$first", "$v"}, {"l", "$last", "$v"}, {"ps", "$push", "$v"}, {"s1", "$sum", int32(1)},
	}
	for _, a := range accs {
		if rapid.Bool().Draw(t, "use_"+a.name) {
			spec = append(spec, bE(a.name, bD(bE(a.op, a.arg))))
		}
	}
	if rapid.Bool().Draw(t, "use_cnt") || len(spec) == 1 {
		spec = append(spec, bE("cnt", bD(bE("$count", bD()))))
	}
	return spec
}

// TestDiffGroupRapid: a random $group over a random corpus must produce the same groups on moncko and
// the oracle (value-exact, field-order-insensitive — compareResultsLogical; $push order is fixed by a
// leading $sort, and a trailing $sort orders the groups since mongod's group order is unspecified),
// and an invalid spec must fail with the same parse-error code.
func TestDiffGroupRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		decimalMode := rapid.Bool().Draw(t, "gdecimalMode")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genGroupDoc(t, i, decimalMode)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix the input order ($first/$last/$push determinism)
			bD(bE("$group", genGroupSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic zip compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

func groupDecimalDoc(id int, n value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("n", n)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffGroupDecimalAccumulators pins the Decimal128 branch of AccumulatorSum/AccumulatorAvg using
// MongoDB's own accumulator_test.cpp examples: pure decimal, decimal+int/long, and finite decimal+double.
// Double-derived NaN payload/cohort behavior (explicit double NaN or ±Inf cancellation) remains under the
// double→decimal byte boundary tracked in decimal-update-bytes.md, so these cases avoid NaN-producing
// non-decimal totals.
func TestDiffGroupDecimalAccumulators(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		vals []value.Value
	}{
		{"two decimals", []value.Value{dmDec("-10.100"), dmDec("20.200")}},
		{"long long decimal", []value.Value{value.Int64(10), value.Int64(10), dmDec("10.000")}},
		{"double decimal", []value.Value{value.Double(2.5), dmDec("2.5")}},
		{"double infinity decimal", []value.Value{value.Double(math.Inf(1)), dmDec("2.5")}},
		{"double negative infinity decimal", []value.Value{value.Double(math.Inf(-1)), dmDec("2.5")}},
		{"avg precise decimals", []value.Value{dmDec("-1234567890.1234567889"), dmDec("-1234567890.1234567891")}},
		{"avg precise mixed long decimal", []value.Value{value.Int64(1234567890123456788), value.Int64(1234567890123456789), dmDec("1234567890123456790.037037036703702")}},
		{"avg precise mixed double decimal", []value.Value{value.Double(1.0e22), dmDec("9999999999999999999999.9999999999")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			docs := make([]bson.Raw, len(c.vals))
			for i, v := range c.vals {
				docs[i] = groupDecimalDoc(i, v)
			}
			insertBoth(t, b, coll, docs)
			groupSpec := bD(
				bE("_id", nil),
				bE("s", bD(bE("$sum", "$n"))),
				bE("av", bD(bE("$avg", "$n"))),
			)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$sort", bD(bE("_id", 1)))),
					bD(bE("$group", groupSpec)),
				}),
				bE("cursor", bD()),
			)
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
		})
	}
}

// --- $setWindowFields differential (chunk 1: documents-window $sum/$avg/$min/$max/$count/$push) ---

// genWindowDoc builds a corpus document: a unique _id, a small-int partition key g, a UNIQUE sort key s
// (drawn from a permutation, so sortBy {s} is a total order within every partition — window membership
// and $push order are then deterministic and identical on both backends, with no reliance on mongod's
// unspecified within-partition tie order), a numeric field n for $sum/$avg, and a scalar v for
// $min/$max/$push.
func genWindowDoc(t *rapid.T, id, s int, decimalMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "wg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "wnpresent") != 0 { // ~1/4 missing
		if decimalMode {
			d.Set("n", genGroupSumInput(t, true))
		} else {
			d.Set("n", genSumInput(t))
		}
	}
	if rapid.IntRange(0, 9).Draw(t, "wvpresent") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genWindowScalar draws a $min/$max/$push value. Unlike genGroupScalar it keeps int32 as the only finite
// numeric type (doubles are only the non-finite NaN/±Inf, which never equal a finite int), so no two
// values can be value-equal yet byte-different. That sidesteps the engine-dependent cross-type tie-break
// of window $min/$max (windowMinMax's note), while still exercising the cross-canonical-type order
// (null < number < string < date) and same-type ordering. NaN/±Inf exercise the numeric-order extremes.
func genWindowScalar(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, "wskind") {
	case 0:
		return value.Null{}
	case 1:
		return value.Bool(rapid.Bool().Draw(t, "wsbool"))
	case 2:
		return value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "wsi32")))
	case 3:
		return value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "wsdbl"))
	case 4:
		return value.Str(genStr(t, "wsstr"))
	default:
		return value.Datetime(int64(rapid.IntRange(-100000, 100000).Draw(t, "wsdt")))
	}
}

// windowSpecs is the curated set of valid document-based window bounds plus nil (= no 'window' field, the
// default [unbounded, unbounded]). It exercises the non-removable executor (every left-unbounded form,
// including left-unbounded/right-bounded), the removable executor (every bounded form), and
// current/look-behind/look-ahead offsets. Every bound is forward-ordered (lower <= upper), so all are valid.
var windowSpecs = []any{
	nil,
	bD(bE("documents", bson.A{"unbounded", "unbounded"})),
	bD(bE("documents", bson.A{"unbounded", "current"})),
	bD(bE("documents", bson.A{"unbounded", 0})),
	bD(bE("documents", bson.A{"unbounded", 2})),
	bD(bE("documents", bson.A{"unbounded", -1})),
	bD(bE("documents", bson.A{"current", "unbounded"})),
	bD(bE("documents", bson.A{0, "unbounded"})),
	bD(bE("documents", bson.A{1, "unbounded"})),
	bD(bE("documents", bson.A{-2, "unbounded"})),
	bD(bE("documents", bson.A{"current", "current"})),
	bD(bE("documents", bson.A{-1, 1})),
	bD(bE("documents", bson.A{-2, 0})),
	bD(bE("documents", bson.A{0, 2})),
	bD(bE("documents", bson.A{-1, "current"})),
	bD(bE("documents", bson.A{"current", 2})),
	bD(bE("documents", bson.A{1, 3})),
	bD(bE("documents", bson.A{-3, -1})),
}

// genWindowOutputField builds one output statement {op: arg[, window: {...}]} with a random window.
func genWindowOutputField(t *rapid.T, op, arg string) bson.D {
	body := bson.D{}
	if op == "$count" {
		body = append(body, bE(op, bD()))
	} else {
		body = append(body, bE(op, arg))
	}
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "win_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// genWindowSpec builds a $setWindowFields spec: an optional partitionBy ($g or none), a sortBy on the
// unique key s (ascending or descending), and a random non-empty subset of the chunk-1 window operators.
// Occasionally it emits a deliberately invalid spec to pin the parse-error codes. Known-but-unimplemented
// operators and range-based windows are never generated — the oracle implements them, so they are an
// implementation gap (loud-115), not a parity case.
func genWindowSpec(t *rapid.T) any {
	if rapid.IntRange(0, 9).Draw(t, "winvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$nope", "$n")))))),                                                                                  // 9 unrecognized window function
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("$min", "$v")))))),                                                                 // 9 two functions
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("bogus", 1)))))),                                                                   // 9 unknown argument
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("documents", bson.A{1, -1})))))))),                                 // 5339900 bounds out of order
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("a", bD(bE("$sum", "$n"))), bE("a.b", bD(bE("$sum", "$n")))))),                                                  // 6307900 conflicting output paths
			bD(bE("partitionBy", "$g"), bE("sortBy", bD(bE("s", 1)))),                                                                                                           // 40414 missing output
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"))))), bE("bogus", 1)),                                                                   // 40415 unknown stage field
			bD(bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("documents", bson.A{-1, 1})))))))),                                                               // 5339901 doc bounds require sortBy
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$shift", bD(bE("output", "$v"), bE("by", 1))), bE("window", bD(bE("documents", bson.A{0, 0})))))))), // 9 $shift rejects a window
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$shift", bD(bE("output", "$v")))))))),                                                               // 9 $shift requires by
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$rank", bD()), bE("window", bD(bE("documents", bson.A{0, 0})))))))),                                 // 5371601 rank takes no other args
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$rank", 5)))))),                                                                                     // 5371603 rank value must be {}
			bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$denseRank", bD())))))),                                                               // 5371602 rank requires a single-element sortBy
		}).Draw(t, "wbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "wpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "wsortdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	out := bson.D{}
	ops := []struct{ name, op, arg string }{
		{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"},
		{"wmx", "$max", "$v"}, {"wp", "$push", "$v"}, {"wc", "$count", ""},
		{"wf", "$first", "$v"}, {"wl", "$last", "$v"},
	}
	for _, o := range ops {
		if rapid.Bool().Draw(t, "use_"+o.name) {
			out = append(out, bE(o.name, genWindowOutputField(t, o.op, o.arg)))
		}
	}
	if rapid.Bool().Draw(t, "use_wsh") { // $shift: positional, distinct {output, by, default} body
		shiftArgs := bD(bE("output", "$v"), bE("by", rapid.SampledFrom([]int{-2, -1, 1, 2}).Draw(t, "shby")))
		if rapid.Bool().Draw(t, "shhasdef") {
			shiftArgs = append(shiftArgs, bE("default", rapid.SampledFrom([]any{0, "shd", nil}).Draw(t, "shdef")))
		}
		out = append(out, bE("wsh", bD(bE("$shift", shiftArgs))))
	}
	// Rank functions take {} and no window; under this test's unique sortBy key they reduce to the
	// 1-based position (resetting per partition) — the tie behavior is exercised by TestDiffWindowRank.
	rankOps := []struct{ name, op string }{{"wrk", "$rank"}, {"wdr", "$denseRank"}, {"wdn", "$documentNumber"}}
	for _, o := range rankOps {
		if rapid.Bool().Draw(t, "use_"+o.name) {
			out = append(out, bE(o.name, bD(bE(o.op, bD()))))
		}
	}
	if len(out) == 0 {
		out = append(out, bE("wc", genWindowOutputField(t, "$count", "")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// genWindowRankDoc builds a corpus document for the rank differential: a unique _id, a partition key g,
// and a sort key s drawn from a SMALL range so sortBy ties are common. $rank/$denseRank assign equal
// ranks to tied documents, so each document's result is deterministic regardless of the (unspecified)
// order among tied documents — unlike $documentNumber, which is position-dependent and therefore not
// included here.
func genWindowRankDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "rg"))))
	switch rapid.IntRange(0, 4).Draw(t, "rspresent") {
	case 0:
		// leave s missing (~1/5) — missing/null sort together and tie for ranking (nullish equality)
	case 1:
		d.Set("s", value.Null{})
	default:
		d.Set("s", value.Int32(int32(rapid.IntRange(0, 3).Draw(t, "rs"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowRank: $rank/$denseRank over a tie-heavy sortBy must produce the same per-document rank on
// moncko and the oracle. The rank of a document depends only on its sortBy value (the count of smaller /
// distinct-smaller values), so it is well-defined even though the order among tied documents is
// unspecified; a trailing $sort on the unique _id orders the output for the compare.
func TestDiffWindowRank(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowRankDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "rpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "rdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		spec = append(spec, bE("output", bD(bE("rk", bD(bE("$rank", bD()))), bE("dr", bD(bE("$denseRank", bD()))))))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffWindowFields: a random $setWindowFields over a random corpus must produce the same per-document
// window results on moncko and the oracle (value-exact, field-order-insensitive — compareResultsLogical;
// $push array order is fixed by the total sortBy, and a trailing $sort on the unique _id orders the
// output for the zip compare). An invalid spec must fail with the same parse-error code.
func TestDiffWindowFields(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a uniform permutation gives each doc a unique sort key s
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		decimalMode := rapid.Bool().Draw(t, "wdecimalMode")
		for i := range docs {
			docs[i] = genWindowDoc(t, i, perm[i], decimalMode)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order
			bD(bE("$setWindowFields", genWindowSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the output for a deterministic zip compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

func windowDecimalDoc(id int, n value.Value) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(0))
	d.Set("s", value.Int32(int32(id)))
	d.Set("n", n)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowDecimalSumAvg pins Decimal128 $setWindowFields $sum/$avg over both non-removable
// left-unbounded and removable bounded windows. Cases mirror window_function_sum/avg tests: finite
// decimal totals, Decimal128 NaN/±Inf, one-sided double ±Inf with a decimal in the window (which returns
// Decimal128 infinities), and type narrowing after decimals leave a removable window. Double-derived NaN
// payload bytes remain under the decimal-update-bytes deferral.
func TestDiffWindowDecimalSumAvg(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		vals []value.Value
	}{
		{"finite decimal", []value.Value{dmDec("1.5"), value.Int32(2), dmDec("3.25"), value.Double(0.5)}},
		{"decimal nan inf", []value.Value{value.Int32(1), dmDec("NaN"), dmDec("Infinity"), value.Int32(3)}},
		{"decimal inf cancellation", []value.Value{dmDec("Infinity"), value.Int32(1), dmDec("-Infinity"), value.Int32(2)}},
		{"double inf with decimal", []value.Value{dmDec("1"), value.Double(math.Inf(1)), value.Int32(3)}},
		{"nonfinite decimal leaves", []value.Value{dmDec("NaN"), value.Double(1e16), value.Double(1), value.Double(-1e16)}},
		{"decimal leaves window", []value.Value{dmDec("-100000000000000000000000000000"), value.Double(1.5), dmDec("1"), value.Int32(2)}},
	}
	windowSpecs := []struct {
		name string
		spec bson.D
	}{
		{"left-unbounded", bD(bE("documents", bson.A{"unbounded", "current"}))},
		{"current-unbounded", bD(bE("documents", bson.A{"current", "unbounded"}))},
		{"bounded", bD(bE("documents", bson.A{-1, 1}))},
		{"current", bD(bE("documents", bson.A{"current", "current"}))},
	}
	for _, c := range cases {
		for _, wspec := range windowSpecs {
			t.Run(c.name+"/"+wspec.name, func(t *testing.T) {
				clearColl(t, b, coll)
				docs := make([]bson.Raw, len(c.vals))
				for i, v := range c.vals {
					docs[i] = windowDecimalDoc(i, v)
				}
				insertBoth(t, b, coll, docs)
				cmd := bD(
					bE("aggregate", coll),
					bE("pipeline", bson.A{
						bD(bE("$setWindowFields", bD(
							bE("sortBy", bD(bE("s", 1))),
							bE("output", bD(
								bE("ws", bD(bE("$sum", "$n"), bE("window", wspec.spec))),
								bE("wa", bD(bE("$avg", "$n"), bE("window", wspec.spec))),
							)),
						))),
						bD(bE("$sort", bD(bE("_id", 1)))),
					}),
					bE("cursor", bD()),
				)
				compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
			})
		}
	}
}

// genWindowStdDevDoc builds a corpus document for the left-unbounded window std-dev differential: a unique
// _id, a partition key g, a UNIQUE sort key s (a permutation value, for deterministic windows), and a
// numeric field x (sometimes missing/null → skipped). The non-removable Welford coerces every value to
// double immediately, so large int64 / fractional / non-finite values are all exercised: a non-finite
// value flows into the Welford and yields NaN (compareResultsLogical is NaN-tolerant) — there is no
// removable executor in this test, so no null-vs-NaN divergence to avoid.
func genWindowStdDevDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "swg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 8).Draw(t, "swxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3:
		d.Set("x", value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "swx32"))))
	case 4:
		d.Set("x", value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "swx64"))))
	case 5: // a large int64 (>2^53)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64}).Draw(t, "swx64b")))
	case 6:
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "swxf"))/7.0)) // a fractional double
	case 7:
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "swxd"))))
	default: // a non-finite double → NaN result (Welford)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "swxnf")))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// leftUnboundedWindowSpecs are the left-unbounded document windows (plus nil = the default
// [unbounded, unbounded]). $stdDev uses only these: mongod runs them through the non-removable
// AccumulatorStdDev, which a fresh Welford recompute matches in both value (within tolerance) and result
// type. Bounded/removable windows are covered separately by TestDiffWindowStdDevBounded because their
// incremental sum-of-squares slide decides the degenerate-zero type (NumberInt vs NumberDouble).
var leftUnboundedWindowSpecs = []any{
	nil,
	bD(bE("documents", bson.A{"unbounded", "unbounded"})),
	bD(bE("documents", bson.A{"unbounded", "current"})),
	bD(bE("documents", bson.A{"unbounded", 0})),
	bD(bE("documents", bson.A{"unbounded", 2})),
	bD(bE("documents", bson.A{"unbounded", -1})),
}

// genStdDevField builds a $stdDevPop/$stdDevSamp output statement over the field x with a random
// left-unbounded window.
func genStdDevField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, "$x"))
	if w := rapid.SampledFrom(leftUnboundedWindowSpecs).Draw(t, "sw_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// TestDiffWindowStdDev: random $stdDevPop/$stdDevSamp over left-unbounded documents windows must agree
// with the oracle BYTE-EXACTLY (compareResultsLogical). Window functions run the classic engine, so the
// non-removable executor is AccumulatorStdDev's sequential Welford, which windowStdDev replicates
// operation-for-operation (mongod's `if (delta != 0.0)` guard is a no-op: `mean += 0.0`/`m2 += 0.0` change
// nothing) — so m2, and therefore sqrt(m2/adjusted), are bit-identical. A unique sortBy key makes the
// windows deterministic; a trailing $sort on _id orders the output for the compare.
func TestDiffWindowStdDev(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowStdDevDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "swpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "swdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "use_sp") {
			out = append(out, bE("sp", genStdDevField(t, "$stdDevPop")))
		}
		if rapid.Bool().Draw(t, "use_ss") || len(out) == 0 {
			out = append(out, bE("ss", genStdDevField(t, "$stdDevSamp")))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields bounded-window $stdDevPop/$stdDevSamp (removable executor) ---

// genWindowStdDevBoundedDoc mirrors genWindowStdDevDoc but draws the numeric field x from a SMALL range
// [-3, 3], so repeated values are common — frequent all-equal windows exercise the removable executor's
// degenerate path, where the m2 slide's floating error decides between NumberInt 0 and a Double (the
// non-removable form never produces NumberInt 0). Only finite numerics; missing/null are skipped.
func genWindowStdDevBoundedDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "sbg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 9).Draw(t, "sbxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3, 4: // a small range — frequent all-equal windows exercise the degenerate-zero path
		d.Set("x", value.Int32(int32(rapid.IntRange(-3, 3).Draw(t, "sbx32"))))
	case 5:
		d.Set("x", value.Int64(int64(rapid.IntRange(-3, 3).Draw(t, "sbx64s"))))
	case 6: // a large int64 (>2^53): pins the type-exact _sum seed (AddLong, not a rounded AddDouble)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64, (int64(1) << 53) + 1}).Draw(t, "sbx64b")))
	case 7: // a fractional double
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "sbxf"))/7.0))
	case 8: // a moderate-magnitude double
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "sbxd"))))
	default: // a non-finite double → the whole window is null (nonfinite diversion)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "sbxnf")))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// boundedStdDevSpecs are bounded (removable-executor) document windows — every lower bound is non-unbounded
// (a position offset or 'current'), so $stdDev runs through the removable WindowFunctionStdDev slide.
// Single-document windows ([current,current] / [0,0]) and all-equal windows pin the degenerate NumberInt 0
// (population) and null (sample, adjustedCount 0).
var boundedStdDevSpecs = []bson.D{
	bD(bE("documents", bson.A{"current", "current"})),
	bD(bE("documents", bson.A{0, 0})),
	bD(bE("documents", bson.A{-1, 0})),
	bD(bE("documents", bson.A{0, 1})),
	bD(bE("documents", bson.A{-2, 0})),
	bD(bE("documents", bson.A{0, 2})),
	bD(bE("documents", bson.A{-1, 1})),
	bD(bE("documents", bson.A{-2, 2})),
	bD(bE("documents", bson.A{1, 3})),
	bD(bE("documents", bson.A{-3, -1})),
	bD(bE("documents", bson.A{"current", 2})),
	bD(bE("documents", bson.A{-1, "current"})),
}

// TestDiffWindowStdDevBounded: random $stdDevPop/$stdDevSamp over BOUNDED documents windows must agree
// with the oracle BYTE-EXACTLY (compareResultsLogical). moncko replays the removable executor's exact
// add/remove m2 slide on a DoubleDoubleSummation, so m2 is bit-identical to mongod's — which is what makes
// both the degenerate-zero NumberInt 0 (m2<0 / single-element population) AND the sqrt(m2/adjusted) Double
// reproduce exactly. A unique sortBy key makes the windows deterministic; a trailing $sort on _id orders
// the output.
func TestDiffWindowStdDevBounded(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowStdDevBoundedDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "sbpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "sbdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "sbuse_sp") {
			out = append(out, bE("sp", bD(bE("$stdDevPop", "$x"), bE("window", rapid.SampledFrom(boundedStdDevSpecs).Draw(t, "sbw_sp")))))
		}
		if rapid.Bool().Draw(t, "sbuse_ss") || len(out) == 0 {
			out = append(out, bE("ss", bD(bE("$stdDevSamp", "$x"), bE("window", rapid.SampledFrom(boundedStdDevSpecs).Draw(t, "sbw_ss")))))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields $locf (last-observation-carried-forward fill) ---

// genWindowLocfDoc builds a corpus document for the $locf differential: a unique _id, a partition key g,
// a UNIQUE sort key s (a permutation value, for deterministic forward-carry order), and a fill field val
// that is ~1/4 missing and otherwise a genWindowScalar (which itself is sometimes null) — so both kinds
// of nullish input (missing and null) are exercised alongside real int32/bool/string/date/non-finite
// values. $locf carries forward the last NON-nullish val; the result is the exact carried value, so the
// differential compares byte-exactly.
func genWindowLocfDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "lg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "lvpresent") != 0 { // ~1/4 missing (nullish, does not update the carry)
		d.Set("val", genWindowScalar(t))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowLocf: random $locf over a corpus must produce the same per-document carry-forward on
// moncko and the oracle (value-exact, field-order-insensitive — compareResultsLogical). $locf has fixed
// [unbounded, current] bounds and rejects an explicit window, so the result depends only on the partition
// order: when a sortBy is present the unique key s makes it deterministic; the no-sortBy case omits the
// partitionBy too (a single partition processed in the leading-$sort input order on both backends). The
// output is projected onto either a new field or the input field itself (overwrite). A trailing $sort on
// _id orders the output for the zip compare; the invalid branch pins the parse-error codes.
func TestDiffWindowLocf(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowLocfDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 9).Draw(t, "lvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))))))), // 9 $locf rejects a window
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("$sum", "$val")))))),                                                // 9 two functions
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$locf", "$val"), bE("bogus", 1)))))),                                                    // 9 unknown argument
			}).Draw(t, "lbad")
		} else {
			sp := bson.D{}
			outField := rapid.SampledFrom([]string{"filled", "val"}).Draw(t, "loutf") // new field or overwrite the input field
			if rapid.Bool().Draw(t, "lhassort") {
				if rapid.Bool().Draw(t, "lpart") {
					sp = append(sp, bE("partitionBy", "$g"))
				}
				dir := 1
				if rapid.Bool().Draw(t, "ldesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			}
			// else: no sortBy AND no partitionBy — a single partition in the leading-$sort input order,
			// deterministic on both backends (mongod inserts no $sort, moncko keeps input order).
			sp = append(sp, bE("output", bD(bE(outField, bD(bE("$locf", "$val"))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order (matters for the no-sortBy case)
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields $linearFill (linear interpolation fill) ---

// genWindowLinearFillDoc builds a corpus document for the $linearFill differential as a mutable
// *value.Document (the test mutates it per error mode): a unique _id, a partition key g, a UNIQUE sort
// key s (numeric or a date, per dateMode), and a fill field val that is ~2/5 nullish (missing or null,
// to be interpolated) and otherwise a finite int32/int64/double (a known point). An interpolated result
// is a double (approx-compared); a known point returns its exact fill value (byte-exact).
func genWindowLinearFillDoc(t *rapid.T, id, s int, dateMode bool) *value.Document {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fg"))))
	if dateMode {
		d.Set("s", value.Datetime(int64(s)*86400000)) // unique day offsets → a strictly increasing date key
	} else {
		d.Set("s", value.Int32(int32(s)))
	}
	// Fill values stay within the exactly-representable-double regime (|v| < 2^53), where moncko's float64
	// interpolation equals mongod's Value arithmetic exactly; a known point returns its exact value.
	switch rapid.IntRange(0, 5).Draw(t, "fvk") {
	case 0:
		// val missing (nullish → interpolated/filled)
	case 1:
		d.Set("val", value.Null{}) // null (nullish → interpolated/filled)
	case 2:
		d.Set("val", value.Int32(int32(rapid.IntRange(-100000, 100000).Draw(t, "fvi"))))
	case 3:
		d.Set("val", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "fvl"))))
	case 4:
		d.Set("val", value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "fvf"))/7.0)) // fractional
	default:
		d.Set("val", value.Double(float64(rapid.IntRange(-100, 100).Draw(t, "fvd"))))
	}
	return d
}

// TestDiffWindowLinearFill: random $linearFill over a corpus must agree with the oracle BYTE-EXACTLY
// (compareResultsLogical). The interpolation y1 + (x-x1)·((y2-y1)/(x2-x1)) is evaluated by moncko in
// float64 with the same operation tree and operand types (Date differences in exact-representable
// milliseconds) as mongod's Value arithmetic (ExpressionAdd/Subtract/Multiply/Divide), so every result —
// interpolated or a returned-as-is known point — is bit-identical for the finite numeric/Date corpus.
// Fill magnitudes stay below 2^53 (the corpus): beyond that, mongod's int64-intermediate arithmetic and
// moncko's float64 can differ in the last ULP (the documented int64-vs-double-intermediate boundary).
// The sortBy is the unique key s (numeric or a date) so the bracketing known points are deterministic;
// $linearFill rejects an explicit window and requires a single-element top-level sortBy, and descending
// sort is permitted (the interpolation is symmetric). A trailing $sort on _id orders the output for the
// zip compare. Three error modes pin the codes: an invalid parse (rejected window / missing sortBy / two
// functions / compound sortBy), a repeated sortBy value within a partition (6050106), and a non-numeric
// fill (TypeMismatch — mongod surfaces this either at the document's own type-check or via the
// interpolation's $subtract, both code 14).
func TestDiffWindowLinearFill(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "fmode") // 0 badParse, 1 repeatedSort, 2 stringFill, else valid
		dateMode := rapid.Bool().Draw(t, "fdate")
		nlo := 1
		if mode == 1 {
			nlo = 2 // repeatedSort needs at least two documents to collide on a sortBy value
		}
		n := rapid.IntRange(nlo, 8).Draw(t, "fndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a unique sort key per document
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		ds := make([]*value.Document, n)
		for i := range ds {
			ds[i] = genWindowLinearFillDoc(t, i, perm[i], dateMode)
		}
		switch mode {
		case 1: // repeatedSort: collapse to one partition and force two documents to share a sortBy value
			for _, d := range ds {
				d.Set("g", value.Int32(0))
			}
			sv, _ := ds[0].Get("s")
			ds[1].Set("s", sv)
		case 2: // stringFill: one document carries a non-numeric fill → TypeMismatch
			idx := rapid.IntRange(0, n-1).Draw(t, "fsidx")
			ds[idx].Set("val", value.Str(genStr(t, "fstr")))
		}
		docs := make([]bson.Raw, n)
		for i := range ds {
			raw, err := ds[i].ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if mode == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val"), bE("window", bD(bE("documents", bson.A{"unbounded", "unbounded"})))))))), // 9 $linearFill rejects a window
				bD(bE("output", bD(bE("f", bD(bE("$linearFill", "$val")))))),                                                   // 605001 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val"), bE("$sum", "$val")))))), // 9 two functions
				bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("f", bD(bE("$linearFill", "$val")))))),       // 605001 requires a single-element sortBy
			}).Draw(t, "fbad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "fpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "fdesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			sp = append(sp, bE("output", bD(bE("filled", bD(bE("$linearFill", "$val"))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

func windowLinearFillDecimalDoc(id int, s value.Value, val value.Value, hasVal bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("s", s)
	if hasVal {
		d.Set("val", val)
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowLinearFillDecimal pins the Decimal128 path in $linearFill. Mongod evaluates the
// interpolation formula through ordinary expression arithmetic, so a decimal fill value or decimal sortBy
// value promotes the interpolated result to Decimal128 and must compare byte-exactly.
func TestDiffWindowLinearFillDecimal(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		docs []bson.Raw
	}{
		{"decimal fill", []bson.Raw{
			windowLinearFillDecimalDoc(0, value.Int32(0), dmDec("1.00"), true),
			windowLinearFillDecimalDoc(1, value.Int32(1), value.Null{}, true),
			windowLinearFillDecimalDoc(2, value.Int32(2), dmDec("3.00"), true),
		}},
		{"decimal sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, dmDec("0.0"), value.Int32(1), true),
			windowLinearFillDecimalDoc(1, dmDec("0.5"), value.Null{}, true),
			windowLinearFillDecimalDoc(2, dmDec("1.0"), value.Int32(3), true),
		}},
		{"decimal fill date sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, value.Datetime(0), dmDec("1.00"), true),
			windowLinearFillDecimalDoc(1, value.Datetime(86400000), value.Null{}, true),
			windowLinearFillDecimalDoc(2, value.Datetime(2*86400000), dmDec("3.00"), true),
		}},
		{"decimal fill and sort", []bson.Raw{
			windowLinearFillDecimalDoc(0, dmDec("0.00"), dmDec("-1.50"), true),
			windowLinearFillDecimalDoc(1, dmDec("0.25"), value.Null{}, true),
			windowLinearFillDecimalDoc(2, dmDec("1.00"), dmDec("2.50"), true),
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			insertBoth(t, b, coll, c.docs)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$setWindowFields", bD(
						bE("sortBy", bD(bE("s", 1))),
						bE("output", bD(bE("filled", bD(bE("$linearFill", "$val"))))),
					))),
					bD(bE("$sort", bD(bE("_id", 1)))),
				}),
				bE("cursor", bD()),
			)
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
		})
	}
}

// --- $fill (desugar to $setWindowFields + $addFields) ---

// genFillNumeric draws a numeric-or-nullish fill field within the exactly-representable-double regime
// (|v| < 2^53), where $linearFill interpolation is byte-exact. The bool reports presence (false = missing,
// a nullish input that gets interpolated/filled).
func genFillNumeric(t *rapid.T, label string) (value.Value, bool) {
	switch rapid.IntRange(0, 4).Draw(t, "fn_"+label) {
	case 0:
		return nil, false // missing (nullish)
	case 1:
		return value.Null{}, true // null (nullish)
	case 2:
		return value.Int32(int32(rapid.IntRange(-100000, 100000).Draw(t, "fni_"+label))), true
	case 3:
		return value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "fnl_"+label))), true
	default:
		return value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "fnd_"+label)) / 7.0), true // fractional
	}
}

// genFillDoc builds a corpus document for the $fill differential: a unique _id, partition-key sources g
// (flat) and h.k (nested, for a dotted partitionByFields path), a UNIQUE sort key s (numeric or a date,
// per dateMode, for a deterministic method-fill order), and the fillable fields. 'lin' and the nested
// 'nf.v' (a dotted output target) are numeric-or-nullish in the byte-exact-interpolation regime; 'loc' and
// 'vv' are any scalar or nullish (locf carry-forward and the $ifNull value fill are byte-exact on every
// type). Each fill field is ~1/4–1/5 nullish so both kinds of nullish input are exercised against values.
func genFillDoc(t *rapid.T, id, s int, dateMode bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fg"))))
	h := value.NewDocument()
	h.Set("k", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "fhk")))) // nested partition-key source
	d.Set("h", h)
	if dateMode {
		d.Set("s", value.Datetime(int64(s)*86400000)) // strictly-increasing day offsets → a unique date key
	} else {
		d.Set("s", value.Int32(int32(s)))
	}
	if v, ok := genFillNumeric(t, "lin"); ok {
		d.Set("lin", v)
	}
	if rapid.IntRange(0, 3).Draw(t, "flocp") != 0 { // ~1/4 missing (does not update the locf carry)
		d.Set("loc", genWindowScalar(t))
	}
	if rapid.IntRange(0, 3).Draw(t, "fvvp") != 0 {
		d.Set("vv", genWindowScalar(t))
	}
	nf := value.NewDocument() // nf.v: a nested numeric-or-nullish field (a dotted OUTPUT target)
	if v, ok := genFillNumeric(t, "nf"); ok {
		nf.Set("v", v)
	}
	d.Set("nf", nf)
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genFillValue draws a 'value' output field's fill (the second $ifNull operand): a finite constant or an
// expression over the int32 field g (a field path or an $add), all byte-reproducible.
func genFillValue(t *rapid.T) any {
	switch rapid.IntRange(0, 4).Draw(t, "fv") {
	case 0:
		return int32(rapid.IntRange(-1000, 1000).Draw(t, "fvi"))
	case 1:
		return genStr(t, "fvs")
	case 2:
		return float64(rapid.IntRange(-1000, 1000).Draw(t, "fvd")) / 4.0
	case 3:
		return "$g" // a field-path expression
	default:
		return bD(bE("$add", bson.A{"$g", int32(rapid.IntRange(-10, 10).Draw(t, "fva"))})) // an operator expression
	}
}

// TestDiffFill: random $fill over a corpus must agree with the oracle BYTE-EXACTLY (compareResultsLogical,
// NaN-double-tolerant). $fill is pure parse-time sugar — mongod desugars it to a $setWindowFields (method
// fields: locf→$locf, linear→$linearFill) followed by an $addFields (value fields: {$ifNull: ["$f",
// value]}); moncko performs the identical desugar, so the backends compute the same result whenever the
// underlying window/addFields ops agree (already oracle-verified). The corpus keeps $linearFill in its
// byte-exact regime (|v| < 2^53, a unique sort key). Method fills need a deterministic order: linear
// always carries a single-element sortBy (605001 otherwise); locf needs a sortBy whenever the stream is
// partitioned (else its single-partition order is the leading-$sort input order, deterministic on both).
// A trailing $sort on _id orders the output for the zip compare.
//
// The valid path widens the desugar surface: every partition form (none / partitionBy string / partitionBy
// object / partitionByFields flat / partitionByFields DOTTED / partitionByFields multi-field — exercising
// the setNestedField-replicating object builder), value fills by both constant and EXPRESSION (the raw
// element embedded into $ifNull), a dotted nested OUTPUT field (nf.v), and arbitrary mixes of all three
// methods across fields. A dedicated value-only branch pins the subtlety that a value-only $fill discards
// the $setWindowFields entirely — so a correctly-typed but invalid sortBy (direction 2) must NOT error.
// mode 0 pins the parse-error codes (including 6050204 winning over 605001 when both partitions are given
// with a sortBy-less linear field — the conflict check precedes the $setWindowFields parse).
func TestDiffFill(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		dateMode := rapid.Bool().Draw(t, "fdate")
		n := rapid.IntRange(1, 8).Draw(t, "fndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- { // Fisher-Yates: a unique sort key per document
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genFillDoc(t, i, perm[i], dateMode)
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 6).Draw(t, "fmode") == 0 {
			spec = rapid.SampledFrom([]any{
				int32(5),                                // 9       stage spec is not an object
				bD(bE("output", int32(5))),              // 14      'output' is not an object
				bD(bE("output", bD())),                  // 6050203 empty output object
				bD(bE("output", bD(bE("a", int32(5))))), // 6050200 output spec is not an object
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"), bE("value", 1)))))),                                                    // 6050201 both method and value
				bD(bE("output", bD(bE("a", bD(bE("method", "bogus")))))),                                                                   // 6050202 method not locf/linear
				bD(bE("output", bD(bE("a", bD(bE("nope", 1)))))),                                                                           // 40415   unknown output-spec field
				bD(bE("output", bD(bE("a", bD(bE("method", int32(5))))))),                                                                  // 14      'method' is not a string
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("bogus", 1)),                                                    // 40415   unknown top-level field
				bD(bE("sortBy", bD(bE("s", 1)))),                                                                                           // 40414   missing required 'output'
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionBy", "$g"), bE("partitionByFields", bson.A{"g"})),     // 6050204 both partitions
				bD(bE("output", bD(bE("lin", bD(bE("method", "linear"))))), bE("partitionBy", "$g"), bE("partitionByFields", bson.A{"g"})), // 6050204 wins over 605001 (conflict check precedes SWF parse)
				bD(bE("output", bD(bE("lin", bD(bE("method", "linear")))))),                                                                // 605001 linear requires a sortBy
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("sortBy", int32(5))),                                            // 14 sortBy not an object
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionBy", int32(5))),                                       // 14 partitionBy neither object nor string
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionByFields", int32(5))),                                 // 14 partitionByFields not an array
				bD(bE("output", bD(bE("a", bD(bE("method", "locf"))))), bE("partitionByFields", bson.A{int32(5)})),                         // 14 partitionByFields element not a string
			}).Draw(t, "fbad")
		} else if rapid.IntRange(0, 11).Draw(t, "fvonly") == 0 {
			// A value-only $fill discards the $setWindowFields and ALL of its sortBy/partition validation:
			// only the $addFields runs, so a correctly-typed but semantically-invalid sortBy (direction 2,
			// which sortLess would reject if the SWF were built) must NOT error.
			spec = bD(
				bE("output", bD(bE("vv", bD(bE("value", genFillValue(t)))))),
				bE("sortBy", bD(bE("s", 2))),
			)
		} else {
			sp := bson.D{}
			// Each fillable field picks an independent method valid for its value domain (linear only for the
			// numeric-domain fields, which avoids a runtime type error). lin/nf.v are numeric; loc/vv are any.
			targets := []struct {
				field   string
				numeric bool
			}{{"lin", true}, {"loc", false}, {"vv", false}, {"nf.v", true}}
			out := bson.D{}
			var hasLinear, hasMethod bool
			for _, tg := range targets {
				if !rapid.Bool().Draw(t, "finc_"+tg.field) {
					continue
				}
				methods := []string{"locf", "value"}
				if tg.numeric {
					methods = []string{"linear", "locf", "value"}
				}
				switch rapid.SampledFrom(methods).Draw(t, "fm_"+tg.field) {
				case "linear":
					out = append(out, bE(tg.field, bD(bE("method", "linear"))))
					hasLinear, hasMethod = true, true
				case "locf":
					out = append(out, bE(tg.field, bD(bE("method", "locf"))))
					hasMethod = true
				case "value":
					out = append(out, bE(tg.field, bD(bE("value", genFillValue(t)))))
				}
			}
			if len(out) == 0 {
				out = append(out, bE("vv", bD(bE("value", genFillValue(t))))) // 'output' must have >=1 field
			}
			part := rapid.IntRange(0, 5).Draw(t, "fpart")
			// Method fills need a deterministic order: linear ALWAYS requires a single sortBy; any method
			// (locf/linear) over a partitioned stream needs one too (else its single-partition order = the
			// leading-$sort input order).
			extraSort := rapid.Bool().Draw(t, "fsort")
			useSort := hasLinear || (hasMethod && part != 0) || extraSort
			switch part {
			case 1:
				sp = append(sp, bE("partitionBy", "$g")) // string form
			case 2:
				sp = append(sp, bE("partitionBy", bD(bE("x", "$g")))) // object expression form
			case 3:
				sp = append(sp, bE("partitionByFields", bson.A{"g"})) // flat
			case 4:
				sp = append(sp, bE("partitionByFields", bson.A{"h.k"})) // dotted (nested partition key)
			case 5:
				sp = append(sp, bE("partitionByFields", bson.A{"g", "h.k"})) // multi-field, one dotted
			}
			if useSort {
				dir := 1
				if rapid.Bool().Draw(t, "fdesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // deterministic input order (matters for the no-sortBy locf case)
			bD(bE("$fill", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $densify (all bounds modes / numeric & date types; only NumberDecimal deferred — densify-modes.md) ---

// TestDiffDensify: random $densify must agree with the oracle byte-exactly (compareResultsLogical).
// $densify desugars to a $sort + a generative $_internalDensify that fills gaps in the `field` on a step
// grid; moncko ports that streaming state machine, so this exercises the full surface:
//   - bounds: explicit [lo,hi), 'partition' (each partition's own [min,max)), and 'full' (the global
//     [min,max], inclusive) — partitioned OR not (partitioned 'full' triggers mongod's duplicate quirk:
//     a partition seen after the global min is tracked at globalMin-step, so the finish pass regenerates
//     its on-grid reals — the simulation reproduces it);
//   - numeric types int32 / int64 / FRACTIONAL double (tenths — c/10 is inexact, so incr(decr(lo)) != lo,
//     exercising the data-dependent gap-front vs finish anchor chain);
//   - DATE densification with fixed-duration units (day/hour/minute — c maps to dateBase + c·spacingMs) and
//     calendar units (month/quarter/year — day-spaced reals so the calendar dateAdd grid generates points).
//
// The corpus covers gaps, on-grid coincidence (dedup via table-advancement), off-grid / out-of-bounds
// reals, nullish pass-through, and EMPTY input (non-partitioned explicit still generates the full grid). A
// trailing $sort by (v[, p], _id) gives a total order for the zip compare (a generated doc lacks _id but is
// uniquely keyed by (v, p), except a partitioned-'full' duplicate, where the generated doc's missing _id
// sorts before the real). mode 0 pins the parse-error codes.
func TestDiffDensify(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		errorMode := rapid.IntRange(0, 4).Draw(t, "dmode") == 0
		// Date mode: densify a Date field with a fixed-duration (day/hour/minute) or calendar (month/quarter/
		// year) unit — both work in every bounds mode (the streaming simulation reproduces the data-dependent
		// anchor chain).
		dateMode := !errorMode && rapid.Bool().Draw(t, "ddate")
		calendarDate := dateMode && rapid.Bool().Draw(t, "dcal")
		bc := 0 // valid-path bounds: 0 explicit [lo,hi], 1 "partition", 2 "full"
		if !errorMode {
			bc = rapid.IntRange(0, 2).Draw(t, "dbc")
		}
		partBounds, fullBounds := bc == 1, bc == 2
		// 'partition' bounds REQUIRE partitionByFields; full (and explicit) may be partitioned or not — the
		// simulation reproduces the partitioned-'full' duplicate quirk faithfully.
		partitioned := partBounds || rapid.Bool().Draw(t, "dpart")
		// Numeric value/bound/step type: int32, int64, or FRACTIONAL double (tenths — c/10 is inexact, so
		// incr(decr(lo)) != lo, exercising the data-dependent anchor chain). Date mode uses an int32/int64 step.
		dblMode := !dateMode && rapid.Bool().Draw(t, "ddbl")
		useInt64 := !dblMode && rapid.Bool().Draw(t, "dint64")
		const dateBase = int64(1_000_000_000_000) // 2001-09-09
		var unit string
		var spacingMs int64 // ms between consecutive candidate instants
		if dateMode {
			ui := rapid.IntRange(0, 2).Draw(t, "dunit")
			if calendarDate {
				// Space the real instants by a large day-multiple (NOT the true calendar length) so the grid
				// spans several units and generates points; the dateAdd grid (calendar) won't align with the
				// day-spaced reals, so there is no on-grid coincidence — that just leaves the grid generation
				// itself (the dateAdd chain) under test, which is the byte-exact concern.
				unit = []string{"month", "quarter", "year"}[ui]
				spacingMs = []int64{40, 120, 400}[ui] * 86400000
			} else {
				unit = []string{"day", "hour", "minute"}[ui]
				spacingMs = []int64{86400000, 3600000, 60000}[ui] // == unit length → c land on the grid (dedup)
			}
		}
		mkVal := func(c int) value.Value {
			switch {
			case dateMode:
				return value.Datetime(dateBase + int64(c)*spacingMs)
			case dblMode:
				return value.Double(float64(c) / 10.0)
			default:
				return value.Int32(int32(c))
			}
		}
		mkBound := func(c int) any {
			switch {
			case dateMode:
				return bson.DateTime(dateBase + int64(c)*spacingMs)
			case dblMode:
				return float64(c) / 10.0
			case useInt64:
				return int64(c)
			default:
				return int32(c)
			}
		}
		step := rapid.IntRange(1, 4).Draw(t, "dstep")
		lo := rapid.IntRange(-4, 4).Draw(t, "dlo")
		hi := lo + step*rapid.IntRange(1, 6).Draw(t, "dk") // hi > lo, explicit grid ≤ 6 points

		// Distinct v candidates (shuffled) so every real densify value is unique → the trailing (v, p, _id)
		// sort is a total order. For explicit bounds the candidates straddle [lo-3, hi+3] so some land on the
		// grid (dedup) and some fall off / out of bounds; for 'partition'/'full' bounds the grid is data-driven
		// (each partition's own [min, max), or the global [min, max]), so a wider fixed range suffices.
		candLo, candHi := lo-3, hi+3
		if partBounds || fullBounds {
			candLo, candHi = -10, 10
		}
		cands := make([]int, 0, candHi-candLo+1)
		for x := candLo; x <= candHi; x++ {
			cands = append(cands, x)
		}
		for i := len(cands) - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "dshuf")
			cands[i], cands[j] = cands[j], cands[i]
		}
		n := rapid.IntRange(0, 8).Draw(t, "dn") // includes 0 (empty input)
		docs := make([]bson.Raw, 0, n)
		for i := 0; i < n; i++ {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if partitioned {
				d.Set("p", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "dp"))))
			}
			switch rapid.IntRange(0, 6).Draw(t, "dvk") { // ~1/3 nullish (pass-through), else a distinct int
			case 0:
				// v missing
			case 1:
				d.Set("v", value.Null{})
			default:
				d.Set("v", mkVal(cands[i]))
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs = append(docs, raw)
		}
		if len(docs) > 0 { // n==0 is the empty-input case (the cleared collection is already empty)
			insertBoth(t, b, coll, docs)
		}

		var spec any
		if errorMode {
			spec = rapid.SampledFrom([]any{
				int32(5),             // 9       stage spec is not an object
				bD(bE("field", "v")), // 40414   missing required 'range'
				bD(bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)})))),                                      // 40414 missing required 'field'
				bD(bE("field", int32(5)), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)})))),               // 14 field not a string
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(10)}))), bE("z", 1)),        // 40415 unknown top-level field
				bD(bE("field", "v"), bE("range", bD(bE("bounds", bson.A{int32(0), int32(10)})))),                                          // 40414 missing 'step'
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1))))),                                                               // 40414 missing 'bounds'
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(0)), bE("bounds", bson.A{int32(0), int32(10)})))),                    // 5733401 step not positive
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(-2)), bE("bounds", bson.A{int32(0), int32(10)})))),                   // 5733401 step negative
				bD(bE("field", "v"), bE("range", bD(bE("step", "x"), bE("bounds", bson.A{int32(0), int32(10)})))),                         // 14 step not numeric
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), int32(5), int32(10)})))),          // 5733403 not two elements
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(10), int32(0)})))),                    // 5733402 not ascending
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int64(0), int64(10)})))),                    // 5876900 step int32 vs bounds int64
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("unit", "day"), bE("bounds", bson.A{int32(0), int32(10)})))), // 5733409 numeric bounds with unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{int32(0), "x"})))),                          // 5733406 array[1] not numeric
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", bson.A{"a", "b"})))),                               // 5946800 explicit bounds neither numeric nor dates
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", "bogus")))),                                        // 5946802 bounds string not full/partition
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", int32(5))))),                                       // 5733404 bounds wrong shape
				bD(bE("field", "v"), bE("range", bD(bE("step", 1.5), bE("unit", "day"), bE("bounds", "full")))),                           // 6586400 non-integral step with unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("unit", "bogus"), bE("bounds", "full")))),                    // 9 unknown time unit
				bD(bE("field", "v"), bE("range", bD(bE("step", int32(1)), bE("bounds", "partition")))),                                    // 5733408 'partition' bounds without partitionByFields
				bD(bE("field", "v"), bE("partitionByFields", bson.A{"v"}), bE("range", bD(bE("step", int32(1)), bE("bounds", "full")))),   // 8993000 partitionByFields includes the densified field
			}).Draw(t, "dbad")
		} else {
			sp := bson.D{bE("field", "v")}
			if partitioned {
				sp = append(sp, bE("partitionByFields", bson.A{"p"}))
			}
			// step type matches the value/bound type (5876900 for numeric bounds); date mode requires a
			// whole-number step (int32/int64).
			stepV := any(int32(step))
			switch {
			case dblMode:
				stepV = float64(step) / 10.0
			case useInt64:
				stepV = int64(step)
			}
			rng := bson.D{bE("step", stepV)}
			if dateMode {
				rng = append(rng, bE("unit", unit))
			}
			switch {
			case partBounds:
				rng = append(rng, bE("bounds", "partition"))
			case fullBounds:
				rng = append(rng, bE("bounds", "full"))
			default:
				rng = append(rng, bE("bounds", bson.A{mkBound(lo), mkBound(hi)}))
			}
			sp = append(sp, bE("range", rng))
			spec = sp
		}

		sortKey := bson.D{bE("v", 1)}
		if partitioned {
			sortKey = append(sortKey, bE("p", 1))
		}
		sortKey = append(sortKey, bE("_id", 1))
		pipeline := bson.A{
			bD(bE("$densify", spec)),
			bD(bE("$sort", sortKey)), // total order for the zip compare (generated docs uniquely keyed by v[, p])
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields $addToSet (set-valued, compared order-insensitively) ---

// genWindowAddToSetDoc builds a corpus document for the $addToSet differential: a unique _id, a partition
// key g, a UNIQUE sort key s (a permutation value, for deterministic windows), and a set field v that is
// ~1/4 missing and otherwise drawn from disjoint small domains (null, bool, a small-range int32, a
// small-domain string) — duplicates within a domain exercise dedup, and the disjoint domains avoid a
// cross-type value tie so the kept representative is unambiguous (Int32 is the only numeric type).
func genWindowAddToSetDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "asg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "asvpresent") != 0 { // ~1/4 missing (skipped by $addToSet)
		switch rapid.IntRange(0, 3).Draw(t, "asvk") {
		case 0:
			d.Set("v", value.Null{}) // null is kept (only missing is skipped)
		case 1:
			d.Set("v", value.Bool(rapid.Bool().Draw(t, "asvb")))
		case 2:
			d.Set("v", value.Str(rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "asvs")))
		default:
			d.Set("v", value.Int32(int32(rapid.IntRange(-2, 2).Draw(t, "asvi"))))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowAddToSet: random $addToSet over documents windows (the full bounded + unbounded pool)
// must agree with the oracle on the per-document SET of distinct values (compared order-insensitively by
// value via compareGroupSet — mongod's $addToSet order is non-contractual). A unique sortBy key makes
// the windows deterministic; a trailing $sort on _id orders the output. The corpus deliberately includes
// missing inputs over bounded windows: the differential confirms whether the removable executor's
// no-missing-filter (window_function_add_to_set.h) is observable in the serialized result.
func TestDiffWindowAddToSet(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowAddToSetDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "aspart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "asdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		spec = append(spec, bE("output", bD(bE("st", genWindowOutputField(t, "$addToSet", "$v")))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareGroupSet(t, b, cmd, "st")
	})
}

// --- $setWindowFields $percentile/$median (exact nearest-rank over the window) ---

// genWindowPercentileDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value, for
// deterministic windows), and a finite numeric field x (int32/int64/double, sometimes null/missing →
// skipped). Only finite numerics are used: a NaN's position in mongod's flat_multiset is not contractual
// (windowPercentile's note), which is out of scope here.
func genWindowPercentileDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "pwg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 6).Draw(t, "pwxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Int64(int64(rapid.IntRange(-20, 20).Draw(t, "pwx64"))))
	case 3:
		d.Set("x", value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, "pwxf"))/7.0)) // fractional
	case 4: // a large int64 (>2^53): the nearest-rank selection coerces it to double on both sides
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 5}).Draw(t, "pwxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "pwx32"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genWindowPercentileField builds a $percentile (random p) or $median output body with a random window
// (the full bounded + unbounded pool — both executors share the exact nearest-rank getValue). The
// percentiles stay STRICTLY below 1.0: the pinned mongo:8.0 release computes the window percentile via
// computeTrueRank without the p>=1.0 → n-1 guard (added later on v8.0), so p==1.0 reads one past the end
// of its sorted multiset and returns DBL_MIN garbage (non-deterministic UB), whereas moncko returns the
// spec-correct max. That single boundary is excluded from the differential; every p in [0, 1) is exact.
func genWindowPercentileField(t *rapid.T, median bool) bson.D {
	var inner bson.D
	if median {
		inner = bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"))))
	} else {
		p := rapid.SampledFrom([]bson.A{{0.5}, {0.25, 0.75}, {0.0, 0.5, 0.9}, {0.1, 0.9}, {0.99}, {0.0}}).Draw(t, "pwp")
		inner = bD(bE("$percentile", bD(bE("input", "$x"), bE("p", p), bE("method", "approximate"))))
	}
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "pww"); w != nil {
		inner = append(inner, bE("window", w))
	}
	return inner
}

// TestDiffWindowPercentile: random $percentile/$median over documents windows must agree with the oracle
// BYTE-EXACTLY (compareResultsLogical) — the nearest-rank percentile selects a window input value coerced
// to double, which is bit-identical to the oracle's (for these window sizes, under the t-digest delta).
// The {input, p, method} body reuses the $group
// accumulator parse, so its codes are pinned by TestDiffGroupPercentileRapid; the invalid branch here
// pins the window-wrapper-specific codes (a sibling/unknown argument is "unexpected argument", and the
// reused method/p validations surface in the window context). A unique sortBy key makes the windows
// deterministic; a trailing $sort on _id orders the output.
func TestDiffWindowPercentile(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowPercentileDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 7).Draw(t, "pwinvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"))), bE("bogus", 1)))))),                                                    // 9 unexpected argument
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"))), bE("$median", bD(bE("input", "$x"), bE("method", "approximate")))))))), // 9 sibling function = unexpected argument
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "exact")))))))),                                                                          // 2 bad method
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("method", "approximate")))))))),                                                                                          // 40414 missing p
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{1.5}), bE("method", "approximate")))))))),                                                                    // 7750303 p out of range
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"), bE("p", bson.A{0.5})))))))),                                                                        // 40415 median: p is unknown
			}).Draw(t, "pwbad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "pwpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "pwdesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			out := bson.D{}
			if rapid.Bool().Draw(t, "pwuse_pc") {
				out = append(out, bE("pc", genWindowPercentileField(t, false)))
			}
			if rapid.Bool().Draw(t, "pwuse_md") || len(out) == 0 {
				out = append(out, bE("md", genWindowPercentileField(t, true)))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields $expMovingAvg (left-unbounded exponential moving average) ---

// genWindowExpMovingAvgDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value,
// for a deterministic incremental order), and a finite numeric field x (int32/int64/integer-double/
// fractional-double, sometimes null/missing → skipped). Only finite numerics are used (a NaN/Inf would
// propagate through the recurrence; out of scope for the relative-tolerance compare).
func genWindowExpMovingAvgDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "emag"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 6).Draw(t, "emaxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "emax64"))))
	case 3:
		d.Set("x", value.Double(float64(rapid.IntRange(-10000000, 10000000).Draw(t, "emaxf"))/7.0)) // a fractional double
	case 4: // a large int64 (>2^53)
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), math.MaxInt64}).Draw(t, "emaxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "emax32"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowExpMovingAvg: random $expMovingAvg (N or alpha form) over the left-unbounded window must
// agree with the oracle within a relative tolerance (compareResultsApprox — mongod carries the recurrence
// in Decimal128 and rounds to double, moncko replays it in float64, so only the low bits differ; the
// first value is exact). $expMovingAvg fixes its bounds to [unbounded, current] (rejecting a 'window'
// field) and requires a sortBy; the invalid branch pins the FailedToParse codes for the rejected window,
// bad N/alpha, wrong field count, missing sortBy, and unrecognized field. A unique sortBy key makes the
// incremental order deterministic; a trailing $sort on _id orders the output.
func TestDiffWindowExpMovingAvg(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowExpMovingAvgDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if rapid.IntRange(0, 7).Draw(t, "emainvalid") == 0 {
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3))), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))))))), // 9 rejects a window (exactly one argument)
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x")))))))),                                                                                // 9 needs two fields
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 0)))))))),                                                                    // 9 N > 0
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 2.5)))))))),                                                                  // 9 N integer
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("alpha", 1.5)))))))),                                                              // 9 alpha range
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3), bE("alpha", 0.5)))))))),                                                  // 9 three fields
				bD(bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("N", 3)))))))),                                                                                                  // 9 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$expMovingAvg", bD(bE("input", "$x"), bE("bogus", 1)))))))),                                                                // 9 unrecognized field
			}).Draw(t, "emabad")
		} else {
			sp := bson.D{}
			if rapid.Bool().Draw(t, "emapart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			dir := 1
			if rapid.Bool().Draw(t, "emadesc") {
				dir = -1
			}
			sp = append(sp, bE("sortBy", bD(bE("s", dir))))
			var arg bson.D
			if rapid.Bool().Draw(t, "emaNform") {
				arg = bD(bE("input", "$x"), bE("N", rapid.SampledFrom([]int{1, 2, 3, 5, 8}).Draw(t, "emaN")))
			} else {
				arg = bD(bE("input", "$x"), bE("alpha", rapid.SampledFrom([]float64{0.1, 0.25, 0.3, 0.5, 0.75, 0.9}).Draw(t, "emaA")))
			}
			sp = append(sp, bE("output", bD(bE("ema", bD(bE("$expMovingAvg", arg))))))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsApprox(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

func windowExpMovingAvgDecimalDoc(id int, x value.Value, hasX bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(0))
	d.Set("s", value.Int32(int32(id)))
	if hasX {
		d.Set("x", x)
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func bsonDecimal(s string) bson.Decimal128 {
	d := dmDec(s).(value.Decimal)
	return bson.NewDecimal128(d.H, d.L)
}

// TestDiffWindowExpMovingAvgDecimal pins $expMovingAvg's Decimal128 recurrence and result typing: mongod
// returns doubles until a decimal input has appeared in the prefix, then returns Decimal128 results.
func TestDiffWindowExpMovingAvgDecimal(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	cases := []struct {
		name string
		docs []bson.Raw
		arg  bson.D
	}{
		{"decimal appears after ints", []bson.Raw{
			windowExpMovingAvgDecimalDoc(0, value.Int32(1), true),
			windowExpMovingAvgDecimalDoc(1, value.Int32(3), true),
			windowExpMovingAvgDecimalDoc(2, dmDec("5.0"), true),
			windowExpMovingAvgDecimalDoc(3, value.Null{}, true),
			windowExpMovingAvgDecimalDoc(4, value.Int64(7), true),
		}, bD(bE("input", "$x"), bE("N", 3))},
		{"decimal alpha", []bson.Raw{
			windowExpMovingAvgDecimalDoc(0, dmDec("1.00"), true),
			windowExpMovingAvgDecimalDoc(1, value.Int64(3), true),
			windowExpMovingAvgDecimalDoc(2, dmDec("5.00"), true),
			windowExpMovingAvgDecimalDoc(3, value.Int32(9), true),
		}, bD(bE("input", "$x"), bE("alpha", bsonDecimal("0.25")))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearColl(t, b, coll)
			insertBoth(t, b, coll, c.docs)
			cmd := bD(
				bE("aggregate", coll),
				bE("pipeline", bson.A{
					bD(bE("$setWindowFields", bD(
						bE("sortBy", bD(bE("s", 1))),
						bE("output", bD(bE("ema", bD(bE("$expMovingAvg", c.arg))))),
					))),
					bD(bE("$sort", bD(bE("_id", 1)))),
				}),
				bE("cursor", bD()),
			)
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
		})
	}
}

// --- $setWindowFields $integral / $derivative (trapezoidal integral, endpoint slope) ---

// genWindowUnitDoc builds a corpus document for the $integral/$derivative differential: a unique _id, a
// partition key g, the sortBy x value sVal (a strictly increasing numeric or Date, passed in so spacing
// varies), and a finite numeric input y (int32/int64/fractional-double). yNull forces y to null (to pin
// the null-input error codes); otherwise y is always present and numeric for the valid path.
func genWindowUnitDoc(t *rapid.T, id int, sVal value.Value, yNull bool) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "udg"))))
	d.Set("s", sVal)
	if yNull {
		d.Set("y", value.Null{})
	} else {
		// y stays within the exactly-representable-double regime (|v| < 2^53): there moncko's float64
		// trapezoid arithmetic equals mongod's int64-intermediate arithmetic exactly. (Beyond 2^53 the two
		// can differ in the last ULP — a genuine int64-vs-double-intermediate gap, not a correctness bug.)
		switch rapid.IntRange(0, 3).Draw(t, "udyk") {
		case 0:
			d.Set("y", value.Int32(int32(rapid.IntRange(-2000, 2000).Draw(t, "udy32"))))
		case 1:
			d.Set("y", value.Int64(int64(rapid.IntRange(-1000000, 1000000).Draw(t, "udy64"))))
		case 2:
			d.Set("y", value.Double(float64(rapid.IntRange(-1000000, 1000000).Draw(t, "udyf"))/7.0)) // fractional
		default:
			d.Set("y", value.Double(float64(rapid.IntRange(-200, 200).Draw(t, "udyd"))/10.0))
		}
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowIntegralDerivative: random $integral (trapezoidal) and $derivative (endpoint slope) over
// documents windows must agree with the oracle BYTE-EXACTLY (compareResultsLogical). $derivative is a
// deterministic divide of operands that are bit-identical within the corpus's exactly-representable-double
// regime (|v| < 2^53); $integral reads its running DoubleDoubleSummation off the replayed removable
// add/remove slide (slideIntegral), so its compensated sum matches mongod's. (Beyond 2^53 a numeric int64
// input lands in mongod's int64-intermediate arithmetic and moncko's float64 can differ in the last ULP —
// the documented boundary; the corpus stays below it.) An empty/single-document $derivative is null and a
// single-document no-unit $integral is the exact NumberInt 0. A numeric sortBy uses no 'unit'; a Date
// sortBy requires one (the result re-expresses
// the 1/ms or ms-area in 1/unit or unit-area). The sortBy x values are strictly increasing with varied
// gaps, so the trapezoid widths and slope denominators are exercised (not just consecutive-integer
// spacing). Error modes pin: parse codes (no-window $derivative, year/bogus/non-string unit, missing
// input, unexpected/compound args, missing sortBy); a unit/sortBy-type mismatch (5624900/5624901/5423901/
// 5423902); and a null input (5624903 for $derivative, 5423900 for $integral).
func TestDiffWindowIntegralDerivative(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	derivWins := []bson.D{
		bD(bE("documents", bson.A{-1, 0})),
		bD(bE("documents", bson.A{0, 1})),
		bD(bE("documents", bson.A{-2, 0})),
		bD(bE("documents", bson.A{0, 2})),
		bD(bE("documents", bson.A{-1, 1})),
		bD(bE("documents", bson.A{"unbounded", "current"})),
	}
	units := []string{"millisecond", "second", "minute", "hour", "day", "week"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "udmode") // 0 badParse, 1 wrongUnit, 2 nullInput, else valid
		dateMode := rapid.Bool().Draw(t, "uddate")
		n := rapid.IntRange(1, 8).Draw(t, "udn")
		cum := 0
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			cum += rapid.IntRange(1, 5).Draw(t, "udgap") // strictly increasing, varied spacing
			var sVal value.Value
			if dateMode {
				sVal = value.Datetime(int64(cum) * 3600000)
			} else {
				sVal = value.Int32(int32(cum))
			}
			docs[i] = genWindowUnitDoc(t, i, sVal, mode == 2 && i == 0) // nullInput: doc 0 carries a null y
		}
		insertBoth(t, b, coll, docs)

		var spec any
		if mode == 0 { // parse-error probes (all FailedToParse 9, except the year unit which is 5490710)
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$derivative", bD(bE("input", "$y")))))))),                                                                  // 9 $derivative requires explicit window bounds
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", "year")))))))),                                                // 5490710 unit too large
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", "fortnight")))))))),                                           // 9 unknown unit
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("unit", 5)))))))),                                                     // 9 unit not a string
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("unit", "hour")))))))),                                                                   // 9 missing input
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y"), bE("bogus", 1)))))))),                                                    // 9 unexpected argument
				bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y")))))))),                                                      // 9 non-compound sortBy
				bD(bE("output", bD(bE("w", bD(bE("$integral", bD(bE("input", "$y")))))))),                                                                                                  // 9 requires a sortBy
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$derivative", bD(bE("input", "$y"))), bE("window", bD(bE("documents", bson.A{0, 1}))), bE("bogus", 1)))))), // 9 unexpected top-level argument
			}).Draw(t, "udbad")
		} else {
			useUnit := dateMode
			if mode == 1 { // wrongUnit: mismatch the unit-ness against the sortBy type
				useUnit = !dateMode
			}
			mkArg := func() bson.D {
				a := bD(bE("input", "$y"))
				if useUnit {
					a = append(a, bE("unit", rapid.SampledFrom(units).Draw(t, "udunit")))
				}
				return a
			}
			sp := bson.D{}
			if mode == 2 { // nullInput: single partition so doc 0's null y is in the window
				dir := 1
				if rapid.Bool().Draw(t, "udnulldesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
				var of bson.D
				if rapid.Bool().Draw(t, "udnulli") {
					of = bD(bE("$integral", mkArg())) // default [unbounded,unbounded] → 5423900
				} else {
					of = bD(bE("$derivative", mkArg()), bE("window", bD(bE("documents", bson.A{"unbounded", "current"})))) // 5624903
				}
				sp = append(sp, bE("output", bD(bE("w", of))))
			} else {
				if rapid.Bool().Draw(t, "udpart") {
					sp = append(sp, bE("partitionBy", "$g"))
				}
				dir := 1
				if rapid.Bool().Draw(t, "uddesc") {
					dir = -1
				}
				sp = append(sp, bE("sortBy", bD(bE("s", dir))))
				out := bson.D{}
				if rapid.Bool().Draw(t, "uduse_i") {
					ifield := bD(bE("$integral", mkArg()))
					if rapid.Bool().Draw(t, "udihaswin") {
						ifield = append(ifield, bE("window", rapid.SampledFrom(derivWins).Draw(t, "udiwin")))
					}
					out = append(out, bE("intg", ifield))
				}
				if rapid.Bool().Draw(t, "uduse_d") || len(out) == 0 {
					dfield := bD(bE("$derivative", mkArg()), bE("window", rapid.SampledFrom(derivWins).Draw(t, "uddwin")))
					out = append(out, bE("deriv", dfield))
				}
				sp = append(sp, bE("output", out))
			}
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields N family ($minN/$maxN/$firstN/$lastN) over documents windows ---

// genWindowNDoc: a unique _id, a partition key g, a UNIQUE sort key s (a permutation value, for
// deterministic windows), and a single-type int32 field x (sometimes null/missing). int32 is the only
// numeric type so $minN/$maxN ordering ties are byte-identical (which equal instance is kept is then
// immaterial); $minN/$maxN skip nullish, $firstN/$lastN keep window order and map missing→null.
func genWindowNDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "nwg"))))
	d.Set("s", value.Int32(int32(s)))
	switch rapid.IntRange(0, 4).Draw(t, "nwxk") {
	case 0:
		// x missing
	case 1:
		d.Set("x", value.Null{})
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "nwx"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genWindowNField builds a $minN/$maxN/$firstN/$lastN output statement {op: {input, n}, window?}.
func genWindowNField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, bD(bE("input", "$x"), bE("n", int32(rapid.IntRange(1, 4).Draw(t, "nwn_"+op))))))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "nww_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// genWindowNSpec builds a $setWindowFields spec exercising the N family, occasionally a deliberately
// invalid one to pin the parse / n-value codes (window functions use the CLASSIC validateN codes
// 5787902/5787903/5787908, not $group's SBE 7548606; an array spec is the object-expected 5787900, not
// $group's structural 40237).
func genWindowNSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "nwinvalid") == 0 {
		op := rapid.SampledFrom([]string{"$minN", "$maxN", "$firstN", "$lastN"}).Draw(t, "nwbadop")
		sb := bD(bE("sortBy", bD(bE("s", 1))))
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(0))))))))),                      // n=0 → 5787908
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(-2))))))))),                     // n<0 → 5787908
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", 2.5)))))))),                           // fractional → 5787903
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", "x")))))))),                           // non-numeric → 5787902
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x")))))))),                                         // missing n → 5787906
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("n", int32(2))))))))),                                         // missing input → 5787907
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)), bE("bad", int32(1))))))))), // unknown arg → 5787901
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, int32(5))))))),                                                      // spec not object → 5787900/5787801
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("r", bD(bE(op, bson.A{int32(1), int32(2)})))))),                                    // array spec → 5787900 (no 40237 in window)
			append(sb, bE("output", bD(bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)))), bE("nope", int32(1))))))),                      // unexpected window-fn arg → 9
		}).Draw(t, "nwbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "nwpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "nwdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	out := bson.D{}
	for _, oc := range []struct{ field, op string }{{"rmn", "$minN"}, {"rmx", "$maxN"}, {"rfn", "$firstN"}, {"rln", "$lastN"}} {
		if rapid.Bool().Draw(t, "nwuse_"+oc.field) {
			out = append(out, bE(oc.field, genWindowNField(t, oc.op)))
		}
	}
	if len(out) == 0 {
		out = append(out, bE("rmn", genWindowNField(t, "$minN")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// TestDiffWindowN: random $minN/$maxN/$firstN/$lastN over documents windows must agree with the oracle on
// the per-document arrays (value-exact, array-order-sensitive) and on the parse/n-value error codes.
func TestDiffWindowN(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowNDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowNSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields top/bottom family ($top/$bottom/$topN/$bottomN) over documents windows ---

// genWindowTBDoc: a unique _id, partition key g, UNIQUE window sort key s, an inner sort field t (small
// range → ties, resolved by appending the unique _id to the inner sortBy), and an output payload o.
func genWindowTBDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "twg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "twtk") != 0 {
		d.Set("t", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "twt"))))
	}
	if rapid.IntRange(0, 4).Draw(t, "twok") != 0 {
		d.Set("o", value.Int32(int32(rapid.IntRange(0, 20).Draw(t, "two"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genWindowTBSpec builds a $setWindowFields spec exercising the top/bottom family. The inner sortBy ends
// in the unique _id (a total order → no within-window ties → deterministic boundary outputs).
func genWindowTBSpec(t *rapid.T) any {
	op := rapid.SampledFrom([]string{"$top", "$bottom", "$topN", "$bottomN"}).Draw(t, "twop")
	single := op == "$top" || op == "$bottom"
	innerSort := rapid.SampledFrom([]bson.D{
		bD(bE("t", 1), bE("_id", 1)), bD(bE("t", -1), bE("_id", 1)), bD(bE("_id", 1)), bD(bE("_id", -1)),
	}).Draw(t, "twinner")
	output := rapid.SampledFrom([]any{"$o", "$_id", "$$ROOT"}).Draw(t, "twout")
	inner := bson.D{bE("output", output), bE("sortBy", innerSort)}
	if !single {
		inner = append(inner, bE("n", int32(rapid.IntRange(1, 4).Draw(t, "twn"))))
	}
	body := bD(bE(op, inner))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "tww"); w != nil {
		body = append(body, bE("window", w))
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "twpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	dir := 1
	if rapid.Bool().Draw(t, "twdesc") {
		dir = -1
	}
	spec = append(spec, bE("sortBy", bD(bE("s", dir))))
	spec = append(spec, bE("output", bD(bE("r", body))))
	return spec
}

// TestDiffWindowTopBottom: random $top/$bottom/$topN/$bottomN over documents windows must agree with the
// oracle on the per-document boundary output values (value-exact, array-order-sensitive).
func TestDiffWindowTopBottom(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowTBDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowTBSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields range-based windows (select by sortBy value, not document position) ---

// genWindowRangeDoc: a unique _id, partition key g, a SPARSE unique sort key s (distinct values drawn
// from a wider range so range windows include varying document counts and have gaps), a numeric field n
// for $sum/$avg, and a scalar v for $min/$max/$push.
func genWindowRangeDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "rwg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 3).Draw(t, "rwnp") != 0 {
		d.Set("n", genSumInput(t))
	}
	if rapid.IntRange(0, 9).Draw(t, "rwvp") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// rangeWindowSpecs is the curated set of valid range-based window bounds: 'unbounded'/'current'/numeric
// (including fractional) offsets applied to the sortBy value. Forward-ordered so all are valid.
var rangeWindowSpecs = []any{
	bD(bE("range", bson.A{"unbounded", "unbounded"})),
	bD(bE("range", bson.A{"unbounded", "current"})),
	bD(bE("range", bson.A{"unbounded", 2})),
	bD(bE("range", bson.A{"current", "unbounded"})),
	bD(bE("range", bson.A{-2, "unbounded"})),
	bD(bE("range", bson.A{"current", "current"})),
	bD(bE("range", bson.A{-2, 2})),
	bD(bE("range", bson.A{-1, 3})),
	bD(bE("range", bson.A{0, 5})),
	bD(bE("range", bson.A{-3, 0})),
	bD(bE("range", bson.A{-1, 1})),
	bD(bE("range", bson.A{-1.5, 1.5})),
	bD(bE("range", bson.A{-0.5, 2.5})),
}

// genRangeField builds an output statement {op: arg, window: {range: …}} for an op over a range window.
func genRangeWinField(t *rapid.T, name, op, arg string) bson.D {
	var body bson.D
	if op == "$count" {
		body = bD(bE(op, bD()))
	} else {
		body = bD(bE(op, arg))
	}
	body = append(body, bE("window", rapid.SampledFrom(rangeWindowSpecs).Draw(t, "rwwin_"+name)))
	return body
}

// genWindowRangeSpec builds a $setWindowFields spec using range windows (sortBy must be ascending),
// occasionally a deliberately invalid one to pin the range sortBy / bounds codes.
func genWindowRangeSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "rwinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("sortBy", bD(bE("s", -1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))),              // 8947401 range needs ascending sortBy
			bD(bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))),                                             // 5339902 range needs a sortBy
			bD(bE("sortBy", bD(bE("s", 1), bE("_id", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1})))))))), // 5339902 range needs a single-field sortBy
			bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{2, -2})))))))),               // 5339900 bounds out of order
		}).Draw(t, "rwbad")
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "rwpart") {
		spec = append(spec, bE("partitionBy", "$g"))
	}
	spec = append(spec, bE("sortBy", bD(bE("s", 1)))) // range requires an ascending sortBy
	out := bson.D{}
	ops := []struct{ name, op, arg string }{
		{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"}, {"wmx", "$max", "$v"},
		{"wp", "$push", "$v"}, {"wc", "$count", ""}, {"wf", "$first", "$v"}, {"wl", "$last", "$v"},
	}
	for _, o := range ops {
		if rapid.Bool().Draw(t, "rwuse_"+o.name) {
			out = append(out, bE(o.name, genRangeWinField(t, o.name, o.op, o.arg)))
		}
	}
	if rapid.Bool().Draw(t, "rwuse_n") { // a $minN over a range window exercises the N family + range spans
		out = append(out, bE("wn", bD(bE("$minN", bD(bE("input", "$v"), bE("n", int32(2)))), bE("window", rapid.SampledFrom(rangeWindowSpecs).Draw(t, "rwnwin")))))
	}
	if len(out) == 0 {
		out = append(out, bE("wc", genRangeWinField(t, "wc", "$count", "")))
	}
	spec = append(spec, bE("output", out))
	return spec
}

// TestDiffWindowRange: random range-based windows ($sum/$avg/$min/$max/$count/$push/$first/$last/$minN)
// over a sparse unique ascending sortBy must agree with the oracle per-document (value-exact,
// field-order-insensitive). The window is selected by sortBy VALUE, so the sparse key creates windows of
// varying size; a trailing $sort on _id orders the output. Invalid specs pin the range parse codes.
func TestDiffWindowRange(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		used := map[int]bool{}
		svals := make([]int, n)
		for i := range svals {
			for {
				x := rapid.IntRange(0, 4*n).Draw(t, "sval")
				if !used[x] {
					used[x], svals[i] = true, x
					break
				}
			}
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowRangeDoc(t, i, svals[i])
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$setWindowFields", genWindowRangeSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields range windows with a time 'unit' (calendar dateAdd boundaries) ---

// genWindowRangeUnitDoc mirrors genWindowRangeDoc but with a Date sortBy s (passed in, strictly
// increasing) — the corpus for time-unit range windows. n is the byte-exact $sum/$avg input, v the
// $min/$max/$push scalar.
func genWindowRangeUnitDoc(t *rapid.T, id int, sMillis int64) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "ruwg"))))
	d.Set("s", value.Datetime(sMillis))
	if rapid.IntRange(0, 3).Draw(t, "ruwnp") != 0 {
		d.Set("n", genSumInput(t))
	}
	if rapid.IntRange(0, 9).Draw(t, "ruwvp") != 0 {
		d.Set("v", genWindowScalar(t))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// TestDiffWindowRangeUnit: time-unit range windows ({range: [lo,hi], unit: U}) over an ascending Date
// sortBy must agree with the oracle per-document (value-exact, field-order-insensitive — the window is
// selected by calendar-dateAdd boundaries, so membership and the byte-exact $sum slide depend on moncko's
// dateAdd matching mongod's). The Date keys are day-spaced with varied gaps and the units span fixed
// (day/week) and calendar (month/quarter/year) lengths. Error modes pin: the parse codes (fractional/
// bogus/non-string unit, bounds out of order, an extra window field) and the runtime 5429413 for a
// unitless range over a Date sortBy.
func TestDiffWindowRangeUnit(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	unitRangeSpecs := []bson.D{
		bD(bE("range", bson.A{"unbounded", "unbounded"}), bE("unit", "day")),
		bD(bE("range", bson.A{"unbounded", "current"}), bE("unit", "week")),
		bD(bE("range", bson.A{"current", "unbounded"}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 1}), bE("unit", "week")),
		bD(bE("range", bson.A{-2, 0}), bE("unit", "week")),
		bD(bE("range", bson.A{0, 1}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 0}), bE("unit", "month")),
		bD(bE("range", bson.A{-1, 1}), bE("unit", "month")),
		bD(bE("range", bson.A{0, 1}), bE("unit", "quarter")),
		bD(bE("range", bson.A{-1, 0}), bE("unit", "year")),
		bD(bE("range", bson.A{"current", "current"}), bE("unit", "day")),
		bD(bE("range", bson.A{-5, 5}), bE("unit", "day")),
	}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		mode := rapid.IntRange(0, 9).Draw(t, "ruwmode") // 0 badParse, 1 noUnitOnDate, else valid
		n := rapid.IntRange(1, 8).Draw(t, "ruwndocs")
		base := int64(1577836800000) // 2020-01-01T00:00:00Z
		cum := int64(0)
		docs := make([]bson.Raw, n)
		for i := 0; i < n; i++ {
			cum += int64(rapid.IntRange(1, 12).Draw(t, "ruwgap")) // strictly increasing, varied day gaps
			docs[i] = genWindowRangeUnitDoc(t, i, base+cum*86400000)
		}
		insertBoth(t, b, coll, docs)

		var spec any
		switch mode {
		case 0: // parse-error probes
			spec = rapid.SampledFrom([]any{
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1.5, 1}), bE("unit", "day")))))))),               // 9 must be an integer
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", "fortnight")))))))),           // 9 unknown unit
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", 5)))))))),                     // 9 unit not a string
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{2, -2}), bE("unit", "day")))))))),                 // 5339900 bounds out of order
				bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}), bE("unit", "day"), bE("bogus", 1)))))))), // 9 unit cannot have other fields besides range
			}).Draw(t, "ruwbad")
		case 1: // a unitless range over a Date sortBy parses, then fails at runtime
			spec = bD(bE("sortBy", bD(bE("s", 1))), bE("output", bD(bE("w", bD(bE("$sum", "$n"), bE("window", bD(bE("range", bson.A{-1, 1}))))))))
		default:
			sp := bson.D{}
			if rapid.Bool().Draw(t, "ruwpart") {
				sp = append(sp, bE("partitionBy", "$g"))
			}
			sp = append(sp, bE("sortBy", bD(bE("s", 1)))) // range requires an ascending sortBy
			out := bson.D{}
			ops := []struct{ name, op, arg string }{
				{"ws", "$sum", "$n"}, {"wa", "$avg", "$n"}, {"wmn", "$min", "$v"}, {"wmx", "$max", "$v"},
				{"wp", "$push", "$v"}, {"wc", "$count", ""}, {"wf", "$first", "$v"}, {"wl", "$last", "$v"},
			}
			for _, o := range ops {
				if rapid.Bool().Draw(t, "ruwuse_"+o.name) {
					var body bson.D
					if o.op == "$count" {
						body = bD(bE(o.op, bD()))
					} else {
						body = bD(bE(o.op, o.arg))
					}
					body = append(body, bE("window", rapid.SampledFrom(unitRangeSpecs).Draw(t, "ruwwin_"+o.name)))
					out = append(out, bE(o.name, body))
				}
			}
			if len(out) == 0 {
				out = append(out, bE("wc", bD(bE("$count", bD()), bE("window", rapid.SampledFrom(unitRangeSpecs).Draw(t, "ruwwin0")))))
			}
			sp = append(sp, bE("output", out))
			spec = sp
		}

		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $setWindowFields $covariancePop/$covarianceSamp over documents windows ---

// genWindowCovNum draws a finite numeric (int32/int64/finite double, small range) for a covariance
// input; non-finite values are out of scope (windowCovariance's note).
func genWindowCovNum(t *rapid.T, label string) value.Value {
	switch rapid.IntRange(0, 5).Draw(t, label+"k") {
	case 0:
		return value.Int64(int64(rapid.IntRange(-30, 30).Draw(t, label+"64")))
	case 1:
		return value.Double(float64(rapid.IntRange(-30, 30).Draw(t, label+"d")))
	case 2:
		return value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, label+"f")) / 7.0) // fractional
	case 3: // a large int64 (>2^53): the means use a type-exact RemovableSum (AddLong), so still byte-exact
		return value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 3}).Draw(t, label+"b"))
	default:
		return value.Int32(int32(rapid.IntRange(-30, 30).Draw(t, label+"32")))
	}
}

// genWindowCovDoc: a unique _id, partition key g, UNIQUE sort key s, and the finite numeric pair (x, y)
// (each sometimes missing → that document's pair is not counted, like mongod's validateValue).
func genWindowCovDoc(t *rapid.T, id, s int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "cwg"))))
	d.Set("s", value.Int32(int32(s)))
	if rapid.IntRange(0, 4).Draw(t, "cwxp") != 0 {
		d.Set("x", genWindowCovNum(t, "cwx"))
	}
	if rapid.IntRange(0, 4).Draw(t, "cwyp") != 0 {
		d.Set("y", genWindowCovNum(t, "cwy"))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// genWindowCovField builds a $covariancePop/$covarianceSamp output statement over the pair [$x, $y] with
// a random documents window.
func genWindowCovField(t *rapid.T, op string) bson.D {
	body := bD(bE(op, bson.A{"$x", "$y"}))
	if w := rapid.SampledFrom(windowSpecs).Draw(t, "cw_"+op); w != nil {
		body = append(body, bE("window", w))
	}
	return body
}

// TestDiffWindowCovariance: random $covariancePop/$covarianceSamp over documents windows must agree with
// the oracle BYTE-EXACTLY (compareResultsLogical). windowCovariance replays mongod's online single-pass
// add/remove covariance over the removable slide (the means as DoubleDouble RemovableSums, cXY a
// DoubleDoubleSummation), so the compensated sums match bit-for-bit. Covariance's getValue is shared by
// both executors and is always Double, so all window forms are exercised.
func TestDiffWindowCovariance(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		for i := n - 1; i > 0; i-- {
			j := rapid.IntRange(0, i).Draw(t, "perm")
			perm[i], perm[j] = perm[j], perm[i]
		}
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genWindowCovDoc(t, i, perm[i])
		}
		insertBoth(t, b, coll, docs)
		spec := bson.D{}
		if rapid.Bool().Draw(t, "cwpart") {
			spec = append(spec, bE("partitionBy", "$g"))
		}
		dir := 1
		if rapid.Bool().Draw(t, "cwdesc") {
			dir = -1
		}
		spec = append(spec, bE("sortBy", bD(bE("s", dir))))
		out := bson.D{}
		if rapid.Bool().Draw(t, "cwuse_cp") {
			out = append(out, bE("cp", genWindowCovField(t, "$covariancePop")))
		}
		if rapid.Bool().Draw(t, "cwuse_cs") || len(out) == 0 {
			out = append(out, bE("cs", genWindowCovField(t, "$covarianceSamp")))
		}
		spec = append(spec, bE("output", out))
		pipeline := bson.A{
			bD(bE("$setWindowFields", spec)),
			bD(bE("$sort", bD(bE("_id", 1)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- N-accumulators ($minN/$maxN/$firstN/$lastN) differential. The input field x is a single numeric
// type (int32) plus null/missing, so $minN/$maxN ordering ties are byte-identical (which equal
// instance is kept is then immaterial); $minN/$maxN skip nullish, $firstN/$lastN keep order and map
// missing→null. The leading $sort fixes the input order for $firstN/$lastN. ---

func genNAccDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "nag"))))
	switch rapid.IntRange(0, 4).Draw(t, "naxk") {
	case 0:
		// x missing
	case 1:
		d.Set("x", value.Null{})
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(0, 9).Draw(t, "nax"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func genNAccSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "nainvalid") == 0 {
		op := rapid.SampledFrom([]string{"$minN", "$maxN", "$firstN", "$lastN"}).Draw(t, "nabadop")
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(0))))))),                      // n=0 → 5787908
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(-2))))))),                     // n<0 → 5787908
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", 2.5)))))),                           // fractional → 5787903
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", "x")))))),                           // non-numeric → 5787902
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x")))))),                                         // missing n → 5787906
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("n", int32(2))))))),                                         // missing input → 5787907
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bD(bE("input", "$x"), bE("n", int32(2)), bE("bad", int32(1))))))), // unknown arg → 5787901
			bD(bE("_id", "$g"), bE("r", bD(bE(op, int32(5))))),                                                      // spec not object → 5787900/5787801
			bD(bE("_id", "$g"), bE("r", bD(bE(op, bson.A{int32(1), int32(2)})))),                                    // array spec → 40237 (unary check precedes the N parser)
		}).Draw(t, "nabad")
	}
	spec := bson.D{bE("_id", "$g")}
	for _, oc := range []struct{ field, op string }{{"rmn", "$minN"}, {"rmx", "$maxN"}, {"rfn", "$firstN"}, {"rln", "$lastN"}} {
		if rapid.Bool().Draw(t, "nause_"+oc.field) {
			k := int32(rapid.IntRange(1, 5).Draw(t, "nak_"+oc.field))
			spec = append(spec, bE(oc.field, bD(bE(oc.op, bD(bE("input", "$x"), bE("n", k))))))
		}
	}
	if len(spec) == 1 {
		spec = append(spec, bE("rmn", bD(bE("$minN", bD(bE("input", "$x"), bE("n", int32(2)))))))
	}
	return spec
}

// TestDiffGroupNRapid: random $minN/$maxN/$firstN/$lastN over a curated corpus must agree with the
// oracle on the grouped arrays (value-exact, order-sensitive) and on the parse/validation error codes.
func TestDiffGroupNRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genNAccDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix input order ($firstN/$lastN determinism)
			bD(bE("$group", genNAccSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $top/$bottom/$topN/$bottomN differential. $top/$topN keep the first n in sortBy order,
// $bottom/$bottomN the last n; a missing sort field sorts as null and a missing output upconverts to
// null. Every sortBy ENDS WITH the unique _id, so the sort order is total: a sort-key tie on s/t is
// broken deterministically and the boundary selection + output order are fully defined. (When the sort
// key genuinely ties, mongod's tie order is non-contractual — SBE differs from the classic multimap's
// FIFO — so the corpus avoids that, the same way the $min/$max and N-accumulator corpora do.) ---

func genTopBottomDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "tbg"))))
	switch rapid.IntRange(0, 4).Draw(t, "tbsk") {
	case 0:
		// s missing → sorts as null
	case 1:
		d.Set("s", value.Null{})
	default:
		d.Set("s", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "tbs")))) // small range → ties
	}
	if rapid.IntRange(0, 3).Draw(t, "tbtk") != 0 {
		d.Set("t", value.Int32(int32(rapid.IntRange(0, 4).Draw(t, "tbt")))) // second sort field
	}
	if rapid.IntRange(0, 4).Draw(t, "tbok") != 0 {
		d.Set("o", value.Int32(int32(rapid.IntRange(0, 20).Draw(t, "tbo")))) // output payload, sometimes missing
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func genTopBottomSpec(t *rapid.T) any {
	if rapid.IntRange(0, 6).Draw(t, "tbinvalid") == 0 {
		sb := bD(bE("s", 1))
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", int32(5))))),                                                                           // spec not object → 5788001
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("output", "$_id"), bE("sortBy", sb)))))),                                         // N missing n → 5788003
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("sortBy", sb)))))),                                            // missing output → 5788004
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id")))))),                                        // missing sortBy → 5788005
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", sb), bE("bad", int32(1))))))), // unknown arg → 5788002
			bD(bE("_id", "$g"), bE("r", bD(bE("$top", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", sb)))))),                       // single + n → 5788002
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(0)), bE("output", "$_id"), bE("sortBy", sb)))))),                      // n=0 → 7548606
			bD(bE("_id", "$g"), bE("r", bD(bE("$bottomN", bD(bE("n", 2.5), bE("output", "$_id"), bE("sortBy", sb)))))),                        // fractional n → 7548606
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", bD(bE("s", int32(0))))))))),   // bad direction 0 → 15975
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bD(bE("n", int32(2)), bE("output", "$_id"), bE("sortBy", bD(bE("s", int32(2))))))))),   // bad direction 2 → 15975
			bD(bE("_id", "$g"), bE("r", bD(bE("$topN", bson.A{1, 2})))),                                                                       // array spec → 40237 (unary check precedes the top/bottom parser)
		}).Draw(t, "tbbad")
	}
	op := rapid.SampledFrom([]string{"$top", "$bottom", "$topN", "$bottomN"}).Draw(t, "tbop")
	single := op == "$top" || op == "$bottom"
	// Each sortBy ends with the unique _id → a total order (no observable ties; see the section note).
	sortBy := rapid.SampledFrom([]bson.D{
		bD(bE("s", 1), bE("_id", 1)), bD(bE("s", -1), bE("_id", 1)),
		bD(bE("s", 1), bE("t", -1), bE("_id", 1)), bD(bE("t", 1), bE("s", -1), bE("_id", -1)),
		bD(bE("_id", 1)), bD(bE("_id", -1)),
	}).Draw(t, "tbsort")
	output := rapid.SampledFrom([]any{"$_id", "$o", "$$ROOT"}).Draw(t, "tbout")
	inner := bson.D{bE("output", output), bE("sortBy", sortBy)}
	if !single {
		inner = append(inner, bE("n", int32(rapid.IntRange(1, 4).Draw(t, "tbn"))))
	}
	var id any = "$g"
	if rapid.Bool().Draw(t, "tbsingleid") {
		id = nil // a single group
	}
	return bD(bE("_id", id), bE("r", bD(bE(op, inner))))
}

// TestDiffGroupTopBottomRapid: random $top/$bottom/$topN/$bottomN over a curated corpus must agree with
// the oracle on the boundary output values (value-exact, array-order-sensitive — compareResultsLogical)
// and on the parse/sort-pattern/n-value error codes.
func TestDiffGroupTopBottomRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 10).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genTopBottomDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // input order is immaterial (total sort order); exercises $sort→$group
			bD(bE("$group", genTopBottomSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $stdDevPop/$stdDevSamp differential. mongod accumulates via Welford's online algorithm
// (accumulator_std_dev.cpp / sbe aggStdDevImpl — identical operations, same order), which moncko
// replicates operation-for-operation, so m2 and sqrt(m2/adjusted) are BYTE-IDENTICAL (the result is
// compared exactly, compareResultsLogical — empirically the SBE path does not block-parallelize the
// Welford here, so there is no ULP divergence). $stdDevPop of an empty group and $stdDevSamp of <2 values
// are null; non-numeric inputs are skipped. The leading $sort fixes the accumulation order. ---

func genStdDevDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "sdg"))))
	switch rapid.IntRange(0, 8).Draw(t, "sdxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2, 3:
		d.Set("x", value.Int32(int32(rapid.IntRange(-50, 50).Draw(t, "sdx32"))))
	case 4:
		d.Set("x", value.Int64(int64(rapid.IntRange(-50, 50).Draw(t, "sdx64"))))
	case 5: // a large int64 (>2^53): $group's Welford coerces to double immediately, so still byte-exact
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 60, -(int64(1) << 60), math.MaxInt64, math.MinInt64}).Draw(t, "sdx64b")))
	case 6:
		d.Set("x", value.Double(float64(rapid.IntRange(-1000, 1000).Draw(t, "sdxf"))/7.0)) // a fractional double
	case 7:
		d.Set("x", value.Double(float64(rapid.IntRange(-500, 500).Draw(t, "sdxd"))))
	default: // a non-finite double → NaN result (Welford)
		d.Set("x", value.Double(rapid.SampledFrom([]float64{math.NaN(), math.Inf(1), math.Inf(-1)}).Draw(t, "sdxnf")))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func genStdDevSpec(t *rapid.T) any {
	if rapid.IntRange(0, 7).Draw(t, "sdinvalid") == 0 {
		op := rapid.SampledFrom([]string{"$stdDevPop", "$stdDevSamp"}).Draw(t, "sdbadop")
		return bD(bE("_id", "$g"), bE("r", bD(bE(op, bson.A{"$x", "$x"})))) // array arg → unary operator (40237)
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "sdsingleid") {
		spec = append(spec, bE("_id", nil))
	} else {
		spec = append(spec, bE("_id", "$g"))
	}
	spec = append(spec, bE("sp", bD(bE("$stdDevPop", "$x"))))
	spec = append(spec, bE("ss", bD(bE("$stdDevSamp", "$x"))))
	return spec
}

// TestDiffGroupStdDevRapid: random $stdDevPop/$stdDevSamp over a numeric corpus must agree with the
// oracle on the standard deviation (within a relative tolerance — the result is irrational) and on the
// null cases, and an array argument must fail with the same unary-operator code.
func TestDiffGroupStdDevRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 10).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genStdDevDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))), // fix the accumulation order
			bD(bE("$group", genStdDevSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $percentile/$median differential. v8.0 uses the t-digest "approximate" method, but for the small
// groups a $group sees (far below the t-digest compaction delta) every value stays its own weight-1
// centroid, so the result is the EXACT nearest-rank percentile (sorted[ceil(n*p)-1], p<=0→min), and the
// selected value (coerced to double) is byte-identical to the oracle, so it is compared exactly
// (compareResultsLogical). $percentile returns an array (one value per p; N nulls if the group has no
// numeric value); $median a scalar (null if empty). p stays strictly in [0, 1): the pinned mongo:8.0
// release computes percentiles via computeTrueRank without the p>=1.0 → n-1 guard added later on v8.0, so
// p==1.0 reads one past the end and returns DBL_MIN garbage — for $group too, not just window $percentile
// (the old relative-tolerance compare masked it, since DBL_MIN ≈ 0). moncko returns the spec-correct max;
// that single boundary is excluded from the differential. ---

func genPercentileDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "pcg"))))
	switch rapid.IntRange(0, 6).Draw(t, "pcxk") {
	case 0:
		// x missing → skipped
	case 1:
		d.Set("x", value.Null{}) // non-numeric → skipped
	case 2:
		d.Set("x", value.Double(float64(rapid.IntRange(-100000, 100000).Draw(t, "pcxf"))/7.0)) // fractional
	case 3: // a large int64 (>2^53): nearest-rank selects it, coerced to double on both sides
		d.Set("x", value.Int64(rapid.SampledFrom([]int64{int64(1) << 58, -(int64(1) << 58), (int64(1) << 53) + 5}).Draw(t, "pcxb")))
	default:
		d.Set("x", value.Int32(int32(rapid.IntRange(-20, 20).Draw(t, "pcx"))))
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

func genPercentileSpec(t *rapid.T) any {
	if rapid.IntRange(0, 4).Draw(t, "pcinvalid") == 0 {
		return rapid.SampledFrom([]any{
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bson.A{1, 2})))),                                                                           // array arg → 40237
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{1.5}), bE("method", "approximate")))))),               // p out of range → 7750303
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{}), bE("method", "approximate")))))),                  // p empty → 7750301
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", 0.5), bE("method", "approximate")))))),                       // p not array → 7750301
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{"a"}), bE("method", "approximate")))))),               // p non-numeric → 7750302
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "exact")))))),                     // bad method → 2
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", bson.A{0.5}), bE("method", "approximate"), bE("bad", 1)))))), // unknown field → 40415
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("p", bson.A{0.5}), bE("method", "approximate")))))),                                  // missing input → 40414
			bD(bE("_id", "$g"), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("method", "approximate")))))),                                     // missing p → 40414
			bD(bE("_id", "$g"), bE("r", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"), bE("p", bson.A{0.5})))))),                   // median: p is unknown → 40415
			bD(bE("_id", "$g"), bE("r", bD(bE("$median", bD(bE("input", "$x")))))),                                                                      // median: missing method → 40414
		}).Draw(t, "pcbad")
	}
	var id any = "$g"
	if rapid.Bool().Draw(t, "pcsingleid") {
		id = nil
	}
	if rapid.Bool().Draw(t, "pcmedian") {
		return bD(bE("_id", id), bE("r", bD(bE("$median", bD(bE("input", "$x"), bE("method", "approximate"))))))
	}
	p := rapid.SampledFrom([]bson.A{
		{0.5}, {0.25, 0.75}, {0.0, 0.5, 0.9}, {0.1, 0.9}, {0.99}, {0.0}, // p<1.0: p==1.0 is the mongo:8.0 DBL_MIN bug
	}).Draw(t, "pcp")
	return bD(bE("_id", id), bE("r", bD(bE("$percentile", bD(bE("input", "$x"), bE("p", p), bE("method", "approximate"))))))
}

// TestDiffGroupPercentileRapid: random $percentile/$median over a small numeric corpus must agree with
// the oracle on the nearest-rank percentile values (exact for these group sizes) and on the
// parse/validation error codes.
func TestDiffGroupPercentileRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 12).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPercentileDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		pipeline := bson.A{
			bD(bE("$group", genPercentileSpec(t))),
			bD(bE("$sort", bD(bE("_id", 1)))), // order the groups for a deterministic compare
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, o, m)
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
			compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// compareCollectionByID reads a collection back (sorted by _id) on both backends and asserts equality —
// used to verify a write stage's effect on the target collection.
func compareCollectionByID(t failer, b *backends, coll string) {
	rb := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD()))
	compareResultsLogical(t, runAggregate(t, b.oracle, rb), runAggregate(t, b.moncko, rb))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
	t.Run("merge-on-runtime-errors-use-fieldpath-set-order", func(t *testing.T) {
		src, tgt := freshColl(), freshColl()
		defer dropColl(b, src)
		defer dropColl(b, tgt)
		insertBoth(t, b, src, []bson.Raw{doc(101, bE("a", nil), bE("b", bson.A{int32(1)}))})
		createUnique(t, tgt, "merge_on_unique", bD(bE("b", int32(1)), bE("a", int32(1))))
		cmd := bD(bE("aggregate", src), bE("pipeline", bson.A{mergeStage(tgt, bE("on", bson.A{"b", "a"}))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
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
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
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
		compareResultsLogical(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// --- $bit / $pull update operators ---

// genBitDoc builds a corpus document {_id, a?, b?} where each field is an int32, an int64, a
// non-integral double (→ a $bit write error), or absent (→ $bit creates it from 0).
func genBitDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	for _, f := range []string{"a", "b"} {
		switch rapid.IntRange(0, 3).Draw(t, "bfk_"+f) {
		case 1:
			d = append(d, bE(f, int32(rapid.IntRange(-8, 8).Draw(t, "bi32_"+f))))
		case 2:
			d = append(d, bE(f, int64(rapid.IntRange(-8, 8).Draw(t, "bi64_"+f))))
		case 3:
			d = append(d, bE(f, float64(rapid.IntRange(-8, 8).Draw(t, "bd_"+f))))
			// case 0: absent
		}
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genBitUpdate builds a {$bit: {field: {and|or|xor: <int>}}} update, with an int32 or int64 operand
// (so the int32/int64 result-type widening is exercised), plus occasional invalid forms to pin the
// BadValue parse errors.
func genBitUpdate(t *rapid.T) bson.D {
	path := rapid.SampledFrom([]string{"a", "b"}).Draw(t, "bpath")
	op := rapid.SampledFrom([]string{"and", "or", "xor"}).Draw(t, "bop")
	var operand any
	if rapid.Bool().Draw(t, "boplong") {
		operand = int64(rapid.IntRange(-8, 8).Draw(t, "bol"))
	} else {
		operand = int32(rapid.IntRange(-8, 8).Draw(t, "boi"))
	}
	switch rapid.IntRange(0, 8).Draw(t, "binv") {
	case 0:
		return bD(bE("$bit", bD(bE(path, int32(5))))) // not an object
	case 1:
		return bD(bE("$bit", bD(bE(path, bD())))) // empty op object
	case 2:
		return bD(bE("$bit", bD(bE(path, bD(bE("nope", int32(1))))))) // unknown operator
	case 3:
		return bD(bE("$bit", bD(bE(path, bD(bE("and", float64(2))))))) // non-integer operand
	default:
		return bD(bE("$bit", bD(bE(path, bD(bE(op, operand))))))
	}
}

// TestDiffUpdateBitRapid: random $bit over an integer corpus must agree with the oracle on the update
// outcome (n/nModified/writeErrors — a non-integral field is a write error) and the resulting documents.
func TestDiffUpdateBitRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genBitDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genBitUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// genPullArray builds a 0–5 element array mixing small ints, value-colliding doubles, and {k,m}
// documents — so $pull's equality, predicate, and object-query modes all have matching candidates.
func genPullArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 5).Draw(t, "pln")
	a := make(bson.A, n)
	for i := range a {
		switch rapid.IntRange(0, 3).Draw(t, "pel") {
		case 0, 1:
			a[i] = int32(rapid.IntRange(0, 6).Draw(t, "pei"))
		case 2:
			a[i] = bD(bE("k", int32(rapid.IntRange(0, 3).Draw(t, "pek"))), bE("m", int32(rapid.IntRange(0, 3).Draw(t, "pem"))))
		default:
			a[i] = float64(rapid.IntRange(0, 6).Draw(t, "ped"))
		}
	}
	return a
}

// genPullDoc builds {_id, arr?} where arr is an array, absent, or a non-array scalar (→ $pull error).
func genPullDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 3).Draw(t, "pfk") {
	case 1, 2:
		d = append(d, bE("arr", genPullArray(t)))
	case 3:
		d = append(d, bE("arr", int32(5)))
		// case 0: arr absent
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genPullUpdate builds a {$pull: {arr: <spec>}} update across the three match modes: a scalar
// (equality), a query-operator object ($gt / $in — a predicate on each element), and a non-operator
// object ({k: N} — a query matched against document elements).
func genPullUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 3).Draw(t, "pmode") {
	case 0:
		return bD(bE("$pull", bD(bE("arr", int32(rapid.IntRange(0, 6).Draw(t, "peq"))))))
	case 1:
		return bD(bE("$pull", bD(bE("arr", bD(bE("$gt", int32(rapid.IntRange(0, 6).Draw(t, "pgt"))))))))
	case 2:
		lst := make(bson.A, rapid.IntRange(0, 3).Draw(t, "pinn"))
		for i := range lst {
			lst[i] = int32(rapid.IntRange(0, 6).Draw(t, "pini"))
		}
		return bD(bE("$pull", bD(bE("arr", bD(bE("$in", lst))))))
	default:
		return bD(bE("$pull", bD(bE("arr", bD(bE("k", int32(rapid.IntRange(0, 3).Draw(t, "pok"))))))))
	}
}

// TestDiffUpdatePullRapid: random $pull (all three match modes) over a mixed array corpus must agree
// with the oracle on the update outcome (a non-array field is a write error) and the resulting
// documents (array order preserved).
func TestDiffUpdatePullRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPullDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPullUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- array-index update paths: numeric path segments (a.0, a.1.x, a.5) resolved against the field
// operators, plus $rename's through-an-array prohibition. A numeric segment indexes an array that
// already exists (out of bounds pads with nulls), is a literal field name in a document, and freshly
// created levels are always documents (createPathAt) — so the corpus puts an array (mixing scalars,
// nulls, sub-docs, and nested arrays), a document with numeric-looking keys, a scalar, or nothing at
// "a", and the generator spans both numeric and non-numeric (PathNotViable) segments. ---

func genArrPathArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "apn")
	a := make(bson.A, n)
	for i := range a {
		switch rapid.IntRange(0, 4).Draw(t, "ape") {
		case 0, 1:
			a[i] = int32(rapid.IntRange(-4, 9).Draw(t, "api"))
		case 2:
			a[i] = bD(bE("x", int32(rapid.IntRange(0, 5).Draw(t, "apx"))))
		case 3:
			a[i] = nil
		default:
			m := rapid.IntRange(0, 2).Draw(t, "apnest")
			inner := make(bson.A, m)
			for j := range inner {
				inner[j] = int32(rapid.IntRange(0, 5).Draw(t, "apii"))
			}
			a[i] = inner
		}
	}
	return a
}

func genArrPathDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 5).Draw(t, "apfk") {
	case 0, 1, 2:
		d = append(d, bE("a", genArrPathArray(t)))
	case 3: // a document whose keys look numeric — "a.0" here is the field "0", not an index
		d = append(d, bE("a", bD(
			bE("0", int32(rapid.IntRange(0, 5).Draw(t, "ap0"))),
			bE("1", int32(rapid.IntRange(0, 5).Draw(t, "ap1"))))))
	case 4:
		d = append(d, bE("a", int32(rapid.IntRange(0, 5).Draw(t, "apsc"))))
		// case 5: a absent
	}
	if rapid.Bool().Draw(t, "apb") {
		d = append(d, bE("b", int32(rapid.IntRange(0, 5).Draw(t, "apbv"))))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

var arrUpdatePaths = []string{"a", "a.0", "a.1", "a.2", "a.5", "a.x", "a.0.x", "a.1.x", "a.0.0", "b.0", "b"}

func genArrPathUpdate(t *rapid.T) bson.D {
	p := rapid.SampledFrom(arrUpdatePaths).Draw(t, "appath")
	switch rapid.IntRange(0, 8).Draw(t, "apop") {
	case 0:
		return bD(bE("$set", bD(bE(p, genConst(t)))))
	case 1:
		return bD(bE("$unset", bD(bE(p, ""))))
	case 2:
		return bD(bE("$inc", bD(bE(p, int32(rapid.IntRange(-5, 5).Draw(t, "apinc"))))))
	case 3:
		return bD(bE("$mul", bD(bE(p, int32(rapid.IntRange(-3, 3).Draw(t, "apmul"))))))
	case 4:
		return bD(bE("$min", bD(bE(p, genConst(t)))))
	case 5:
		return bD(bE("$max", bD(bE(p, genConst(t)))))
	case 6:
		return bD(bE("$push", bD(bE(p, int32(rapid.IntRange(0, 5).Draw(t, "appush"))))))
	case 7: // $rename across array-traversing endpoints → BadValue (or a no-op when the source is absent)
		src := rapid.SampledFrom([]string{"a", "a.0", "a.1", "b"}).Draw(t, "aprs")
		dst := rapid.SampledFrom([]string{"b", "c", "a.0", "c.0"}).Draw(t, "aprd")
		if src == dst {
			dst = "zz"
		}
		return bD(bE("$rename", bD(bE(src, dst))))
	default:
		return bD(bE("$pop", bD(bE(p, rapid.SampledFrom([]int32{1, -1}).Draw(t, "appop")))))
	}
}

// TestDiffUpdateArrayPathRapid: random field-operator updates over numeric/array-traversing paths must
// agree with the oracle on the update outcome (n/nModified/writeErrors — non-array $push, non-numeric
// $inc, $rename-through-an-array, and non-viable paths all error) and the resulting documents
// (array order and null-padding exact).
func TestDiffUpdateArrayPathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrPathDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genArrPathUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- first-match positional $ update operator: a $ segment resolves to the index of the first array
// element the query matched (mongo's elemMatchKey, recomputed per matched document). The corpus draws
// a per-check array "mode" (scalar elements or {x} sub-docs) so the query and update target the same
// shape; it covers matching predicates ($eq/$gt/$lt/$in/$elemMatch — the bound element is updated), a
// query that selects the document without binding to an array element (positional fails, BadValue),
// and the parse errors (a $ in the first position / two $ in one path → BadValue). ---

func genDollarDoc(t *rapid.T, id, mode int) bson.Raw {
	d := bD(bE("_id", int32(id)), bE("k", int32(rapid.IntRange(0, 5).Draw(t, "dk"))))
	switch rapid.IntRange(0, 5).Draw(t, "ddshape") {
	case 0: // arr absent
	case 1: // arr a non-array scalar
		d = append(d, bE("arr", int32(rapid.IntRange(0, 9).Draw(t, "dnsc"))))
	default:
		n := rapid.IntRange(0, 5).Draw(t, "darn")
		a := make(bson.A, n)
		for i := range a {
			if mode == 0 {
				a[i] = int32(rapid.IntRange(0, 9).Draw(t, "dsv"))
			} else {
				a[i] = bD(bE("x", int32(rapid.IntRange(0, 9).Draw(t, "ddx"))))
			}
		}
		d = append(d, bE("arr", a))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genDollarCase returns a (filter, update, multi) for the positional-$ surface, compatible with the
// drawn array mode (0 = scalar elements, 1 = {x} sub-docs).
func genDollarCase(t *rapid.T, mode int) (bson.D, bson.D, bool) {
	multi := rapid.Bool().Draw(t, "dmulti")
	switch rapid.IntRange(0, 9).Draw(t, "dcase") {
	case 0: // $ in the first position → BadValue (parse)
		return bD(), bD(bE("$set", bD(bE("$", int32(1))))), multi
	case 1: // two $ in one path → BadValue (parse)
		return bD(), bD(bE("$set", bD(bE("arr.$.y.$", int32(1))))), multi
	case 2: // selects the document without binding to an array element → positional fails (BadValue)
		return bD(bE("k", bD(bE("$gte", int32(0))))), bD(bE("$set", bD(bE("arr.$", int32(7))))), false
	}
	v := int32(rapid.IntRange(0, 9).Draw(t, "dv"))
	if mode == 0 { // scalar array
		filter := rapid.SampledFrom([]bson.D{
			bD(bE("arr", bD(bE("$gte", v)))),
			bD(bE("arr", bD(bE("$lt", v)))),
			bD(bE("arr", v)),
			bD(bE("arr", bD(bE("$in", bson.A{v, v + 1})))),
			bD(bE("arr", bD(bE("$elemMatch", bD(bE("$gte", v), bE("$lte", v+3)))))),
		}).Draw(t, "dsfilter")
		upd := rapid.SampledFrom([]bson.D{
			bD(bE("$set", bD(bE("arr.$", int32(rapid.IntRange(0, 9).Draw(t, "dsset")))))),
			bD(bE("$inc", bD(bE("arr.$", int32(rapid.IntRange(-3, 3).Draw(t, "dsinc")))))),
			bD(bE("$mul", bD(bE("arr.$", int32(rapid.IntRange(0, 3).Draw(t, "dsmul")))))),
			bD(bE("$unset", bD(bE("arr.$", "")))),
		}).Draw(t, "dsupd")
		return filter, upd, multi
	}
	// doc array {x}
	filter := rapid.SampledFrom([]bson.D{
		bD(bE("arr.x", bD(bE("$gte", v)))),
		bD(bE("arr.x", v)),
		bD(bE("arr", bD(bE("$elemMatch", bD(bE("x", bD(bE("$gte", v)))))))),
	}).Draw(t, "ddfilter")
	upd := rapid.SampledFrom([]bson.D{
		bD(bE("$set", bD(bE("arr.$.x", int32(rapid.IntRange(0, 9).Draw(t, "ddset")))))),
		bD(bE("$inc", bD(bE("arr.$.x", int32(rapid.IntRange(-3, 3).Draw(t, "ddinc")))))),
		bD(bE("$set", bD(bE("arr.$.y", int32(rapid.IntRange(0, 9).Draw(t, "ddsety")))))), // a new sub-field
		bD(bE("$unset", bD(bE("arr.$.x", "")))),
	}).Draw(t, "ddupd")
	return filter, upd, multi
}

// TestDiffUpdatePositionalRapid: random positional-$ updates must agree with the oracle on the outcome
// (the bound element's value, n/nModified, the BadValue for a missing array match or a malformed $
// path) and the resulting documents.
func TestDiffUpdatePositionalRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		mode := rapid.IntRange(0, 1).Draw(t, "dmode")
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genDollarDoc(t, i, mode)
		}
		filter, u, multi := genDollarCase(t, mode)
		seedUpdateCompareIn(t, b, coll, docs, filter, u, multi, false)
	})
}

// --- all-positional $[] update operator: a $[] segment fans the operator out over every element of
// the array it addresses, which must already exist and be an array (else BadValue); an empty array is
// a no-op. The corpus puts an array of scalars / sub-docs / nested arrays, a non-array scalar, or
// nothing at "arr", and paths span $[], $[].x (per-element field), and $[].$[] (nested). ---

func genPositionalArray(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 4).Draw(t, "pan")
	a := make(bson.A, n)
	for i := range a {
		switch rapid.IntRange(0, 3).Draw(t, "pae") {
		case 0, 1:
			a[i] = int32(rapid.IntRange(-4, 9).Draw(t, "pai"))
		case 2:
			a[i] = bD(bE("x", int32(rapid.IntRange(0, 5).Draw(t, "pax"))))
		default:
			m := rapid.IntRange(0, 3).Draw(t, "panest")
			inner := make(bson.A, m)
			for j := range inner {
				inner[j] = int32(rapid.IntRange(0, 5).Draw(t, "paii"))
			}
			a[i] = inner
		}
	}
	return a
}

func genPositionalDoc(t *rapid.T, id int) bson.Raw {
	d := bD(bE("_id", int32(id)))
	switch rapid.IntRange(0, 5).Draw(t, "ppfk") {
	case 0, 1, 2, 3:
		d = append(d, bE("arr", genPositionalArray(t)))
	case 4:
		d = append(d, bE("arr", int32(rapid.IntRange(0, 5).Draw(t, "ppsc")))) // non-array → BadValue
		// case 5: arr absent → "must exist" BadValue
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

var positionalPaths = []string{"arr.$[]", "arr.$[].x", "arr.$[].$[]"}

func genPositionalUpdate(t *rapid.T) bson.D {
	p := rapid.SampledFrom(positionalPaths).Draw(t, "pppath")
	switch rapid.IntRange(0, 7).Draw(t, "pppop") {
	case 0:
		return bD(bE("$set", bD(bE(p, genConst(t)))))
	case 1:
		return bD(bE("$inc", bD(bE(p, int32(rapid.IntRange(-5, 5).Draw(t, "ppinc"))))))
	case 2:
		return bD(bE("$mul", bD(bE(p, int32(rapid.IntRange(-3, 3).Draw(t, "ppmul"))))))
	case 3:
		return bD(bE("$min", bD(bE(p, genConst(t)))))
	case 4:
		return bD(bE("$max", bD(bE(p, genConst(t)))))
	case 5:
		return bD(bE("$unset", bD(bE(p, ""))))
	case 6:
		return bD(bE("$push", bD(bE(p, int32(rapid.IntRange(0, 5).Draw(t, "pppush"))))))
	default:
		return bD(bE("$pop", bD(bE(p, rapid.SampledFrom([]int32{1, -1}).Draw(t, "pppop")))))
	}
}

// TestDiffUpdatePositionalAllRapid: random field-operator updates over $[] paths must agree with the
// oracle on the update outcome (a missing/non-array target is BadValue; per-element type errors
// propagate) and the resulting documents (every element updated, order preserved).
func TestDiffUpdatePositionalAllRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPositionalDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPositionalUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- $[<identifier>] array-filter update operator: a $[id] segment applies the operator to the array
// elements its declared arrayFilter matches (the element is bound to the identifier and tested). The
// corpus is an array of {v,k} sub-documents; the generator exercises element- and field-targeted
// updates plus the parse/validation errors (unused / missing / bad-placeholder / duplicate /
// first-position). ---

func genArrayFilterDoc(t *rapid.T, id int) bson.Raw {
	n := rapid.IntRange(0, 5).Draw(t, "afn")
	arr := make(bson.A, n)
	for i := range arr {
		arr[i] = bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "afv"))), bE("k", int32(rapid.IntRange(0, 3).Draw(t, "afk"))))
	}
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("arr", arr)))
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

// genArrayFilterUpdate returns an update document and its arrayFilters array, spanning the valid
// element-/field-targeted forms and the parse/validation-error forms.
func genArrayFilterUpdate(t *rapid.T) (bson.D, bson.A) {
	n := int32(rapid.IntRange(0, 9).Draw(t, "afthr"))
	k := int32(rapid.IntRange(0, 3).Draw(t, "afmk"))
	switch rapid.IntRange(0, 9).Draw(t, "afmode") {
	case 0: // $inc the v of elements whose v >= n
		return bD(bE("$inc", bD(bE("arr.$[e].v", int32(rapid.IntRange(-3, 3).Draw(t, "afi")))))),
			bson.A{bD(bE("e.v", bD(bE("$gte", n))))}
	case 1: // $set the v of elements whose k == k
		return bD(bE("$set", bD(bE("arr.$[e].v", int32(rapid.IntRange(0, 9).Draw(t, "afs")))))),
			bson.A{bD(bE("e.k", k))}
	case 2: // $mul the v of elements whose v < n
		return bD(bE("$mul", bD(bE("arr.$[e].v", int32(rapid.IntRange(-3, 3).Draw(t, "afm")))))),
			bson.A{bD(bE("e.v", bD(bE("$lt", n))))}
	case 3: // $unset the v field of elements whose k == k
		return bD(bE("$unset", bD(bE("arr.$[e].v", "")))),
			bson.A{bD(bE("e.k", k))}
	case 4: // $set the whole matched element (replacing the sub-document) for elements whose k == k
		return bD(bE("$set", bD(bE("arr.$[e]", genConst(t))))),
			bson.A{bD(bE("e.k", k))}
	case 5: // a declared filter no path uses → FailedToParse
		return bD(bE("$set", bD(bE("arr.$[].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n))))}
	case 6: // a $[z] with no declared filter → BadValue
		return bD(bE("$set", bD(bE("arr.$[z].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n))))}
	case 7: // a placeholder that is not [a-z][a-zA-Z0-9]* → BadValue
		return bD(bE("$set", bD(bE("arr.$[E].v", int32(1))))),
			bson.A{bD(bE("E.v", bD(bE("$gt", n))))}
	case 8: // two filters with the same identifier → FailedToParse
		return bD(bE("$set", bD(bE("arr.$[e].v", int32(1))))),
			bson.A{bD(bE("e.v", bD(bE("$gt", n)))), bD(bE("e.k", k))}
	default: // a $[<id>] in the first position of a path → BadValue
		return bD(bE("$set", bD(bE("$[e]", int32(1))))),
			bson.A{bD(bE("e", bD(bE("$gt", n))))}
	}
}

// seedArrayFilterCompare runs one generated update (with arrayFilters) against a reused, freshly
// cleared collection on both backends and asserts the full outcome and the resulting collection.
func seedArrayFilterCompare(t failer, b *backends, coll string, docs []bson.Raw, u bson.D, af bson.A, multi bool) {
	t.Helper()
	clearColl(t, b, coll)
	insertBoth(t, b, coll, docs)
	stmt := bD(bE("q", bD()), bE("u", u), bE("multi", multi))
	if len(af) > 0 {
		stmt = append(stmt, bE("arrayFilters", af))
	}
	updates := bson.A{stmt}
	compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, updates), runUpdate(t, b.moncko, coll, updates))
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	compareResultsLogical(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
}

// TestDiffUpdateArrayFilterRapid: random $[<id>] updates with array filters must agree with the oracle
// on the update outcome (matched-element semantics, plus the parse/validation error codes) and the
// resulting documents.
func TestDiffUpdateArrayFilterRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genArrayFilterDoc(t, i)
		}
		u, af := genArrayFilterUpdate(t)
		seedArrayFilterCompare(t, b, coll, docs, u, af, rapid.Bool().Draw(t, "multi"))
	})
}

// --- $push modifiers ($each / $position / $slice / $sort): insert the $each values at $position,
// then $sort the whole array, then $slice it (push_node.cpp). The corpus carries a scalar array
// "arr" (sometimes a non-array, to hit "must be an array") and a document array "ds" (for $sort by
// field). The generator spans the valid combinations and the parse errors. ---

func genPushModDoc(t *rapid.T, id int) bson.Raw {
	na := rapid.IntRange(0, 4).Draw(t, "pmna")
	arr := make(bson.A, na)
	for i := range arr {
		arr[i] = int32(rapid.IntRange(0, 9).Draw(t, "pma"))
	}
	nd := rapid.IntRange(0, 4).Draw(t, "pmnd")
	ds := make(bson.A, nd)
	for i := range ds {
		ds[i] = bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "pmdv"))))
	}
	var arrField any = arr
	if rapid.IntRange(0, 6).Draw(t, "pmscalar") == 0 {
		arrField = int32(7) // a non-array → $push on "arr" is "must be an array"
	}
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("arr", arrField), bE("ds", ds)))
	if err != nil {
		panic(err)
	}
	return bson.Raw(raw)
}

func genEachInts(t *rapid.T) bson.A {
	n := rapid.IntRange(0, 3).Draw(t, "pmen")
	a := make(bson.A, n)
	for i := range a {
		a[i] = int32(rapid.IntRange(0, 9).Draw(t, "pmev"))
	}
	return a
}

func genPushModUpdate(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 9).Draw(t, "pmop") {
	case 0: // bare $push (a single element, no $each)
		return bD(bE("$push", bD(bE("arr", int32(rapid.IntRange(0, 9).Draw(t, "pmbare"))))))
	case 1: // $each only
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)))))))
	case 2: // $each + $position (including negative and out-of-range)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$position", int32(rapid.IntRange(-4, 5).Draw(t, "pmpos"))))))))
	case 3: // $each + $slice (including negative and zero)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$slice", int32(rapid.IntRange(-4, 4).Draw(t, "pmsl"))))))))
	case 4: // $each + $sort (whole-element 1/-1)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$sort", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmsort")))))))
	case 5: // $each + $sort + $slice (a capped sorted array)
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)),
			bE("$sort", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmsort5")),
			bE("$slice", int32(rapid.IntRange(-4, 4).Draw(t, "pmsl5"))))))))
	case 6: // document array: $each docs + $sort by field + $slice
		ne := rapid.IntRange(0, 3).Draw(t, "pmden")
		each := make(bson.A, ne)
		for i := range each {
			each[i] = bD(bE("v", int32(rapid.IntRange(0, 9).Draw(t, "pmdev"))))
		}
		return bD(bE("$push", bD(bE("ds", bD(bE("$each", each),
			bE("$sort", bD(bE("v", rapid.SampledFrom([]int32{1, -1}).Draw(t, "pmdsort")))),
			bE("$slice", int32(rapid.IntRange(-5, 5).Draw(t, "pmdsl"))))))))
	case 7: // invalid: an unrecognized clause
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)), bE("$nope", int32(1)))))))
	case 8: // invalid: $sort value other than 1/-1
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", genEachInts(t)), bE("$sort", int32(2)))))))
	default: // invalid: $each is not an array
		return bD(bE("$push", bD(bE("arr", bD(bE("$each", int32(5)))))))
	}
}

// TestDiffUpdatePushModRapid: random $push with $each/$position/$slice/$sort must agree with the oracle
// on the update outcome (parse errors and nModified) and the resulting documents (insert position,
// sort order, and slice trimming exact).
func TestDiffUpdatePushModRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genPushModDoc(t, i)
		}
		seedUpdateCompareIn(t, b, coll, docs, bD(), genPushModUpdate(t), rapid.Bool().Draw(t, "multi"), false)
	})
}

// --- indexes (createIndexes / listIndexes / dropIndexes) differential ---

// indexCreateOutcome is the contract-relevant projection of a createIndexes reply.
type indexCreateOutcome struct {
	failed  bool
	code    int32
	before  int32
	after   int32
	created bool
	hasNote bool
}

func runCreateIndexes(t failer, c *mongo.Client, coll string, specs bson.A) indexCreateOutcome {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("createIndexes", coll), bE("indexes", specs)))
	if !ok {
		return indexCreateOutcome{failed: true, code: code}
	}
	o := indexCreateOutcome{}
	o.before, _ = res.Lookup("numIndexesBefore").Int32OK()
	o.after, _ = res.Lookup("numIndexesAfter").Int32OK()
	o.created, _ = res.Lookup("createdCollectionAutomatically").BooleanOK()
	_, err := res.LookupErr("note")
	o.hasNote = err == nil
	return o
}

func compareIndexCreate(t failer, oracle, moncko indexCreateOutcome) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("createIndexes success/failure differs: oracle=%+v moncko=%+v", oracle, moncko)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("createIndexes error code differs: oracle=%d moncko=%d", oracle.code, moncko.code)
		}
		return
	}
	if oracle.before != moncko.before || oracle.after != moncko.after ||
		oracle.created != moncko.created || oracle.hasNote != moncko.hasNote {
		t.Errorf("createIndexes outcome differs: oracle=%+v moncko=%+v", oracle, moncko)
	}
}

// listIndexNames projects listIndexes to a name→spec map (the cursor envelope is excluded).
func listIndexNames(t failer, c *mongo.Client, coll string) (failed bool, code int32, byName map[string]bson.Raw) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("listIndexes", coll)))
	if !ok {
		return true, code, nil
	}
	cur, _ := res.Lookup("cursor").DocumentOK()
	fb, _ := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	elems, _ := bson.Raw(fb).Elements()
	byName = make(map[string]bson.Raw, len(elems))
	for _, e := range elems {
		d, _ := e.Value().DocumentOK()
		name, _ := bson.Raw(d).Lookup("name").StringValueOK()
		byName[name] = bson.Raw(d)
	}
	return false, 0, byName
}

func compareListIndexes(t failer, b *backends, coll string) {
	t.Helper()
	of, oc, om := listIndexNames(t, b.oracle, coll)
	mf, mc, mm := listIndexNames(t, b.moncko, coll)
	if of != mf {
		t.Errorf("listIndexes success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("listIndexes error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if len(om) != len(mm) {
		t.Errorf("listIndexes count differs: oracle=%d moncko=%d", len(om), len(mm))
		return
	}
	for name, od := range om {
		md, ok := mm[name]
		if !ok {
			t.Errorf("listIndexes: index %q present on oracle, absent on moncko", name)
			continue
		}
		if !docLogicalEqual(od, md) {
			t.Errorf("listIndexes spec %q differs:\n oracle: %s\n moncko: %s", name, od.String(), md.String())
		}
	}
}

func runDropIndexes(t failer, c *mongo.Client, coll string, index any) (failed bool, code int32, nWas int32) {
	t.Helper()
	res, code, ok := runCmd(t, c, bD(bE("dropIndexes", coll), bE("index", index)))
	if !ok {
		return true, code, 0
	}
	nWas, _ = res.Lookup("nIndexesWas").Int32OK()
	return false, 0, nWas
}

func compareDropIndexes(t failer, b *backends, coll string, index any) {
	t.Helper()
	of, oc, on := runDropIndexes(t, b.oracle, coll, index)
	mf, mc, mn := runDropIndexes(t, b.moncko, coll, index)
	if of != mf {
		t.Errorf("dropIndexes success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("dropIndexes error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if on != mn {
		t.Errorf("dropIndexes nIndexesWas differs: oracle=%d moncko=%d", on, mn)
	}
}

// idxDir formats an index direction (±1) for the standard index name.
func idxDir(d int) string { return strconv.Itoa(d) }

// idxSpec1 builds a single-field index spec {key:{f:dir}, name:"f_dir"}.
func idxSpec1(f string, dir int) bson.D {
	key := bD(bE(f, int32(dir)))
	return bD(bE("key", key), bE("name", f+"_"+idxDir(dir)))
}

// idxSpec2 builds a compound index spec over two fields.
func idxSpec2(f1 string, d1 int, f2 string, d2 int) bson.D {
	key := bD(bE(f1, int32(d1)), bE(f2, int32(d2)))
	return bD(bE("key", key), bE("name", f1+"_"+idxDir(d1)+"_"+f2+"_"+idxDir(d2)))
}

// resetIndexes drops every secondary index on coll on both backends (the bounded reset between index
// scenarios — no collection drop, so the oracle's WiredTiger file count stays flat).
func resetIndexes(t failer, b *backends, coll string) {
	t.Helper()
	runCmd(t, b.oracle, bD(bE("dropIndexes", coll), bE("index", "*")))
	runCmd(t, b.moncko, bD(bE("dropIndexes", coll), bE("index", "*")))
}

// TestDiffIndexes: createIndexes / listIndexes / dropIndexes parity over an ENUMERATED set of
// scenarios (the DDL surface is bounded, not high-count rapid — index/collection churn exhausts the
// oracle's WiredTiger files, testing.md §7). Each scenario verifies the createIndexes reply
// (numIndexesBefore/After, createdCollectionAutomatically, note), the listIndexes spec set, the
// invariance property (find results are identical with the index present — a secondary index never
// changes results), the re-create no-op note, and the dropIndexes reply. One collection is reused;
// resetIndexes clears secondary indexes between scenarios.
func TestDiffIndexes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	clearColl(t, b, coll)
	insertBoth(t, b, coll, []bson.Raw{idDoc(0), idDoc(1), idDoc(2)})

	scenarios := []struct {
		specs bson.A
		drop  any // name, "*", key pattern, or an array of names
	}{
		{bson.A{idxSpec1("a", 1)}, "*"},
		{bson.A{idxSpec1("a", -1)}, "a_-1"},
		{bson.A{idxSpec2("a", 1, "b", -1)}, bD(bE("a", int32(1)), bE("b", int32(-1)))}, // drop by key pattern
		{bson.A{idxSpec1("a", 1), idxSpec1("b", 1)}, "a_1"},
		{bson.A{idxSpec1("a", 1), idxSpec1("b", 1), idxSpec1("c", -1)}, bson.A{"a_1", "c_-1"}}, // drop array
		{bson.A{idxSpec1("a", 1)}, "_id_"},                                                     // cannot drop the _id index
		{bson.A{idxSpec1("a", 1)}, "no_such_1"},                                                // IndexNotFound
		{bson.A{idxSpec1("a", 1)}, bD(bE("z", int32(1)))},                                      // drop by an unknown key → IndexNotFound
	}
	for _, sc := range scenarios {
		resetIndexes(t, b, coll)
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, sc.specs), runCreateIndexes(t, b.moncko, coll, sc.specs))
		compareListIndexes(t, b, coll)
		compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, sc.specs), runCreateIndexes(t, b.moncko, coll, sc.specs)) // re-create → no-op note
		compareDropIndexes(t, b, coll, sc.drop)
		compareListIndexes(t, b, coll)
	}

	// Conflict: an existing index name with a different key → IndexKeySpecsConflict.
	resetIndexes(t, b, coll)
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "x"))}),
		runCreateIndexes(t, b.moncko, coll, bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "x"))}))
	conflict := bson.A{bD(bE("key", bD(bE("b", int32(1)))), bE("name", "x"))}
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, conflict), runCreateIndexes(t, b.moncko, coll, conflict))

	// Malformed specs: missing key, missing name, empty key, non-array indexes, empty indexes.
	resetIndexes(t, b, coll)
	bad := []bson.A{
		{bD(bE("name", "k"))},                  // missing key → FailedToParse
		{bD(bE("key", bD(bE("a", int32(1)))))}, // missing name → FailedToParse
		{bD(bE("key", bD()), bE("name", "e"))}, // empty key → CannotCreateIndex
	}
	for _, spec := range bad {
		compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, spec), runCreateIndexes(t, b.moncko, coll, spec))
	}

	// listIndexes / dropIndexes on a non-existent collection → NamespaceNotFound.
	missing := coll + "_missing"
	compareListIndexes(t, b, missing)
	compareDropIndexes(t, b, missing, "*")
}

// --- unique indexes differential ---

// uDoc / noUDoc / abDoc2 build small fixed corpus documents for the unique-index scenarios.
func uDoc(id int, u any) bson.Raw {
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("u", u)))
	if err != nil {
		panic(err)
	}
	return raw
}
func noUDoc(id int) bson.Raw {
	raw, err := bson.Marshal(bD(bE("_id", int32(id))))
	if err != nil {
		panic(err)
	}
	return raw
}
func abDoc2(id, a, b int) bson.Raw {
	raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("a", int32(a)), bE("b", int32(b))))
	if err != nil {
		panic(err)
	}
	return raw
}

func uniqueSpec(name string, key bson.D) bson.A {
	return bson.A{bD(bE("key", key), bE("name", name), bE("unique", true))}
}

// compareInsertBoth seeds an insert on both backends and compares the outcome.
func compareInsertBoth(t failer, b *backends, coll string, docs []bson.Raw) {
	t.Helper()
	compareInsertOutcome(t, runInsert(t, b.oracle, coll, docs, false), runInsert(t, b.moncko, coll, docs, false))
}

// TestDiffUniqueIndexes: unique-index enforcement parity (ENUMERATED, bounded DDL — index builds churn
// the oracle's WiredTiger). A unique index rejects duplicate keys on insert / update / build (code
// 11000), treats a missing field as a null key (two missing → dup) and collides values across numeric
// types (1 == 1.0). A multikey (array) field generates a key per element: documents collide when their
// element sets intersect, a within-document repeat is deduped, an empty array is undefined (distinct
// from a missing field's null), and a compound index with two array fields in one document is
// CannotIndexParallelArrays (171). listIndexes echoes unique:true.
func TestDiffUniqueIndexes(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	// Materialize the collection on both so createIndexes always reports createdCollectionAutomatically=false.
	insertBoth(t, b, coll, []bson.Raw{uDoc(99, 999)})
	reset := func() {
		resetIndexes(t, b, coll)
		clearColl(t, b, coll)
	}
	single := uniqueSpec("u_1", bD(bE("u", int32(1))))

	// 1. insert with a duplicate scalar value → the duplicate is a 11000 write error.
	reset()
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))
	compareListIndexes(t, b, coll) // echoes unique:true
	compareInsertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, int32(2)), uDoc(2, int32(1))})
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))

	// 2. cross-type collision: 1 (int) and 1.0 (double) are the same key.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, float64(1.0))})

	// 3. a missing field is indexed as null → two documents missing it collide.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{noUDoc(0), noUDoc(1)})

	// 4. building a unique index over a collection that already holds duplicates fails (11000).
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(5)), uDoc(1, int32(5))})
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))

	// 5. a compound unique index keys on the (a, b) tuple.
	reset()
	compound := uniqueSpec("a_1_b_1", bD(bE("a", int32(1)), bE("b", int32(1))))
	runCreateIndexes(t, b.oracle, coll, compound)
	runCreateIndexes(t, b.moncko, coll, compound)
	compareInsertBoth(t, b, coll, []bson.Raw{abDoc2(0, 1, 1), abDoc2(1, 1, 2), abDoc2(2, 1, 1)}) // doc2 dups doc0

	// 6. an update that would create a duplicate is rejected (11000).
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, int32(1)), uDoc(1, int32(2))})
	upd := bson.A{bD(bE("q", bD(bE("_id", int32(1)))), bE("u", bD(bE("$set", bD(bE("u", int32(1)))))), bE("multi", false), bE("upsert", false))}
	compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
	compareResults(t, runFind(t, b.oracle, coll, bD(), byID), runFind(t, b.moncko, coll, bD(), byID))

	abArr := func(id int, a, bv any) bson.Raw {
		raw, merr := bson.Marshal(bD(bE("_id", int32(id)), bE("a", a), bE("bv", bv)))
		if merr != nil {
			panic(merr)
		}
		return raw
	}

	// 7. multikey (array) unique index: two documents collide when their element SETS intersect, but a
	// within-document repeated element does not self-conflict (its key set is deduped).
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{
		uDoc(0, bson.A{1, 2}), // {1,2}
		uDoc(1, bson.A{2, 3}), // shares 2 → 11000
		uDoc(2, bson.A{4, 5}), // disjoint → ok
		uDoc(3, bson.A{6, 6}), // within-doc repeat → key {6}, ok
		uDoc(4, int32(6)),     // scalar 6 collides with doc3's element 6 → 11000
		uDoc(5, float64(4.0)), // 4.0 collides with doc2's element 4 (cross-type) → 11000
	})

	// 8. empty array → undefined (two collide), distinct from a missing field → null.
	reset()
	runCreateIndexes(t, b.oracle, coll, single)
	runCreateIndexes(t, b.moncko, coll, single)
	compareInsertBoth(t, b, coll, []bson.Raw{
		uDoc(0, bson.A{}),    // undefined
		noUDoc(1),            // null — distinct from undefined → ok
		uDoc(2, bson.A{}),    // undefined again → collides with doc0 → 11000
		uDoc(3, bson.A{nil}), // [null] → key null → collides with doc1's missing→null → 11000
	})

	// 9. compound multikey with ONE array field keys on the (element, scalar) tuples.
	reset()
	compoundAB := uniqueSpec("a_1_bv_1", bD(bE("a", int32(1)), bE("bv", int32(1))))
	runCreateIndexes(t, b.oracle, coll, compoundAB)
	runCreateIndexes(t, b.moncko, coll, compoundAB)
	compareInsertBoth(t, b, coll, []bson.Raw{
		abArr(0, bson.A{1, 2}, 9), // {(1,9),(2,9)}
		abArr(1, 2, 9),            // (2,9) → collides → 11000
		abArr(2, 2, 8),            // (2,8) → disjoint → ok
	})

	// 10. compound index with TWO array fields in one document → CannotIndexParallelArrays (171).
	reset()
	runCreateIndexes(t, b.oracle, coll, compoundAB)
	runCreateIndexes(t, b.moncko, coll, compoundAB)
	compareInsertBoth(t, b, coll, []bson.Raw{abArr(0, bson.A{1, 2}, bson.A{3, 4})})

	// 11. building a unique index over a collection whose array values share an element fails (11000).
	reset()
	insertBoth(t, b, coll, []bson.Raw{uDoc(0, bson.A{1, 2}), uDoc(1, bson.A{2, 3})})
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, single), runCreateIndexes(t, b.moncko, coll, single))

	axyDoc := func(id int, a any) bson.Raw {
		raw, merr := bson.Marshal(bD(bE("_id", int32(id)), bE("a", a)))
		if merr != nil {
			panic(merr)
		}
		return raw
	}
	xy := func(x, y int) bson.D { return bD(bE("x", int32(x)), bE("y", int32(y))) }

	// 12. shared-prefix compound unique index {a.x:1, a.y:1} over an array of subdocuments: `a` is a
	// SINGLE shared array, so the keys are CORRELATED (a.x and a.y paired per element), NOT a cartesian
	// product, and the index is NOT "parallel arrays" — createIndexes succeeds. doc1's (1,4) is disjoint
	// from doc0's {(1,2),(3,4)} (a cartesian-product bug would wrongly collide it on (1,4)); doc2's (3,4)
	// collides.
	reset()
	axy := uniqueSpec("a.x_1_a.y_1", bD(bE("a.x", int32(1)), bE("a.y", int32(1))))
	compareIndexCreate(t, runCreateIndexes(t, b.oracle, coll, axy), runCreateIndexes(t, b.moncko, coll, axy))
	compareInsertBoth(t, b, coll, []bson.Raw{
		axyDoc(0, bson.A{xy(1, 2), xy(3, 4)}), // {(1,2),(3,4)}
		axyDoc(1, bson.A{xy(1, 4)}),           // (1,4) disjoint under correlation → ok
		axyDoc(2, bson.A{xy(3, 4)}),           // (3,4) → collides with doc0 → 11000
	})

	// 13. {a.x:1, a.y:1} where `a` is an OBJECT whose members x and y are themselves arrays → a.x and a.y
	// are DISTINCT arrays → parallel arrays (171), unlike case 12's single shared array.
	reset()
	runCreateIndexes(t, b.oracle, coll, axy)
	runCreateIndexes(t, b.moncko, coll, axy)
	objAB := func(id int) bson.Raw {
		raw, merr := bson.Marshal(bD(bE("_id", int32(id)), bE("a", bD(bE("x", bson.A{1, 2}), bE("y", bson.A{3, 4})))))
		if merr != nil {
			panic(merr)
		}
		return raw
	}
	compareInsertBoth(t, b, coll, []bson.Raw{objAB(0)})
}

// TestDiffHint: an index `hint` is validated against the collection's indexes — a hint that resolves to
// no existing index is BadValue (a command error for find/count/aggregate/findAndModify, a per-statement
// write error for update/delete), matching mongod — and is otherwise ignored (it never changes which
// documents match). Covers the resolution rules (index name, key pattern, {$natural:1}, _id by name and
// key, bad name, bad pattern) via find, both error placements (find vs update/delete), and a wiring
// check on count/aggregate/findAndModify/delete. A leading sort makes any result order deterministic
// (mongod returns index order for a hinted unsorted query; moncko returns insertion order — both
// unspecified, so the sort pins it).
func TestDiffHint(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mkdoc := func(id, a int) bson.Raw {
		raw, err := bson.Marshal(bD(bE("_id", int32(id)), bE("a", int32(a))))
		if err != nil {
			panic(err)
		}
		return raw
	}
	idx := bson.A{bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_1"))}
	setup := func() {
		resetIndexes(t, b, coll)
		clearColl(t, b, coll)
		runCreateIndexes(t, b.oracle, coll, idx)
		runCreateIndexes(t, b.moncko, coll, idx)
		insertBoth(t, b, coll, []bson.Raw{mkdoc(0, 5), mkdoc(1, 7), mkdoc(2, 5)})
	}
	valid := []any{"a_1", bD(bE("a", int32(1))), bD(bE("$natural", int32(1))), "_id_", bD(bE("_id", int32(1)))}
	invalid := []any{"nope", bD(bE("b", int32(1)))}

	// find — full resolution-rule coverage + the command-error placement.
	setup()
	for _, h := range append(append([]any{}, valid...), invalid...) {
		opt := options.Find().SetSort(bD(bE("_id", int32(1)))).SetHint(h)
		compareResults(t, runFind(t, b.oracle, coll, bD(), opt), runFind(t, b.moncko, coll, bD(), opt))
	}

	// update / delete — the per-statement write-error placement (one valid, one bad hint each).
	for _, h := range []any{"a_1", "nope"} {
		setup()
		upd := bson.A{bD(bE("q", bD()), bE("u", bD(bE("$set", bD(bE("z", int32(1)))))), bE("multi", true), bE("hint", h))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
		setup()
		del := bson.A{bD(bE("q", bD()), bE("limit", int32(0)), bE("hint", h))}
		compareDeleteOutcome(t, runDelete(t, b.oracle, coll, del, true), runDelete(t, b.moncko, coll, del, true))
	}

	// count / aggregate / findAndModify — the command-error placement (wiring check).
	cmpCode := func(tag string, cmd bson.D) {
		_, oc, ook := runCmd(t, b.oracle, cmd)
		_, mc, mok := runCmd(t, b.moncko, cmd)
		if ook != mok || oc != mc {
			t.Errorf("%s: oracle ok=%v code=%d moncko ok=%v code=%d", tag, ook, oc, mok, mc)
		}
	}
	for _, h := range []any{"a_1", "nope"} {
		setup()
		cmpCode("count hint", bD(bE("count", coll), bE("query", bD()), bE("hint", h)))
		agg := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", int32(1)))))}), bE("cursor", bD()), bE("hint", h))
		compareResults(t, runAggregate(t, b.oracle, agg), runAggregate(t, b.moncko, agg))
		cmpCode("findAndModify hint", bD(bE("findAndModify", coll), bE("query", bD()), bE("sort", bD(bE("_id", int32(1)))), bE("update", bD(bE("$set", bD(bE("z", int32(1)))))), bE("hint", h)))
	}
}

// --- find projection differential ---

// genFindProjSpec builds a find projection. Unlike $project, an empty {} is a valid no-op for find, so
// it is generated as a value (not an error). The shared projection parser still rejects mixing
// (31253/31254), path collisions (31250/31249), and a computed field in an exclusion (31310), which
// this exercises. Find-only $slice/$elemMatch/positional are NOT generated (not yet supported).
func genFindProjSpec(t *rapid.T) bson.D {
	switch rapid.IntRange(0, 8).Draw(t, "fpkind") {
	case 0:
		return bson.D{} // empty projection — a valid no-op for find
	case 1:
		return bD(bE("a", int32(1)), bE("b", int32(0))) // 31254 exclusion in inclusion
	case 2:
		return bD(bE("a", int32(1)), bE("a.b", int32(1))) // 31250 path collision
	case 3:
		return bD(bE("a", int32(0)), bE("b", "$c")) // 31310 computed in exclusion
	}
	spec := bson.D{}
	if rapid.Bool().Draw(t, "fincl") {
		for _, f := range []string{"a", "b", "c"} {
			switch rapid.IntRange(0, 3).Draw(t, "fim_"+f) {
			case 1:
				spec = append(spec, bE(f, int32(1)))
			case 2:
				spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "fis_"+f), int32(1)))
			case 3:
				spec = append(spec, bE(f, genExpr(t, 2, nil)))
			}
		}
	} else {
		for _, f := range []string{"a", "b", "c"} {
			switch rapid.IntRange(0, 2).Draw(t, "fem_"+f) {
			case 1:
				spec = append(spec, bE(f, int32(0)))
			case 2:
				spec = append(spec, bE(f+"."+rapid.SampledFrom([]string{"x", "y"}).Draw(t, "fes_"+f), int32(0)))
			}
		}
	}
	switch rapid.IntRange(0, 2).Draw(t, "fidmode") {
	case 1:
		spec = append(spec, bE("_id", int32(0)))
	case 2:
		spec = append(spec, bE("_id", int32(1)))
	}
	return spec
}

// TestDiffFindProjectionRapid: find with a random projection over a random corpus must produce the same
// documents on moncko and the oracle (value-exact, field-order-insensitive; a leading sort by _id
// makes the result order deterministic even when the projection drops _id), and an invalid projection
// must fail with the same parse-error code.
func TestDiffFindProjectionRapid(t *testing.T) {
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
		opts := options.Find().SetProjection(genFindProjSpec(t)).SetSort(bson.D{{Key: "_id", Value: 1}})
		compareResultsLogical(t, runFind(t, b.oracle, coll, bD(), opts), runFind(t, b.moncko, coll, bD(), opts))
	})
}

// --- $group $addToSet / $mergeObjects differential ---

// genGSMDoc builds {_id, g, v, d}: g is the group key, v a scalar for $addToSet, and d a document
// (for $mergeObjects), null/missing (skipped), or — rarely — a scalar (a 40400 error).
func genGSMDoc(t *rapid.T, id int) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	d.Set("g", value.Int32(int32(rapid.IntRange(0, 2).Draw(t, "gsmg"))))
	d.Set("v", genGroupScalar(t))
	switch rapid.IntRange(0, 5).Draw(t, "dkind") {
	case 0:
		// d missing
	case 1:
		d.Set("d", value.Null{})
	case 2, 3, 4:
		sub := value.NewDocument()
		sub.Set(rapid.SampledFrom([]string{"p", "q"}).Draw(t, "dk1"), genGroupScalar(t))
		sub.Set(rapid.SampledFrom([]string{"r", "s"}).Draw(t, "dk2"), genGroupScalar(t))
		d.Set("d", sub)
	default:
		d.Set("d", genGroupScalar(t)) // a non-object → $mergeObjects 40400
	}
	raw, err := d.ToRaw()
	if err != nil {
		panic(err)
	}
	return raw
}

// compareGroupSet runs an aggregate on both backends and compares one accumulator field as a SET per
// output document (keyed by _id — the $group key, or the per-document _id for a window $addToSet): the
// array is sorted by the canonical value order and compared value-wise, so mongod's unspecified
// $addToSet order does not manufacture a divergence.
func compareGroupSet(t *rapid.T, b *backends, cmd bson.D, field string) {
	t.Helper()
	run := func(c *mongo.Client) (bool, int32, map[string][]value.Value) {
		res := runAggregate(t, c, cmd)
		if res.failed {
			return true, res.code, nil
		}
		m := make(map[string][]value.Value, len(res.docs))
		for _, doc := range res.docs {
			arr, _ := doc.Lookup(field).ArrayOK()
			elems, _ := bson.Raw(arr).Elements()
			vals := make([]value.Value, 0, len(elems))
			for _, e := range elems {
				v, _ := value.Decode(e.Value())
				vals = append(vals, v)
			}
			slices.SortFunc(vals, func(x, y value.Value) int { return value.Compare(x, y) })
			m[doc.Lookup("_id").String()] = vals
		}
		return false, 0, m
	}
	of, oc, om := run(b.oracle)
	mf, mc, mm := run(b.moncko)
	if of != mf {
		t.Errorf("$addToSet success/failure differs: oracle failed=%v(%d) moncko failed=%v(%d)", of, oc, mf, mc)
		return
	}
	if of {
		if oc != mc {
			t.Errorf("$addToSet error code differs: oracle=%d moncko=%d", oc, mc)
		}
		return
	}
	if len(om) != len(mm) {
		t.Errorf("$addToSet group count differs: oracle=%d moncko=%d", len(om), len(mm))
		return
	}
	for id, ov := range om {
		mv := mm[id]
		if len(ov) != len(mv) {
			t.Errorf("$addToSet set size for _id=%s differs: oracle=%d moncko=%d", id, len(ov), len(mv))
			continue
		}
		for i := range ov {
			if value.Compare(ov[i], mv[i]) != 0 {
				t.Errorf("$addToSet element %d for _id=%s differs", i, id)
				break
			}
		}
	}
}

// TestDiffGroupSetMergeRapid: $addToSet (set-valued, compared order-insensitively by value) and
// $mergeObjects (a merged document; later fields win, a missing field is skipped, a non-object input
// is 40400) must agree with the oracle. A leading $sort by _id fixes the merge order.
func TestDiffGroupSetMergeRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	byID := bD(bE("$sort", bD(bE("_id", 1))))
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		n := rapid.IntRange(1, 8).Draw(t, "ndocs")
		docs := make([]bson.Raw, n)
		for i := range docs {
			docs[i] = genGSMDoc(t, i)
		}
		insertBoth(t, b, coll, docs)
		setCmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{byID, bD(bE("$group", bD(bE("_id", "$g"), bE("st", bD(bE("$addToSet", "$v"))))))}), bE("cursor", bD()))
		compareGroupSet(t, b, setCmd, "st")
		mergeCmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{byID, bD(bE("$group", bD(bE("_id", "$g"), bE("mo", bD(bE("$mergeObjects", "$d")))))), byID}), bE("cursor", bD()))
		compareResultsLogical(t, runAggregate(t, b.oracle, mergeCmd), runAggregate(t, b.moncko, mergeCmd))
	})
}

// --- $currentDate update operator ---

// fDoc builds {_id, f?} for the $currentDate scenarios.
func fDoc(id int, f any) bson.Raw {
	d := bD(bE("_id", int32(id)))
	if f != nil {
		d = append(d, bE("f", f))
	}
	raw, err := bson.Marshal(d)
	if err != nil {
		panic(err)
	}
	return raw
}

// compareFieldType checks that field f has the wanted BSON type on every document of both backends —
// the contract-relevant projection for $currentDate, whose value (NOW) is non-deterministic and so is
// not value-compared (testing.md §5 shape rule).
func compareFieldType(t *testing.T, b *backends, coll, field string, want bson.Type) {
	t.Helper()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	of := runFind(t, b.oracle, coll, bD(), byID)
	mf := runFind(t, b.moncko, coll, bD(), byID)
	if len(of.docs) != len(mf.docs) {
		t.Errorf("doc count differs: oracle=%d moncko=%d", len(of.docs), len(mf.docs))
		return
	}
	for i := range of.docs {
		ot := of.docs[i].Lookup(field).Type
		mt := mf.docs[i].Lookup(field).Type
		if ot != want || mt != want {
			t.Errorf("doc %d field %q type: oracle=%v moncko=%v want=%v", i, field, ot, mt, want)
		}
	}
}

// TestDiffCurrentDate: $currentDate sets a field to the current Date or Timestamp. The value is
// non-deterministic, so the differential checks the update outcome (n/nModified — every matched doc is
// modified) and the resulting field TYPE on both backends; an invalid $currentDate spec is a BadValue
// write error on both.
func TestDiffCurrentDate(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	seed := []bson.Raw{fDoc(0, nil), fDoc(1, int32(5)), fDoc(2, "x")}

	valid := []struct {
		spec bson.D
		want bson.Type
	}{
		{bD(bE("$currentDate", bD(bE("f", true)))), bson.TypeDateTime},
		{bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "date")))))), bson.TypeDateTime},
		{bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "timestamp")))))), bson.TypeTimestamp},
	}
	for _, c := range valid {
		clearColl(t, b, coll)
		insertBoth(t, b, coll, seed)
		upd := bson.A{bD(bE("q", bD()), bE("u", c.spec), bE("multi", true))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
		compareFieldType(t, b, coll, "f", c.want)
	}

	for _, bad := range []bson.D{
		bD(bE("$currentDate", bD(bE("f", bD(bE("$type", "bogus")))))), // bad $type value
		bD(bE("$currentDate", bD(bE("f", bD(bE("nope", int32(1))))))), // unrecognized option
		bD(bE("$currentDate", bD(bE("f", int32(5))))),                 // non-bool/object value
	} {
		clearColl(t, b, coll)
		insertBoth(t, b, coll, seed)
		upd := bson.A{bD(bE("q", bD()), bE("u", bad), bE("multi", true))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, upd), runUpdate(t, b.moncko, coll, upd))
	}
}

// genDateFieldV draws a corpus field for the date extractors: a Datetime spanning the FULL int64
// millis range (the UTC calendar core is byte-faithful with timelib everywhere — probe-verified, no
// curation needed), a Timestamp / ObjectID (both coerceToDate), a non-date scalar/array (→ 16006),
// or null. Missing is modelled by the caller occasionally omitting the field.
func genDateFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 9).Draw(t, "dfv") {
	case 0, 1, 2, 3:
		return value.Datetime(rapid.Int64().Draw(t, "dtm"))
	case 4:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "ts.t"), I: rapid.Uint32().Draw(t, "ts.i")}
	case 5:
		return genOID(t)
	case 6:
		return value.Int32(rapid.Int32().Draw(t, "dfi"))
	case 7:
		return value.Str(genStr(t, "dfs"))
	case 8:
		return value.Null{}
	default:
		return value.Double(genFloat(t))
	}
}

// genDateArg wraps an operand path in one of the no-timezone argument shapes the extractors accept
// (DateExpressionAcceptingTimeZone::parse): a bare expression, a single-element array, a {date}
// object, or an embedded operator object ({$add: [<date>, 0]}) treated as the date — plus the three
// parse-error shapes (unknown option 40535, missing date 40539, array arity 40536). A timezone is
// never generated: this chunk is UTC-only and loud-fails a specified zone (the next chunk lifts it).
func genDateArg(t *rapid.T, operand string) any {
	switch rapid.IntRange(0, 7).Draw(t, "dshape") {
	case 0, 1:
		return operand
	case 2:
		return bson.A{operand}
	case 3:
		return bD(bE("date", operand))
	case 4:
		return bD(bE("$add", bson.A{operand, int32(0)}))
	case 5:
		return bD(bE("date", operand), bE("bogus", int32(1))) // 40535
	case 6:
		return bD(bE("timezone", "UTC")) // 40539 (no 'date'; a parse error before any tz resolution)
	default:
		return bson.A{operand, operand} // 40536
	}
}

// TestDiffDateExtractorsRapid: the UTC date component extractors ($year/$month/$dayOfMonth/$hour/
// $minute/$second/$millisecond/$dayOfWeek/$dayOfYear/$week/$isoDayOfWeek/$isoWeek/$isoWeekYear) over
// a corpus of Date/Timestamp/ObjectID/non-date/null fields must agree with the oracle byte-for-byte —
// the component value (NumberInt, except $isoWeekYear's NumberLong), nullish → null, the 16006
// coercion error for a non-date, and the 40535/40539/40536 parse errors across all argument shapes.
func TestDiffDateExtractorsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	ops := []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
		"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b", "c"} {
				if rapid.IntRange(0, 5).Draw(t, "p_"+f) != 0 { // ~83% present (so missing is exercised)
					d.Set(f, genDateFieldV(t))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom(ops).Draw(t, "dop")
		operand := rapid.SampledFrom([]string{"$a", "$b", "$c", "$nope", "$$ROOT"}).Draw(t, "doperand")
		expr := bD(bE(op, genDateArg(t, operand)))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// dateTZGood is the curated, oracle-verified set of timezone identifiers (UTC/GMT aliases, the legacy
// abbreviation zones, IANA region zones across all continents incl. half-/45-min and 30-min-DST zones,
// Etc/GMT±N with POSIX sign, and UTC-offset specs incl. the unusual ±HHMM minute-overflow and a huge
// offset) that Go's time package and mongod's timelib resolve identically over dates ≥ 1990
// (docs/issues/date-tz-snapshot.md). dateTZBad is identifiers both reject with 40485.
var dateTZGood = []string{
	"UTC", "GMT", "Etc/UTC", "Zulu", "Universal", "Etc/GMT+5", "Etc/GMT-5", "Etc/GMT+12",
	"US/Eastern", "US/Pacific", "GB", "EST", "CET", "MET", "WET", "PRC", "Japan",
	"America/New_York", "America/Los_Angeles", "America/Sao_Paulo", "America/Argentina/Buenos_Aires",
	"America/St_Johns", "America/Ciudad_Juarez", "America/Nuuk",
	"Europe/London", "Europe/Paris", "Europe/Moscow", "Europe/Kyiv", "Europe/Lisbon",
	"Asia/Kolkata", "Asia/Kathmandu", "Asia/Tokyo", "Asia/Shanghai", "Asia/Tehran",
	"Australia/Sydney", "Australia/Lord_Howe", "Pacific/Chatham", "Pacific/Kiritimati", "Antarctica/Troll",
	"+05", "+0530", "+05:30", "-08", "-0800", "-08:00", "+14", "-12", "+0560", "+99:99", "+00",
}
var dateTZBad = []string{"America/Bogus", "Foo/Bar", "+5", "+5:30", "05:30", "GMT+5", "Z", "", "Local", "utc"}

// dateTZ1990 / dateTZ2200 bound the curated date window for named-zone tz tests (millis).
const (
	dateTZ1990 = int64(631152000000)
	dateTZ2200 = int64(7258118400000)
)

// genDateTZFieldV draws the doc 'tz' field for the dynamic ($tz) timezone path: a good id, a bad id
// (40485 at eval), a non-string (40533 at eval), null (→ null), or missing (→ null).
func genDateTZFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "tzfv") {
	case 0, 1, 2, 3:
		return value.Str(rapid.SampledFrom(dateTZGood).Draw(t, "tzfg"))
	case 4:
		return value.Str(rapid.SampledFrom(dateTZBad).Draw(t, "tzfb"))
	case 5:
		return value.Int32(42)
	case 6:
		return value.Null{}
	default:
		return value.Missing{}
	}
}

// genDateTZArg draws the timezone operand for the {date, timezone} form: an inline constant (a good
// or bad id — resolved at parse, so a bad constant errors 40485/40533 at optimize like mongod — a
// non-string 40533, or null → null), or the dynamic field path "$tz".
func genDateTZArg(t *rapid.T) any {
	switch rapid.IntRange(0, 9).Draw(t, "tzarg") {
	case 0, 1, 2, 3:
		return rapid.SampledFrom(dateTZGood).Draw(t, "tzag")
	case 4, 5:
		return "$tz"
	case 6:
		return rapid.SampledFrom(dateTZBad).Draw(t, "tzab")
	case 7:
		return int32(42)
	case 8:
		return nil
	default:
		return "$tz"
	}
}

// TestDiffDateTZRapid: the date component extractors with a {date, timezone} argument over fixed-offset
// and IANA-named zones must agree with the oracle byte-for-byte — the component value, a nullish
// timezone → null, the 40533 non-string-timezone error, and the 40485 unrecognized-zone error (at
// parse for a constant zone, per-document for a dynamic $tz). Dates are curated to [1990, 2200] and
// zones to the oracle-verified common set, the agreed-faithful envelope (docs/issues/date-tz-snapshot.md);
// UTC and the full int64 date range are covered by TestDiffDateExtractorsRapid.
func TestDiffDateTZRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	ops := []string{"$year", "$month", "$dayOfMonth", "$hour", "$minute", "$second", "$millisecond",
		"$dayOfWeek", "$dayOfYear", "$week", "$isoDayOfWeek", "$isoWeek", "$isoWeekYear"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			switch rapid.IntRange(0, 9).Draw(t, "dkind") {
			case 0:
				d.Set("d", value.Null{}) // nullish date → null regardless of tz (exercises the short-circuit)
			case 1:
				// missing date → null (leave 'd' unset)
			default:
				d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "dt")))
			}
			if v := genDateTZFieldV(t); !value.IsMissing(v) {
				d.Set("tz", v)
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		op := rapid.SampledFrom(ops).Draw(t, "dop")
		expr := bD(bE(op, bD(bE("date", "$d"), bE("timezone", genDateTZArg(t)))))
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", expr)))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genDatePartsDateV draws the corpus 'd' field for $dateToParts: a modern-range Date (so a named tz is
// byte-exact — docs/issues/date-tz-snapshot.md), a modern Timestamp / ObjectID (both coerceToDate at a
// post-1990 instant), a non-date scalar (→ 16006), or null. Missing is the caller omitting the field.
func genDatePartsDateV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 8).Draw(t, "dpv") {
	case 0, 1, 2, 3:
		return value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "dpdt"))
	case 4:
		return value.Timestamp{T: uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, "dpts")), I: rapid.Uint32().Draw(t, "dpi")}
	case 5:
		secs := uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, "dpoid"))
		var o value.ObjectID
		o[0], o[1], o[2], o[3] = byte(secs>>24), byte(secs>>16), byte(secs>>8), byte(secs)
		return o
	case 6:
		return value.Int32(rapid.Int32().Draw(t, "dpint"))
	case 7:
		return value.Null{}
	default:
		return value.Str(genStr(t, "dps"))
	}
}

// genIso8601Arg draws the iso8601 operand for $dateToParts: a constant bool, a constant null (→ null),
// a constant non-bool (40521), or the dynamic field path "$flag".
func genIso8601Arg(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "isoarg") {
	case 0, 1:
		return rapid.Bool().Draw(t, "isob")
	case 2:
		return "$flag"
	case 3:
		return nil
	default:
		return int32(5)
	}
}

// TestDiffDateToPartsRapid: $dateToParts decomposition over Date/Timestamp/ObjectID/non-date/null
// inputs, with constant/dynamic named-or-offset timezones and the iso8601 flag (constant/dynamic/
// nullish/non-bool), must agree with the oracle byte-for-byte — the {year,month,…} or
// {isoWeekYear,isoWeek,…} document (all NumberInt), nullish → null, 16006 coercion, 40517 non-string
// timezone, 40485 bad zone, 40521 non-bool iso8601, and the 40520/40522/40524 parse errors. Dates are
// modern-range so named zones are byte-exact (docs/issues/date-tz-snapshot.md).
func TestDiffDateToPartsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			if rapid.IntRange(0, 5).Draw(t, "p_d") != 0 {
				d.Set("d", genDatePartsDateV(t))
			}
			if v := genDateTZFieldV(t); !value.IsMissing(v) {
				d.Set("tz", v)
			}
			switch rapid.IntRange(0, 4).Draw(t, "p_flag") {
			case 0:
				d.Set("flag", value.Bool(rapid.Bool().Draw(t, "fb")))
			case 1:
				d.Set("flag", value.Null{})
			case 2:
				d.Set("flag", value.Int32(7))
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// Build the argument: a valid {date, [timezone], [iso8601]} object, or a parse-error form.
		var arg any
		switch rapid.IntRange(0, 9).Draw(t, "shape") {
		case 0:
			arg = "notanobject" // 40524
		case 1:
			arg = bD(bE("timezone", "UTC")) // 40522 missing date
		case 2:
			arg = bD(bE("date", "$d"), bE("bogus", int32(1))) // 40520
		default:
			fields := bson.D{bE("date", rapid.SampledFrom([]string{"$d", "$nope", "$$ROOT"}).Draw(t, "dop"))}
			if rapid.Bool().Draw(t, "havetz") {
				fields = append(fields, bE("timezone", genDateTZArg(t)))
			}
			if rapid.Bool().Draw(t, "haveiso") {
				fields = append(fields, bE("iso8601", genIso8601Arg(t)))
			}
			arg = fields
		}
		pipeline := bson.A{
			bD(bE("$sort", bD(bE("_id", 1)))),
			bD(bE("$project", bD(bE("r", bD(bE("$dateToParts", arg)))))),
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// dfpOffsetZones is the DST-free timezone set for $dateFromParts (UTC/fixed offsets have no transitions,
// so the wall-clock→instant map is total at any year — letting this test cover the full [1,9999] year
// range without touching pre-1990 historical zone data, docs/issues/date-tz-snapshot.md), plus
// bad/non-string cases. Named DST zones (with their wall→instant gap/overlap resolution) are covered by
// TestDiffDateFromPartsTZRapid.
var dfpOffsetZones = []any{"UTC", "+05:30", "-08:00", "+00", "-0930", "+14", nil, int32(5), "Bogus/Zone", "$tz"}

// genDatePartV draws a value for a $dateFromParts component: an int32/int64 in a rollover-friendly
// range, an integral or fractional double, a value outside the int16 bound, null, or a non-numeric.
func genDatePartV(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 9).Draw(t, label) {
	case 0, 1, 2, 3:
		return int32(rapid.IntRange(-5, 60).Draw(t, label+"i"))
	case 4:
		return int64(rapid.IntRange(-100, 2030).Draw(t, label+"l"))
	case 5:
		return float64(rapid.IntRange(-5, 60).Draw(t, label+"d")) // integral double
	case 6:
		return rapid.SampledFrom([]any{2.5, -1.5}).Draw(t, label+"f") // fractional → 40515
	case 7:
		return rapid.SampledFrom([]any{int32(40000), int32(-40000)}).Draw(t, label+"oob") // → 31034 (if bounded)
	case 8:
		return nil // → null
	default:
		return "x" // → 40515
	}
}

// TestDiffDateFromPartsRapid: $dateFromParts construction — natural {year,month,day,…} and ISO
// {isoWeekYear,isoWeek,isoDayOfWeek,…}, with component rollover, the int16 part bounds (31034), the
// [1,9999] year bounds (40523/31095), non-integral parts (40515), the natural/ISO mixing errors
// (40489/40525/40516), nullish propagation, and a UTC/offset timezone (40517 non-string / 40485 bad)
// — must agree with the oracle byte-for-byte. Timezones are DST-free here so the full [1,9999] year
// range is exercised; named DST zones are covered by TestDiffDateFromPartsTZRapid.
func TestDiffDateFromPartsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	// A small corpus carries the dynamic "$tz" field; the parts are inline constants.
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		switch rapid.IntRange(0, 3).Draw(t, "tzf") {
		case 0:
			d.Set("tz", value.Str(rapid.SampledFrom([]string{"UTC", "+05:30", "-08:00", "Bogus/Z"}).Draw(t, "tzfs")))
		case 1:
			d.Set("tz", value.Null{})
		case 2:
			d.Set("tz", value.Int32(5))
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		fields := bson.D{}
		iso := rapid.Bool().Draw(t, "iso")
		if iso {
			fields = append(fields, bE("isoWeekYear", rapid.SampledFrom([]any{int32(1), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "iwy")))
			if rapid.Bool().Draw(t, "hiw") {
				fields = append(fields, bE("isoWeek", genDatePartV(t, "iw")))
			}
			if rapid.Bool().Draw(t, "hidw") {
				fields = append(fields, bE("isoDayOfWeek", genDatePartV(t, "idw")))
			}
		} else {
			fields = append(fields, bE("year", rapid.SampledFrom([]any{int32(1), int32(1990), int32(2024), int32(9999), int32(0), int32(10000), 2024.0, "x", nil}).Draw(t, "yr")))
			if rapid.Bool().Draw(t, "hmo") {
				fields = append(fields, bE("month", genDatePartV(t, "mo")))
			}
			if rapid.Bool().Draw(t, "hd") {
				fields = append(fields, bE("day", genDatePartV(t, "dy")))
			}
		}
		for _, tc := range []struct {
			key  string
			have string
		}{{"hour", "hh"}, {"minute", "mi"}, {"second", "se"}, {"millisecond", "ms"}} {
			if rapid.Bool().Draw(t, tc.have) {
				fields = append(fields, bE(tc.key, genDatePartV(t, tc.have+"v")))
			}
		}
		if rapid.Bool().Draw(t, "htz") {
			fields = append(fields, bE("timezone", rapid.SampledFrom(dfpOffsetZones).Draw(t, "tzc")))
		}
		// Occasionally inject a mixing/unknown error.
		switch rapid.IntRange(0, 8).Draw(t, "err") {
		case 0:
			if iso {
				fields = append(fields, bE("month", int32(5))) // ISO + month → 40525
			} else {
				fields = append(fields, bE("isoWeek", int32(5))) // natural + isoWeek → 40489
			}
		case 1:
			fields = append(fields, bE("bogus", int32(1))) // 40518
		}

		expr := bD(bE("$dateFromParts", fields))
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// dfpDstZones are named DST zones (both hemispheres, half-hour and 30-min-DST and southern zones)
// exercised by $dateFromParts construction at modern dates, where moncko's wallToInstant port of
// timelib's do_adjust_timezone must match the oracle even for ambiguous wall times (DST gaps/overlaps).
var dfpDstZones = []string{
	"America/New_York", "America/Los_Angeles", "America/Chicago", "America/Denver", "America/St_Johns",
	"America/Sao_Paulo", "America/Santiago", "Europe/London", "Europe/Paris", "Europe/Berlin", "Europe/Dublin",
	"Australia/Sydney", "Australia/Lord_Howe", "Australia/Adelaide", "Pacific/Auckland", "Pacific/Chatham",
	"Asia/Tehran", "Africa/Cairo",
}

// TestDiffDateFromPartsTZRapid: $dateFromParts construction in a named DST zone at modern wall times
// (years ≥1990 to stay above the historical-snapshot envelope — docs/issues/date-tz-snapshot.md) must
// match the oracle byte-for-byte, including wall times that fall in a spring-forward gap or fall-back
// overlap (where moncko's wallToInstant replicates timelib's sign-asymmetric DST resolution). Months
// are biased toward the transition months and hours toward 0–3 so gaps/overlaps are hit often.
func TestDiffDateFromPartsTZRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	insertBoth(t, b, coll, []bson.Raw{idDoc(0)})
	rapid.Check(t, func(t *rapid.T) {
		z := rapid.SampledFrom(dfpDstZones).Draw(t, "z")
		mo := rapid.SampledFrom([]int{1, 3, 3, 4, 4, 6, 9, 10, 10, 11, 11, 12}).Draw(t, "mo") // transition months weighted
		hr := rapid.SampledFrom([]int{0, 1, 2, 2, 3, 12, 23}).Draw(t, "hr")                   // gap/overlap hours weighted
		var fields bson.D
		if rapid.Bool().Draw(t, "iso") {
			fields = bson.D{
				bE("isoWeekYear", rapid.IntRange(1990, 2200).Draw(t, "iwy")),
				bE("isoWeek", rapid.IntRange(1, 53).Draw(t, "iw")),
				bE("isoDayOfWeek", rapid.IntRange(1, 7).Draw(t, "idw")),
				bE("hour", hr), bE("minute", rapid.SampledFrom([]int{0, 15, 30, 45}).Draw(t, "mi")),
				bE("timezone", z),
			}
		} else {
			fields = bson.D{
				bE("year", rapid.IntRange(1990, 2200).Draw(t, "yr")),
				bE("month", mo),
				bE("day", rapid.IntRange(1, 31).Draw(t, "day")),
				bE("hour", hr), bE("minute", rapid.SampledFrom([]int{0, 15, 30, 45}).Draw(t, "mi")),
				bE("second", rapid.IntRange(0, 59).Draw(t, "se")),
				bE("timezone", z),
			}
		}
		pipeline := bson.A{bD(bE("$project", bD(bE("r", bD(bE("$dateFromParts", fields))))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// dateMathZones / dateMathUnits / dateMathSOW drive the date-arithmetic differential. Named zones are
// paired only with modern dates (≥1990) so historical-snapshot divergence is out of scope
// (docs/issues/date-tz-snapshot.md); wall→instant in DST gaps is handled by wallToInstant.
var dateMathZones = []any{"UTC", "America/New_York", "Europe/Paris", "Australia/Sydney", "Australia/Lord_Howe",
	"Asia/Kolkata", "+05:30", "-08:00", "+00", nil, int32(5), "Bogus/Z", "$tz"}

// dateMathSafeZones is the DST-free timezone set for the result-producing ops ($dateAdd/$dateSubtract/
// $dateTrunc): a large amount or binSize can move the result far outside the modern window, and a named
// zone would then hit the pre-1990 historical-snapshot gap (docs/issues/date-tz-snapshot.md). Offsets
// have no transitions, so they are exact at any instant. Named-zone wall→instant (dateAdd/dateTrunc) is
// verified by the wallToInstant tests; the dateDiff offset correction keeps named zones (modern inputs).
var dateMathSafeZones = []any{nil, "UTC", "+05:30", "-08:00", "+00", "-0930", int32(5), "Bogus/Z"}
var dateMathUnits = []any{"year", "quarter", "month", "week", "day", "hour", "minute", "second", "millisecond",
	"fortnight", nil, int32(7)}
var dateMathSOW = []any{"monday", "sunday", "wednesday", "sat", "funday", nil}

// genDateMathDate draws a date operand: a modern Date, a Timestamp/ObjectID (coercible), a non-date
// (→ type error), null, or the dynamic field path "$d".
func genDateMathDate(t *rapid.T, label string) any {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0, 1, 2, 3:
		return bson.DateTime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, label+"dt"))
	case 4:
		return "$d"
	case 5:
		return nil
	case 6:
		return int32(5) // non-date → coercion error
	default:
		return bson.Timestamp{T: uint32(rapid.Int64Range(631152000, 4294967295).Draw(t, label+"ts")), I: 1}
	}
}

// genDateAmount draws an 'amount' for $dateAdd/$dateSubtract: a small int, a constant null, a
// non-integral double, or a field path.
func genDateAmount(t *rapid.T) any {
	switch rapid.IntRange(0, 6).Draw(t, "amt") {
	case 0, 1, 2, 3:
		return rapid.IntRange(-4000, 4000).Draw(t, "amti")
	case 4:
		return nil
	case 5:
		return 1.5 // non-integral → 5166405
	default:
		return "$amt"
	}
}

// TestDiffDateMathRapid: $dateAdd / $dateSubtract / $dateDiff / $dateTrunc over modern dates and the
// curated zone set must agree with the oracle byte-for-byte — the computed date/diff (a NumberLong for
// $dateDiff, a Date for the others), nullish propagation, and the parse/eval error codes (unknown unit
// FailedToParse, non-string unit 5439013, bad startOfWeek 5439015/5439016, non-string/bad timezone
// 40517/40485, non-date 5166403/5166307/5439012, non-integer amount 5166405, binSize 5439017/5439018,
// and the per-operator parse errors). DST gaps/overlaps and last-day-of-month are exercised via the
// modern-date range; offsets and UTC are exact at any date.
func TestDiffDateMathRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "docd")))
		d.Set("amt", value.Int64(rapid.Int64Range(-4000, 4000).Draw(t, "docamt")))
		if v := genDateTZFieldV(t); !value.IsMissing(v) {
			d.Set("tz", v)
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		var expr bson.D
		switch rapid.IntRange(0, 3).Draw(t, "op") {
		case 0, 1:
			op := "$dateAdd"
			if rapid.Bool().Draw(t, "sub") {
				op = "$dateSubtract"
			}
			args := bson.D{
				bE("startDate", genDateMathDate(t, "sd")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
				bE("amount", genDateAmount(t)),
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
			}
			if rapid.IntRange(0, 9).Draw(t, "drop") == 0 { // occasionally drop a required arg / add unknown
				args = args[:rapid.IntRange(0, len(args)).Draw(t, "n")]
			}
			expr = bD(bE(op, args))
		case 2:
			args := bson.D{
				bE("startDate", genDateMathDate(t, "sd")),
				bE("endDate", genDateMathDate(t, "ed")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathZones).Draw(t, "tz")))
			}
			if rapid.Bool().Draw(t, "hsow") {
				args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
			}
			expr = bD(bE("$dateDiff", args))
		default:
			args := bson.D{
				bE("date", genDateMathDate(t, "dd")),
				bE("unit", rapid.SampledFrom(dateMathUnits).Draw(t, "u")),
			}
			if rapid.Bool().Draw(t, "hbin") {
				args = append(args, bE("binSize", rapid.SampledFrom([]any{int32(1), int32(5), int32(0), int32(-3), int64(15), 2.5, nil, "$amt"}).Draw(t, "bin")))
			}
			if rapid.Bool().Draw(t, "htz") {
				args = append(args, bE("timezone", rapid.SampledFrom(dateMathSafeZones).Draw(t, "tz")))
			}
			if rapid.Bool().Draw(t, "hsow") {
				args = append(args, bE("startOfWeek", rapid.SampledFrom(dateMathSOW).Draw(t, "sow")))
			}
			expr = bD(bE("$dateTrunc", args))
		}
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// TestDiffDateConstNullFold pins the date operators' optimize-time constant-nullish handling, which
// differs by operator: a constant-null timezone folds $dateToParts/$dateFromParts/$dateAdd/$dateDiff/
// $dateTrunc to null (the isNullOrConstant→const-null branch), pre-empting later validations and even a
// non-coercible dynamic date — but the component extractors do NOT fold (they still coerce the date,
// erroring 16006). A constant-null unit/startOfWeek likewise folds the arithmetic ops to null. These
// combos (a constant-nullish arg with a dynamic/bad sibling) are not produced by the rapid generators.
func TestDiffDateConstNullFold(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	mk := func(d bson.D) bson.Raw { r, _ := bson.Marshal(d); return r }
	insertBoth(t, b, coll, []bson.Raw{mk(bson.D{{"_id", 0}, {"d", bson.DateTime(1717000000000)}, {"bad", "x"}})})

	cases := []any{
		bD(bE("$hour", bD(bE("date", "$bad"), bE("timezone", nil)))),                                                      // extractor: 16006 (no fold)
		bD(bE("$dateToParts", bD(bE("date", "$bad"), bE("timezone", nil)))),                                               // fold → null
		bD(bE("$dateFromParts", bD(bE("year", "$bad"), bE("timezone", nil)))),                                             // fold → null
		bD(bE("$dateDiff", bD(bE("startDate", "$d"), bE("endDate", "$d"), bE("unit", nil), bE("startOfWeek", "funday")))), // null unit pre-empts bad sow
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "year"), bE("startOfWeek", nil)))),                            // null sow folds even for non-week
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "year"), bE("timezone", nil), bE("binSize", "x")))),           // null tz pre-empts bad binSize
		bD(bE("$dateAdd", bD(bE("startDate", "$d"), bE("unit", nil), bE("amount", 1), bE("timezone", "Bogus/Z")))),        // null unit pre-empts bad tz
		bD(bE("$dateTrunc", bD(bE("date", "$d"), bE("unit", "hour")))),                                                    // sanity: real value
	}
	for i, expr := range cases {
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
		})
	}
}

// d2sSpecifiers are the $dateToString format pieces (every valid specifier + literal separators) the
// differential composes into random format strings.
var d2sSpecifiers = []string{"%Y", "%G", "%m", "%d", "%H", "%M", "%S", "%L", "%j", "%w", "%u", "%U",
	"%V", "%b", "%B", "%z", "%Z", "%%", "%Q", "-", ":", " ", "T", "x", "%"}

// d2sZones spans UTC, named (no "Z" in the default format), and offset (zero → "Z") zones plus
// bad/non-string cases, exercising the isUtcZone branch of the default format.
var d2sZones = []any{"UTC", "America/New_York", "Europe/Paris", "Australia/Lord_Howe", "Asia/Kathmandu",
	"GMT", "Etc/UTC", "+00", "+05:30", "-08:00", nil, int32(5), "Bogus/Z", "$tz"}

// TestDiffDateToStringRapid: $dateToString over modern dates with random format strings (all valid
// specifiers, literals, and the bad '%Q'/dangling '%' cases) and the UTC/named/offset zones must agree
// with the oracle byte-for-byte — the rendered string, the default-format "Z" suffix (UTC/zero-offset
// only), nullish/onNull handling, the 18533/18535/18536 format errors, 18537 out-of-range components,
// 16006 non-date, and the timezone errors. Modern dates keep named zones byte-exact
// (docs/issues/date-tz-snapshot.md); occasional far dates exercise the 18537 range guard.
func TestDiffDateToStringRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		switch rapid.IntRange(0, 6).Draw(t, "dk") {
		case 0:
			d.Set("d", value.Null{})
		case 1:
			// missing date
		case 2:
			d.Set("d", value.Str("x")) // non-date → 16006
		case 3:
			d.Set("d", value.Datetime(rapid.Int64Range(253402300800000, 290000000000000).Draw(t, "far"))) // year ≥10000 → 18537
		default:
			d.Set("d", value.Datetime(rapid.Int64Range(dateTZ1990, dateTZ2200).Draw(t, "d")))
		}
		if v := genDateTZFieldV(t); !value.IsMissing(v) {
			d.Set("tz", v)
		}
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		args := bson.D{bE("date", rapid.SampledFrom([]any{"$d", "$nope"}).Draw(t, "dop"))}
		switch rapid.IntRange(0, 4).Draw(t, "fk") { // format: random string / null / non-string / absent
		case 0, 1, 2:
			n := rapid.IntRange(0, 6).Draw(t, "flen")
			var f string
			for i := 0; i < n; i++ {
				f += rapid.SampledFrom(d2sSpecifiers).Draw(t, "fs")
			}
			args = append(args, bE("format", f))
		case 3:
			args = append(args, bE("format", nil))
		}
		if rapid.Bool().Draw(t, "htz") {
			args = append(args, bE("timezone", rapid.SampledFrom(d2sZones).Draw(t, "tz")))
		}
		if rapid.Bool().Draw(t, "honnull") {
			args = append(args, bE("onNull", rapid.SampledFrom([]any{"N/A", int32(7), nil}).Draw(t, "on")))
		}
		expr := bD(bE("$dateToString", args))
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genTsFieldV draws a corpus field for $tsSecond/$tsIncrement: a Timestamp (incl. the uint32 extremes),
// null, or a non-timestamp scalar (→ 5687301/5687302). Missing is the caller omitting the field.
func genTsFieldV(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 6).Draw(t, "tsv") {
	case 0, 1, 2, 3:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "T"), I: rapid.Uint32().Draw(t, "I")}
	case 4:
		return value.Null{}
	case 5:
		return value.Int32(rapid.Int32().Draw(t, "tsi"))
	default:
		return value.Datetime(rapid.Int64().Draw(t, "tsd"))
	}
}

// TestDiffTsRapid: $tsSecond / $tsIncrement extract a Timestamp's seconds / increment field as a
// NumberLong; a nullish argument is null and any non-timestamp is 5687301 / 5687302. Must agree with
// the oracle byte-for-byte.
func TestDiffTsRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			for _, f := range []string{"a", "b"} {
				if rapid.IntRange(0, 4).Draw(t, "p_"+f) != 0 {
					d.Set(f, genTsFieldV(t))
				}
			}
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)
		op := rapid.SampledFrom([]string{"$tsSecond", "$tsIncrement"}).Draw(t, "op")
		operand := rapid.SampledFrom([]any{"$a", "$b", "$nope", "$$ROOT"}).Draw(t, "operand")
		expr := bD(bE(op, operand))
		pipeline := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// convStrings is the curated string corpus for string→number/objectId cells (well-behaved numbers,
// signs, scientific, inf/nan, hex 0x/0X, 24-hex ObjectIDs, underflow/overflow, and garbage).
var convStrings = []string{"123", "1.5", "0x1F", "0X1f", "0X1.8p3", "1e3", "+5", "-5", "inf", "Infinity",
	"nan", "NaN", "-0", "9999999999999999999", "3.14", "1.5e10", "", "abc", "12abc", "  ", "2147483648",
	"1e-400", "1e309", "0", "5ab9cbfa31c2ab715d42129e", "5AB9CBFA31C2AB715D42129E", "XYZ", "-2147483648"}

// genConvInput draws a $convert input: numerics (with NaN/±Inf and overflow-prone magnitudes), bool,
// date (incl. out-of-printable-range), ObjectID, Timestamp, string (curated corpus), null. BinData is
// excluded (its cells are deferred to a later chunk).
func genConvInput(t *rapid.T) value.Value {
	switch rapid.IntRange(0, 10).Draw(t, "ci") {
	case 0:
		return value.Int32(rapid.Int32().Draw(t, "i32"))
	case 1:
		return value.Int64(rapid.Int64().Draw(t, "i64"))
	case 2:
		return value.Double(rapid.SampledFrom([]float64{0, 1.5, -2.5, 3e9, 1e30, 1e16, 1e15,
			1234567.0, math.NaN(), math.Inf(1), math.Inf(-1), math.Copysign(0, -1), 5e-324, 2.5e-8}).Draw(t, "f"))
	case 3:
		return value.Double(rapid.Float64().Draw(t, "rf"))
	case 4:
		return rapid.SampledFrom(decimalSamples).Draw(t, "dec")
	case 5:
		return value.Bool(rapid.Bool().Draw(t, "b"))
	case 6:
		return value.Datetime(rapid.SampledFrom([]int64{0, 1717003600123, -2208988800000, 253402300799000, 253402300800000, math.MaxInt64}).Draw(t, "dt"))
	case 7:
		return genOID(t)
	case 8:
		return value.Timestamp{T: rapid.Uint32().Draw(t, "T"), I: rapid.Uint32().Draw(t, "I")}
	case 9:
		return value.Str(rapid.SampledFrom(convStrings).Draw(t, "s"))
	default:
		return value.Null{}
	}
}

// convDeferred reports whether (input, target alias) is skipped by the differential: a still-deferred
// cell — string→date (the free-form parser) and string→binData (the BinData chunk), which loud-fail 115
// — or double-NaN→decimal, whose decimal NaN payload is non-contractual (docs/issues/decimal-update-bytes.md).
func convDeferred(in value.Value, to string) bool {
	if _, ok := in.(value.Str); ok {
		return to == "date" || to == "binData"
	}
	if d, ok := in.(value.Double); ok {
		return to == "decimal" && math.IsNaN(float64(d))
	}
	return false
}

// TestDiffConvertRapid: $convert and the $to* shorthands over the implemented matrix (numeric/bool/date/
// objectId/timestamp inputs → double/int/long/decimal/string/bool/date/objectId targets) must agree with
// the oracle byte-for-byte — converted values, the overflow/NaN/Inf ConversionFailure (241), onError
// (catches 241) / onNull, the 'to' forms (alias / numeric code / {type} / missing / invalid / null), and
// the parse errors. String/BinData inputs and the decimal↔double cells are deferred to a later chunk.
func TestDiffConvertRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	aliases := []string{"double", "int", "long", "decimal", "string", "bool", "date", "objectId"}
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		in := genConvInput(t)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("v", in)
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})
		var expr bson.D
		switch rapid.IntRange(0, 8).Draw(t, "shape") {
		case 0, 1, 2, 3: // $convert with an alias 'to' (+ optional onError/onNull)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return
			}
			args := bson.D{bE("input", "$v"), bE("to", to)}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", rapid.SampledFrom([]any{"ERR", int32(-1), nil}).Draw(t, "oe")))
			}
			if rapid.Bool().Draw(t, "hon") {
				args = append(args, bE("onNull", rapid.SampledFrom([]any{"NULL", int32(0), nil}).Draw(t, "on")))
			}
			expr = bD(bE("$convert", args))
		case 4: // 'to' as a numeric code / 2.5 / 99 / {type} / missing / invalid / null
			tov := rapid.SampledFrom([]any{int32(1), int32(2), int32(16), int32(18), int32(19), int32(7), int32(8), int32(9),
				int32(99), 2.0, 2.5, bson.D{{"type", "string"}}, "missing", "bogusType", "object", nil}).Draw(t, "tov")
			if c, ok := tov.(int32); ok {
				codeAlias := map[int32]string{1: "double", 2: "string", 16: "int", 18: "long", 19: "decimal", 7: "objectId", 8: "bool", 9: "date"}
				if a := codeAlias[c]; a != "" && convDeferred(in, a) {
					return // a still-deferred cell reached via a numeric type code
				}
			}
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", tov)}))
		case 5: // format present (validation; ignored by non-BinData cells)
			to := rapid.SampledFrom(aliases).Draw(t, "to")
			if convDeferred(in, to) {
				return
			}
			f := rapid.SampledFrom([]any{"auto", "base64", "hex", "nope", int32(5), nil}).Draw(t, "fmt")
			expr = bD(bE("$convert", bson.D{bE("input", "$v"), bE("to", to), bE("format", f)}))
		case 6: // parse-error shapes
			expr = bD(bE("$convert", rapid.SampledFrom([]any{
				"x", bson.D{{"to", "int"}}, bson.D{{"input", int32(5)}}, bson.D{{"input", int32(5)}, {"to", "int"}, {"bogus", 1}},
			}).Draw(t, "perr")))
		default: // $to* aliases
			al := rapid.SampledFrom([]string{"$toString", "$toInt", "$toLong", "$toDouble", "$toDecimal", "$toBool", "$toDate", "$toObjectId"}).Draw(t, "al")
			aliasTarget := map[string]string{"$toString": "string", "$toInt": "int", "$toLong": "long",
				"$toDouble": "double", "$toDecimal": "decimal", "$toBool": "bool", "$toDate": "date", "$toObjectId": "objectId"}
			if convDeferred(in, aliasTarget[al]) {
				return // string→date (free-form) or double-NaN→decimal (non-contractual)
			}
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE(al, bson.A{"$v"}))
			} else {
				expr = bD(bE(al, "$v"))
			}
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

func isStrV(v value.Value) bool { _, ok := v.(value.Str); return ok }

// convBinFormats / convBin*Subtypes / convBinStrings drive the BinData $convert differential. Subtypes
// are kept to those accepting arbitrary bytes without mongod's per-subtype output/insert validation
// (general 0 / user-defined 128,255) plus the invalid cases; 4=newUUID is used only where the data is a
// valid 16-byte UUID. The full valid-subtype range (incl. 5/8/9) is pinned by a probe, not here.
var convBinFormats = []any{"auto", "base64", "base64url", "hex", "utf8", "uuid", "bogus", int32(5), nil}
var convBinStrSubtypes = []any{int32(0), int32(4), int32(128), int32(255), int32(10), int32(127), int32(-1), 2.5, "x"}
var convBinBinSubtypes = []any{int32(0), int32(128), int32(255), int32(10), int32(127), int32(-1), 2.5, "x"}
var convBinStrings = []string{"AQIDBAU=", "AQIDBAU", "0102030405", "hello", "01234567-89ab-cdef-0123-456789abcdef",
	"not-a-uuid", "!!!bad", "0G", "", "AB-_", "f0f0"}

// TestDiffConvertBinRapid: the BinData $convert cells — string→BinData and BinData→string (formats
// base64/base64url/hex/utf8/uuid/auto) and BinData→BinData (subtype change) plus $toUUID — must agree
// with the oracle byte-for-byte: the encoded/decoded value, the format-required error (4341115), the
// subtype validation (4341106/4341107/4341108), the uuid/subtype mismatch and decode failures
// (ConversionFailure 241), and onError.
func TestDiffConvertBinRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		d := value.NewDocument()
		d.Set("_id", value.Int32(0))
		d.Set("bin", value.Binary{Subtype: byte(rapid.SampledFrom([]int{0, 128, 255}).Draw(t, "binsub")), Data: rapid.SliceOfN(rapid.Byte(), 0, 18).Draw(t, "bindata")})
		d.Set("uuid", value.Binary{Subtype: 4, Data: rapid.SliceOfN(rapid.Byte(), 16, 16).Draw(t, "uuiddata")})
		d.Set("s", value.Str(rapid.SampledFrom(convBinStrings).Draw(t, "s")))
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		insertBoth(t, b, coll, []bson.Raw{raw})

		var expr bson.D
		switch rapid.IntRange(0, 4).Draw(t, "shape") {
		case 0: // string → BinData {type, subtype} with format
			to := bson.D{{"type", "binData"}, {"subtype", rapid.SampledFrom(convBinStrSubtypes).Draw(t, "st")}}
			args := bson.D{bE("input", "$s"), bE("to", to)}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 1: // BinData → string with format
			args := bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", "string")}
			if rapid.Bool().Draw(t, "hf") {
				args = append(args, bE("format", rapid.SampledFrom(convBinFormats).Draw(t, "f")))
			}
			if rapid.Bool().Draw(t, "hoe") {
				args = append(args, bE("onError", "ERR"))
			}
			expr = bD(bE("$convert", args))
		case 2: // BinData → BinData (subtype change)
			to := bson.D{{"type", "binData"}, {"subtype", rapid.SampledFrom(convBinBinSubtypes).Draw(t, "st")}}
			expr = bD(bE("$convert", bson.D{bE("input", rapid.SampledFrom([]string{"$bin", "$uuid"}).Draw(t, "bi")), bE("to", to)}))
		case 3: // $toUUID
			if rapid.Bool().Draw(t, "arr") {
				expr = bD(bE("$toUUID", bson.A{"$s"}))
			} else {
				expr = bD(bE("$toUUID", "$s"))
			}
		default: // BinData → bool / numeric code targets
			expr = bD(bE("$convert", bson.D{bE("input", "$bin"), bE("to", rapid.SampledFrom([]any{"bool", "int", "string", int32(5)}).Draw(t, "tt"))}))
		}
		cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))
	})
}

// genHashOperand draws the argument expression for $toHashedIndexKey over the inserted field "v": the
// field path itself, a missing field (→ null hash), $$ROOT (the whole document), an array operand (a
// two-element array value — parseOperand treats it as ONE value, never an argument list), an object
// literal operand, and a nested operator. These exercise the recursive walk over every value kind plus
// the squash, and confirm the no-arity-check operand parse.
func genHashOperand(t *rapid.T) any {
	switch rapid.IntRange(0, 5).Draw(t, "op") {
	case 0:
		return "$v"
	case 1:
		return "$nope" // missing → hashed as null
	case 2:
		return "$$ROOT"
	case 3:
		return bson.A{"$v", "$v"} // a single array value to hash, not two arguments
	case 4:
		return bD(bE("a", "$v"), bE("b", "$nope")) // object literal: a missing sub-field is dropped
	default:
		return bD(bE("$ifNull", bson.A{"$nope", "$v"})) // nested operator operand
	}
}

// TestDiffToHashedIndexKeyRapid: $toHashedIndexKey (BSONElementHasher::hash64, seed 0) over the full
// spread of stored value kinds must agree with the oracle. The SBE arm ($project) compares the emitted
// NumberLong byte-for-byte — the exact hash. The classic arm (find with $expr) compares the hash to a
// random int64 threshold so the match set depends on the exact hash, exercising the classic engine path
// and confirming both mongod engines (and moncko's single engine) compute the same value.
func TestDiffToHashedIndexKeyRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 6).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			d.Set("v", genValue(2).Draw(t, "v"))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		// SBE: $project the exact hash.
		operand := genHashOperand(t)
		pipe := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", bD(bE("$toHashedIndexKey", operand))))))}
		cmd := bD(bE("aggregate", coll), bE("pipeline", pipe), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, cmd), runAggregate(t, b.moncko, cmd))

		// Classic: find with $expr comparing the hash to a random threshold (match set depends on the value).
		cmpOp := rapid.SampledFrom([]string{"$lt", "$lte", "$gt", "$gte", "$eq", "$ne"}).Draw(t, "cmp")
		thr := rapid.SampledFrom([]int64{0, math.MinInt64, math.MaxInt64,
			rapid.Int64().Draw(t, "thr_rand"), 2338878944348059895}).Draw(t, "thr")
		filter := bson.D{bE("$expr", bD(bE(cmpOp, bson.A{bD(bE("$toHashedIndexKey", "$v")), thr})))}
		compareResults(t, runFind(t, b.oracle, coll, filter), runFind(t, b.moncko, coll, filter))
	})
}

// randArg is a $rand argument candidate and whether mongod accepts it ($rand requires an EMPTY object;
// an empty array is also accepted, since BSONElement::Obj() reads an array as a BSONObj). Non-empty
// object/array → 3040501; any non-object/array → 10065.
type randArg struct {
	arg   any
	valid bool
}

var randArgs = []randArg{
	{bD(), true},                   // {} — the canonical form
	{bson.A{}, true},               // [] — empty array, accepted
	{bD(bE("x", int32(1))), false}, // non-empty object → 3040501
	{bson.A{int32(1)}, false},      // non-empty array → 3040501
	{int32(5), false},              // non-object/array → 10065
	{"x", false},                   // non-object/array → 10065
	{nil, false},                   // null → 10065
	{2.5, false},                   // non-object/array → 10065
	{true, false},                  // non-object/array → 10065
}

// assertRandResult checks a $rand result document's field "r": it must be a double in [0.0, 1.0) — the
// kMinValue/kMaxValue contract. Returns the value (NaN sentinel on failure) for non-folding checks.
func assertRandResult(t failer, who string, doc bson.Raw) float64 {
	t.Helper()
	f, ok := doc.Lookup("r").DoubleOK()
	if !ok {
		t.Errorf("%s: $rand result is not a double: %s", who, doc.String())
		return math.NaN()
	}
	if !(f >= 0.0 && f < 1.0) {
		t.Errorf("%s: $rand result %v is outside [0,1)", who, f)
	}
	return f
}

// TestDiffRandRapid: $rand's PARSE contract must match the oracle byte-for-byte across both the SBE
// ($project) and classic ($match $expr) pipeline shapes — empty object/array succeed, a non-empty
// object/array is 3040501, a non-object/array is 10065. The VALUE is non-deterministic (a uniform
// double in [0,1) drawn per evaluation), so it cannot be compared to the oracle; instead, when parsing
// succeeds, both backends must independently return a double in [0,1) for every document.
func TestDiffRandRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		clearColl(t, b, coll)
		ndocs := rapid.IntRange(1, 5).Draw(t, "ndocs")
		docs := make([]bson.Raw, ndocs)
		for i := range docs {
			d := value.NewDocument()
			d.Set("_id", value.Int32(int32(i)))
			raw, err := d.ToRaw()
			if err != nil {
				panic(err)
			}
			docs[i] = raw
		}
		insertBoth(t, b, coll, docs)

		ra := rapid.SampledFrom(randArgs).Draw(t, "randarg")
		expr := bD(bE("$rand", ra.arg))

		// SBE shape: $project the value.
		pcmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("r", expr))))}), bE("cursor", bD()))
		po := runAggregate(t, b.oracle, pcmd)
		pm := runAggregate(t, b.moncko, pcmd)
		if ra.valid {
			if po.failed || pm.failed {
				t.Errorf("$rand(%v) project: unexpected failure oracle=%v(%d) moncko=%v(%d)", ra.arg, po.failed, po.code, pm.failed, pm.code)
			} else {
				for _, d := range po.docs {
					assertRandResult(t, "oracle", d)
				}
				for _, d := range pm.docs {
					assertRandResult(t, "moncko", d)
				}
			}
		} else {
			compareResults(t, po, pm) // both must fail with the same parse-error code
		}

		// Classic shape: $match $expr (always true for valid rand, since rand < 2.0); error parity otherwise.
		mcmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{
			bD(bE("$match", bD(bE("$expr", bD(bE("$lt", bson.A{expr, 2.0})))))),
			bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", bD(bE("_id", 1)))),
		}), bE("cursor", bD()))
		compareResults(t, runAggregate(t, b.oracle, mcmd), runAggregate(t, b.moncko, mcmd))
	})
}

// TestDiffRandNotFolded pins the entailed invariant that $rand is NOT constant-folded: evaluated over
// many documents it yields more than one distinct value (a folded $rand would emit one shared value to
// every document). Verified independently on each backend (the values are non-deterministic), and each
// value lies in [0,1).
func TestDiffRandNotFolded(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	clearColl(t, b, coll)
	const n = 50
	docs := make([]bson.Raw, n)
	for i := range docs {
		d := value.NewDocument()
		d.Set("_id", value.Int32(int32(i)))
		raw, err := d.ToRaw()
		if err != nil {
			t.Fatal(err)
		}
		docs[i] = raw
	}
	insertBoth(t, b, coll, docs)
	cmd := bD(bE("aggregate", coll), bE("pipeline", bson.A{bD(bE("$project", bD(bE("r", bD(bE("$rand", bD()))))))}), bE("cursor", bD()))
	for _, who := range []struct {
		name string
		c    *mongo.Client
	}{{"oracle", b.oracle}, {"moncko", b.moncko}} {
		res := runAggregate(t, who.c, cmd)
		if res.failed {
			t.Fatalf("%s: $rand project failed code=%d", who.name, res.code)
		}
		seen := map[float64]bool{}
		for _, d := range res.docs {
			seen[assertRandResult(t, who.name, d)] = true
		}
		if len(seen) < 2 {
			t.Errorf("%s: $rand produced %d distinct value(s) over %d docs — looks constant-folded", who.name, len(seen), n)
		}
	}
}
