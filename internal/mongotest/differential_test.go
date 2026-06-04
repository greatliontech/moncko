//go:build conformance

package mongotest

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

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
	docs                []bson.Raw
	constructedDocPaths []string
	code                int32
	failed              bool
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

func runFindAllByID(t failer, c *mongo.Client, coll string) findResult {
	t.Helper()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	return runFind(t, c, coll, bD(), byID)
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

// compareResultsLogical is compareResults with field-order-INSENSITIVE equality for the result document
// root and any explicitly named constructed document paths (still value-exact and array-order-sensitive).
// Update/aggregation results carry server-constructed fields whose order mongod itself does not guarantee
// (a documented non-contract, testing.md §5), so a $set/upsert that agrees on every field+value but
// orders them differently is not a divergence. Passthrough embedded documents stay byte/order-checked
// unless their path is named here.
func compareResultsLogical(t failer, oracle, moncko findResult, constructedDocPaths ...string) {
	t.Helper()
	constructedDocPaths = mergeConstructedDocPaths(constructedDocPaths, oracle.constructedDocPaths, moncko.constructedDocPaths)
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
		if !docLogicalEqual(oracle.docs[i], moncko.docs[i], constructedDocPaths...) {
			t.Errorf("doc %d differs (field-order-insensitive):\n oracle: %s\n moncko: %s", i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

// compareResultsApprox is compareResultsLogical with a relative tolerance on double scalars
// (docApproxEqual) — for accumulators whose result is irrational ($stdDevPop/$stdDevSamp).
func compareResultsApprox(t failer, oracle, moncko findResult, constructedDocPaths ...string) {
	t.Helper()
	constructedDocPaths = mergeConstructedDocPaths(constructedDocPaths, oracle.constructedDocPaths, moncko.constructedDocPaths)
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
		if !docApproxEqual(oracle.docs[i], moncko.docs[i], constructedDocPaths...) {
			t.Errorf("doc %d differs (approx):\n oracle: %s\n moncko: %s", i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

func compareUpdatePostState(t failer, oracle, moncko findResult, originals []bson.Raw, constructedDocPaths []string) {
	compareMutationPostState(t, "post-update", oracle, moncko, originals, constructedDocPaths)
}

func compareMutationPostState(t failer, label string, oracle, moncko findResult, originals []bson.Raw, constructedDocPaths []string) {
	t.Helper()
	if oracle.failed != moncko.failed {
		t.Errorf("%s find success/failure differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)", label,
			oracle.failed, oracle.code, moncko.failed, moncko.code)
		return
	}
	if oracle.failed {
		if oracle.code != moncko.code {
			t.Errorf("%s find error code differs: oracle=%d moncko=%d", label, oracle.code, moncko.code)
		}
		return
	}
	if len(oracle.docs) != len(moncko.docs) {
		t.Errorf("%s result length differs: oracle=%d moncko=%d", label, len(oracle.docs), len(moncko.docs))
		return
	}
	originalByID := rawDocsByID(originals)
	for i := range oracle.docs {
		if id, ok := rawIDKey(oracle.docs[i]); ok && bytes.Equal(oracle.docs[i], originalByID[id]) {
			if !bytes.Equal(oracle.docs[i], moncko.docs[i]) {
				t.Errorf("untouched %s doc %d differs byte-for-byte:\n oracle: %s\n moncko: %s", label, i, oracle.docs[i].String(), moncko.docs[i].String())
			}
			continue
		}
		if !docLogicalEqual(oracle.docs[i], moncko.docs[i], constructedDocPaths...) {
			t.Errorf("%s doc %d differs:\n oracle: %s\n moncko: %s", label, i, oracle.docs[i].String(), moncko.docs[i].String())
		}
	}
}

func rawDocsByID(docs []bson.Raw) map[string]bson.Raw {
	out := make(map[string]bson.Raw, len(docs))
	for _, doc := range docs {
		id, ok := rawIDKey(doc)
		if ok {
			out[id] = doc
		}
	}
	return out
}

func rawIDKey(doc bson.Raw) (string, bool) {
	id := doc.Lookup("_id")
	if id.Type == 0 {
		return "", false
	}
	return string([]byte{byte(id.Type)}) + string(id.Value), true
}

func mergeConstructedDocPaths(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, path := range group {
			if seen[path] {
				continue
			}
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

func constructedDocPathsFromUpdate(u any) []string {
	switch u := u.(type) {
	case bson.D:
		return constructedDocPathsFromUpdateDoc(u)
	case bson.A:
		return constructedDocPathsFromPipeline(u)
	default:
		return nil
	}
}

func constructedDocPathsFromFindAndModify(cmd bson.D) []string {
	for _, e := range cmd {
		if e.Key == "update" {
			return constructedDocPathsFromUpdate(e.Value)
		}
	}
	return nil
}

func constructedDocPathsFromUpdateDoc(update bson.D) []string {
	if len(update) == 0 {
		return nil
	}
	if !strings.HasPrefix(update[0].Key, "$") {
		return nil
	}
	var paths []string
	for _, op := range update {
		switch op.Key {
		case "$set", "$setOnInsert":
			spec, ok := op.Value.(bson.D)
			if !ok {
				continue
			}
			for _, field := range spec {
				appendConstructedExprDocPaths(&paths, logicalUpdatePath(field.Key), field.Value)
			}
		}
	}
	return mergeConstructedDocPaths(paths)
}

func logicalUpdatePath(path string) string {
	parts := strings.Split(path, ".")
	out := ""
	for _, part := range parts {
		if part == "$" || part == "$[]" || (strings.HasPrefix(part, "$[") && strings.HasSuffix(part, "]")) {
			out += "[]"
			continue
		}
		if out == "" {
			out = part
			continue
		}
		out += "." + part
	}
	return out
}

func constructedDocPathsFromAggregateCommand(cmd bson.D) []string {
	for _, e := range cmd {
		if e.Key != "pipeline" {
			continue
		}
		pipeline, ok := e.Value.(bson.A)
		if !ok {
			return nil
		}
		return constructedDocPathsFromPipeline(pipeline)
	}
	return nil
}

func constructedDocPathsFromPipeline(pipeline bson.A) []string {
	var paths []string
	for _, stageAny := range pipeline {
		stage, ok := stageAny.(bson.D)
		if !ok || len(stage) != 1 {
			continue
		}
		op := stage[0]
		switch op.Key {
		case "$set", "$addFields":
			spec, ok := op.Value.(bson.D)
			if !ok {
				continue
			}
			for _, field := range spec {
				appendConstructedExprDocPaths(&paths, field.Key, field.Value)
			}
		case "$project":
			spec, ok := op.Value.(bson.D)
			if !ok {
				continue
			}
			for _, field := range spec {
				if isProjectFlag(field.Value) {
					continue
				}
				appendConstructedExprDocPaths(&paths, field.Key, field.Value)
			}
		case "$replaceWith":
			appendConstructedRootExprDocPaths(&paths, op.Value)
		case "$replaceRoot":
			spec, ok := op.Value.(bson.D)
			if !ok {
				continue
			}
			for _, field := range spec {
				if field.Key == "newRoot" {
					appendConstructedRootExprDocPaths(&paths, field.Value)
				}
			}
		}
	}
	return mergeConstructedDocPaths(paths)
}

func isProjectFlag(v any) bool {
	switch v := v.(type) {
	case bool:
		return true
	case int:
		return v == 0 || v == 1
	case int32:
		return v == 0 || v == 1
	case int64:
		return v == 0 || v == 1
	case float64:
		return v == 0 || v == 1
	default:
		return false
	}
}

func appendConstructedRootExprDocPaths(paths *[]string, expr any) {
	doc, ok := expr.(bson.D)
	if !ok || len(doc) == 0 || strings.HasPrefix(doc[0].Key, "$") {
		return
	}
	for _, field := range doc {
		appendConstructedExprDocPaths(paths, field.Key, field.Value)
	}
}

func appendConstructedExprDocPaths(paths *[]string, path string, expr any) {
	switch expr := expr.(type) {
	case bson.D:
		if len(expr) == 0 || strings.HasPrefix(expr[0].Key, "$") {
			return
		}
		*paths = append(*paths, path)
		for _, field := range expr {
			appendConstructedExprDocPaths(paths, path+"."+field.Key, field.Value)
		}
	case bson.A:
		for _, elem := range expr {
			appendConstructedExprDocPaths(paths, path+"[]", elem)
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

func withSeededColl(t failer, b *backends, coll string, docs []bson.Raw, run func()) {
	t.Helper()
	clearColl(t, b, coll)
	insertBoth(t, b, coll, docs)
	run()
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
