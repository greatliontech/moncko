//go:build conformance

package mongotest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"pgregory.net/rapid"
)

type writeCommandReply struct {
	raw               bson.Raw
	cmdErr            int32
	writeErrIndexes   []int32
	writeErrCodes     []int32
	failed            bool
	hasWriteException bool
}

func runWriteCommand(t failer, c *mongo.Client, op string, cmd bson.D) writeCommandReply {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("d").RunCommand(context.Background(), cmd).Raw()
	if err == nil {
		return writeCommandReply{raw: res}
	}
	// A reply carrying per-statement writeErrors (ok:1) surfaces as a WriteException; counts remain part
	// of the raw reply projection. A command-level failure (ok:0) surfaces as a CommandError.
	var we mongo.WriteException
	if errors.As(err, &we) {
		indexes, codes := writeExceptionErrors(we)
		return writeCommandReply{raw: we.Raw, writeErrIndexes: indexes, writeErrCodes: codes, hasWriteException: true}
	}
	var ce mongo.CommandError
	if errors.As(err, &ce) {
		return writeCommandReply{failed: true, cmdErr: ce.Code}
	}
	fatalOp(t, op, err)
	return writeCommandReply{}
}

func compareCommandFailure(t failer, label string, oracleFailed bool, oracleCode int32, monckoFailed bool, monckoCode int32) bool {
	t.Helper()
	if oracleFailed != monckoFailed {
		t.Errorf("%s command success differs: oracle failed=%v(code=%d) moncko failed=%v(code=%d)", label, oracleFailed, oracleCode, monckoFailed, monckoCode)
		return true
	}
	if oracleFailed {
		if oracleCode != monckoCode {
			t.Errorf("%s command error code differs: oracle=%d moncko=%d", label, oracleCode, monckoCode)
		}
		return true
	}
	return false
}

func compareWriteErrors(t failer, label string, oracleIndexes, oracleCodes, monckoIndexes, monckoCodes []int32) {
	t.Helper()
	if !slices.Equal(oracleIndexes, monckoIndexes) || !slices.Equal(oracleCodes, monckoCodes) {
		t.Errorf("%s writeErrors differ: oracle indexes=%v codes=%v moncko indexes=%v codes=%v", label, oracleIndexes, oracleCodes, monckoIndexes, monckoCodes)
	}
}

// runInsert sends a raw insert command (so ordered batches and explicit-_id documents the driver
// helpers won't emit can be exercised) and projects the reply, distinguishing a command-level error
// (ok:0), per-statement write errors (ok:1 + writeErrors, e.g. duplicate-_id 11000), and success.
func runInsert(t failer, c *mongo.Client, coll string, docs []bson.Raw, ordered bool) insertOutcome {
	t.Helper()
	payload := make(bson.A, len(docs))
	for i, d := range docs {
		payload[i] = d
	}
	cmd := bD(bE("insert", coll), bE("documents", payload), bE("ordered", ordered))
	reply := runWriteCommand(t, c, "insert", cmd)
	if reply.failed {
		return insertOutcome{failed: true, cmdErr: reply.cmdErr}
	}
	out := insertOutcomeFromRaw(reply.raw)
	if reply.hasWriteException {
		out.errIndexes = reply.writeErrIndexes
		out.errCodes = reply.writeErrCodes
	}
	return out
}

func compareInsertOutcome(t failer, oracle, moncko insertOutcome) {
	t.Helper()
	if compareCommandFailure(t, "insert", oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr) {
		return
	}
	if oracle.n != moncko.n {
		t.Errorf("nInserted differs: oracle=%d moncko=%d", oracle.n, moncko.n)
	}
	compareWriteErrors(t, "insert", oracle.errIndexes, oracle.errCodes, moncko.errIndexes, moncko.errCodes)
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
			docs[i] = mustRawDoc(d)
		}
		ordered := rapid.Bool().Draw(t, "ordered")
		compareInsertOutcome(t, runInsert(t, b.oracle, coll, docs, ordered), runInsert(t, b.moncko, coll, docs, ordered))
		// The surviving stored documents must be byte-identical (passthrough docs; no top-level
		// Timestamp(0,0) is generated, so server replacement never perturbs the bytes).
		compareFindAllByID(t, b, coll, bsoncompare.ByteExact())
	})
}

// runDelete sends a raw delete command (so limit/filter shapes the driver helpers won't emit can be
// exercised) and projects the reply. A command-level error (ok:0) is surfaced by the driver; a reply
// with ok:1 may still carry per-statement writeErrors.
func runDelete(t failer, c *mongo.Client, coll string, deletes bson.A, ordered bool) deleteOutcome {
	t.Helper()
	cmd := bD(bE("delete", coll), bE("deletes", deletes), bE("ordered", ordered))
	reply := runWriteCommand(t, c, "delete", cmd)
	if reply.failed {
		return deleteOutcome{failed: true, cmdErr: reply.cmdErr}
	}
	out := deleteOutcomeFromRaw(reply.raw)
	if reply.hasWriteException {
		out.errIndexes = reply.writeErrIndexes
		out.errCodes = reply.writeErrCodes
	}
	return out
}

func compareDeleteOutcome(t failer, oracle, moncko deleteOutcome) {
	t.Helper()
	if compareCommandFailure(t, "delete", oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr) {
		return
	}
	if oracle.n != moncko.n {
		t.Errorf("nDeleted differs: oracle=%d moncko=%d", oracle.n, moncko.n)
	}
	compareWriteErrors(t, "delete", oracle.errIndexes, oracle.errCodes, moncko.errIndexes, moncko.errCodes)
}

// seedDeleteCompareIn runs a generated delete (one statement) against a reused, freshly-cleared
// collection on both backends and asserts the full outcome (command/write-error parity + deleted count,
// via compareDeleteOutcome) AND the surviving documents match. Reuses runDelete so the matcher surface
// ($nosuchop -> write-error) and the limit validation (limit != 0/1 -> command error) ride the delete path.
func seedDeleteCompareIn(t failer, b *backends, coll string, docs []bson.Raw, deletes bson.A) {
	t.Helper()
	withSeededColl(t, b, coll, docs, func() {
		compareDeleteOutcome(t, runDelete(t, b.oracle, coll, deletes, true), runDelete(t, b.moncko, coll, deletes, true))
		compareFindAllByID(t, b, coll, bsoncompare.ByteExact())
	})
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

// collState is one value of the target-state dimension the create and drop cases enumerate over: the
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

func runCreateCommandReplyPayload(t *testing.T, b *backends, row surface.Guarantee, payload createCommandReplyPayload) {
	t.Helper()
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	coll := freshColl()
	defer dropColl(b, coll)
	setupCollState(t, b, coll, createCommandReplyCollState(t, payload))
	// create's contract-relevant reply: success/failure + code parity, and on success the full ok-only reply
	// bytes (ByteExact). The collState setup is bespoke (create/insert), so the probe runs via runChecks.
	runChecks(t, b, []Check{cmdReplyProbe("d", bD(bE("create", coll)), bsoncompare.ByteExact())})
}

func createCommandReplyCollState(t *testing.T, payload createCommandReplyPayload) collState {
	t.Helper()
	switch payload.evidenceCase {
	case surface.EvidenceCaseAbsent:
		return collAbsent
	case surface.EvidenceCaseEmpty:
		return collEmpty
	case surface.EvidenceCaseWithDocs:
		return collWithDocs
	default:
		t.Fatalf("%s: unknown create command reply case %q", payload.label, payload.evidenceCase)
		return collAbsent
	}
}

func runDropCommandReplyPayload(t *testing.T, b *backends, row surface.Guarantee, payload dropCommandReplyPayload) {
	t.Helper()
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	coll := freshColl()
	defer dropColl(b, coll)
	setupCollState(t, b, coll, dropCommandReplyCollState(t, payload))
	// drop's declared CompareByteExact: success/failure + code parity, and on success the FULL reply by
	// ByteExact — conformance confirms {nIndexesWas, ns, ok} is byte-stable, so this strengthens the old
	// ns+nIndexesWas subset up to drop's declared contract — then the empty post-state read whole by _id.
	runChecks(t, b, []Check{
		cmdReplyProbe("d", bD(bE("drop", coll)), bsoncompare.ByteExact()),
		findProbe(coll, bD(), bD(), bsoncompare.ByteExact()),
	})
}

func dropCommandReplyCollState(t *testing.T, payload dropCommandReplyPayload) collState {
	t.Helper()
	switch payload.evidenceCase {
	case surface.EvidenceCaseAbsent:
		return collAbsent
	case surface.EvidenceCaseEmpty:
		return collEmpty
	case surface.EvidenceCaseWithDocs:
		return collWithDocs
	default:
		t.Fatalf("%s: unknown drop command reply case %q", payload.label, payload.evidenceCase)
		return collAbsent
	}
}

// runLenientCommandOutcomePayload drives the lenient command-outcome contract through the typed core: a
// lenientProbe on db "d" (the database runCmd targets) asserts both backends accept the db-level command
// (compareCmdBothOK). The fixture is database-level (hello/isMaster), so the seeded collection is unused —
// runSeq's freshColl is a throwaway whose clear is a no-op.
func runLenientCommandOutcomePayload(t *testing.T, b *backends, payload lenientCommandOutcomePayload) {
	t.Helper()
	runSeq(t, b, freshColl(), nil, []Check{lenientProbe("d", payload.cmd)})
}

func runRenameCommandReplyPayload(t *testing.T, b *backends, payload renameCommandReplyPayload) {
	t.Helper()
	src := freshColl()
	dst := src
	if !payload.state.sameNS {
		dst = freshColl()
	}
	defer dropColl(b, src)
	if !payload.state.sameNS {
		defer dropColl(b, dst)
	}
	if payload.state.srcExists {
		insertBoth(t, b, src, []bson.Raw{vdoc(1, value.Int32(1))})
	}
	if payload.state.dstExists && !payload.state.sameNS {
		insertBoth(t, b, dst, []bson.Raw{vdoc(9, value.Int32(9))})
	}
	cmd := bD(bE("renameCollection", "d."+src), bE("to", "d."+dst), bE("dropTarget", payload.state.dropTarget))
	// rename's contract-relevant reply (ByteExact on success), then the post-state of dst — and src, when it
	// is a distinct namespace — read whole by _id (findProbe's total sort, I6). The setup is asymmetric per
	// the state matrix, so the mutation+post-state Seq runs via runChecks over the established fixture.
	steps := []Check{
		cmdReplyProbe("admin", cmd, bsoncompare.ByteExact()),
		findProbe(dst, bD(), bD(), bsoncompare.ByteExact()),
	}
	if !payload.state.sameNS {
		steps = append(steps, findProbe(src, bD(), bD(), bsoncompare.ByteExact()))
	}
	runChecks(t, b, steps)
}

func runDropDatabaseOutcomePayload(t *testing.T, b *backends, ctx context.Context, row surface.Guarantee, payload dropDatabaseOutcomePayload) {
	t.Helper()
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	seededCollections, drops := dropDatabaseOutcomeCase(t, payload)
	db := "ddb_" + freshColl()
	defer dropDatabaseBoth(b, db)
	seedDropDatabaseOutcomeDB(t, b, ctx, db, seededCollections...)
	for i := 0; i < drops; i++ {
		compareDropDatabaseOutcome(t, b, ctx, payload.label, db)
		compareDropDatabaseSeededCollectionsEmpty(t, b, ctx, payload.label, db, seededCollections...)
	}
}

func dropDatabaseOutcomeCase(t *testing.T, payload dropDatabaseOutcomePayload) ([]string, int) {
	t.Helper()
	switch payload.evidenceCase {
	case surface.EvidenceCaseDropDatabaseSingleCollection:
		return []string{"c"}, 1
	case surface.EvidenceCaseDropDatabaseMultipleCollections:
		return []string{"a", "b", "c"}, 1
	case surface.EvidenceCaseDropDatabaseAbsent:
		return nil, 1
	case surface.EvidenceCaseDropDatabaseRedrop:
		return []string{"c"}, 2
	default:
		t.Fatalf("%s: unknown dropDatabase outcome case %q", payload.label, payload.evidenceCase)
		return nil, 0
	}
}

func seedDropDatabaseOutcomeDB(t *testing.T, b *backends, ctx context.Context, db string, colls ...string) {
	t.Helper()
	for _, c := range colls {
		if _, err := b.oracle.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("oracle seed %s.%s: %v", db, c, err)
		}
		if _, err := b.moncko.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("moncko seed %s.%s: %v", db, c, err)
		}
	}
}

func compareDropDatabaseOutcome(t *testing.T, b *backends, ctx context.Context, label, db string) {
	t.Helper()
	o := runDatabaseCommandOutcome(t, b.oracle, ctx, db, bD(bE("dropDatabase", 1)))
	m := runDatabaseCommandOutcome(t, b.moncko, ctx, db, bD(bE("dropDatabase", 1)))
	if o.ok != m.ok || o.code != m.code {
		t.Errorf("%s dropDatabase %s: oracle ok=%v code=%d, moncko ok=%v code=%d", label, db, o.ok, o.code, m.ok, m.code)
	}
}

func compareDropDatabaseSeededCollectionsEmpty(t *testing.T, b *backends, ctx context.Context, label, db string, colls ...string) {
	t.Helper()
	for _, coll := range colls {
		if o, m := countDatabaseCollectionDocs(t, b.oracle, ctx, db, coll), countDatabaseCollectionDocs(t, b.moncko, ctx, db, coll); o != m || o != 0 {
			t.Errorf("%s after dropDatabase %s, %s docs remain: oracle=%d moncko=%d", label, db, coll, o, m)
		}
	}
}

type commandOutcome struct {
	ok   bool
	code int32
}

func runDatabaseCommandOutcome(t failer, c *mongo.Client, ctx context.Context, db string, cmd bson.D) commandOutcome {
	t.Helper()
	guardOracle(t)
	if err := c.Database(db).RunCommand(ctx, cmd).Err(); err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return commandOutcome{code: ce.Code}
		}
		fatalOp(t, "database command", err)
		return commandOutcome{}
	}
	return commandOutcome{ok: true}
}

func countDatabaseCollectionDocs(t failer, c *mongo.Client, ctx context.Context, db, coll string) int {
	t.Helper()
	guardOracle(t)
	cur, err := c.Database(db).Collection(coll).Find(ctx, bson.D{})
	if err != nil {
		fatalOp(t, "find", err)
		return 0
	}
	var out []bson.Raw
	if err := cur.All(ctx, &out); err != nil {
		fatalOp(t, "cursor", err)
		return 0
	}
	return len(out)
}

func seedListCollectionsReplyDB(t *testing.T, b *backends, ctx context.Context, db string) {
	t.Helper()
	for _, c := range []string{"alpha", "beta", "gamma"} {
		if _, err := b.oracle.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("oracle seed %s: %v", c, err)
		}
		if _, err := b.moncko.Database(db).Collection(c).InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
			t.Fatalf("moncko seed %s: %v", c, err)
		}
	}
}

// --- name-set commands: listCollections / listDatabases (differential-core.md §6 class iv) ---
//
// listCollections and listDatabases reply with documents whose only CONTRACTUAL projection is the set of
// names — the full per-entry docs (listCollections type/options/info/idIndex, listDatabases sizeOnDisk)
// legitimately differ between backends. So the advance projects the name set into a nameSetOutcome and a
// CLOSED relation compares the projection (I1): nameSetEquals for listCollections (each backend returns
// exactly the fixture set), nameSetContains for listDatabases (each backend's set contains the required dbs
// and excludes the never-created one — the unmodeled system dbs vary, so it is membership, not equality).
type nameSetOutcome struct {
	names []string
	code  int32
	ok    bool
}

// nameSetEquals is the listCollections relation: success/failure + code parity, then on success BOTH backends
// return exactly the fixture's expected (sorted) name set. Each backend matching the fixture also pins
// cross-backend agreement (the oracle is correct), so no separate oracle==moncko check is needed.
func nameSetEquals(want []string) func(t failer, oracle, moncko nameSetOutcome) {
	return func(t failer, oracle, moncko nameSetOutcome) {
		if compareCommandFailure(t, "listCollections", !oracle.ok, oracle.code, !moncko.ok, moncko.code) {
			return
		}
		if !slices.Equal(oracle.names, want) {
			t.Errorf("oracle collection names = %v, want %v", oracle.names, want)
		}
		if !slices.Equal(moncko.names, want) {
			t.Errorf("moncko collection names = %v, want %v", moncko.names, want)
		}
	}
}

// nameSetContains is the listDatabases relation: success/failure + code parity, then on success BOTH backends'
// name set contains every required db and excludes the never-created one.
func nameSetContains(must []string, absent string) func(t failer, oracle, moncko nameSetOutcome) {
	return func(t failer, oracle, moncko nameSetOutcome) {
		if compareCommandFailure(t, "listDatabases", !oracle.ok, oracle.code, !moncko.ok, moncko.code) {
			return
		}
		for _, s := range []struct {
			label string
			out   nameSetOutcome
		}{{"oracle", oracle}, {"moncko", moncko}} {
			for _, m := range must {
				if !slices.Contains(s.out.names, m) {
					t.Errorf("%s listDatabases missing %q (got %v)", s.label, m, s.out.names)
				}
			}
			if slices.Contains(s.out.names, absent) {
				t.Errorf("%s listDatabases lists never-created db %q (got %v)", s.label, absent, s.out.names)
			}
		}
	}
}

// listCollectionsProbe runs listCollections on db and asserts both backends return exactly want (nameSetEquals).
func listCollectionsProbe(db string, cmd bson.D, want []string) Check {
	return move[nameSetOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) nameSetOutcome {
			return listCollectionNameSet(t, c, db, cmd)
		},
		cmp: nameSetEquals(want),
	}
}

// listDatabasesProbe runs listDatabases on admin and asserts both backends contain must and exclude absent
// (nameSetContains).
func listDatabasesProbe(nameOnly bool, must []string, absent string) Check {
	return move[nameSetOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) nameSetOutcome {
			return listDatabasesNameSet(t, c, nameOnly)
		},
		cmp: nameSetContains(must, absent),
	}
}

func runListCollectionsReplyPayload(t *testing.T, b *backends, db string, row surface.Guarantee, payload listCollectionsReplyPayload) {
	t.Helper()
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	runChecks(t, b, []Check{listCollectionsProbe(db, payload.cmd, payload.wantNames)})
}

func listCollectionNameSet(t failer, c *mongo.Client, db string, cmd bson.D) nameSetOutcome {
	t.Helper()
	guardOracle(t)
	res, err := c.Database(db).RunCommand(context.Background(), cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nameSetOutcome{code: ce.Code}
		}
		fatalOp(t, "listCollections", err)
		return nameSetOutcome{}
	}
	cur, ok := res.Lookup("cursor").DocumentOK()
	if !ok {
		t.Fatalf("listCollections: missing cursor document in %s", res.String())
	}
	fb, ok := bson.Raw(cur).Lookup("firstBatch").ArrayOK()
	if !ok {
		t.Fatalf("listCollections: missing firstBatch array in %s", res.String())
	}
	elems, err := bson.Raw(fb).Elements()
	if err != nil {
		t.Fatalf("listCollections firstBatch: %v", err)
	}
	out := make([]string, 0, len(elems))
	for _, e := range elems {
		ed, ok := e.Value().DocumentOK()
		if !ok {
			t.Fatalf("listCollections: non-document batch element %s", e.Value().String())
		}
		n, ok := bson.Raw(ed).Lookup("name").StringValueOK()
		if !ok {
			t.Fatalf("listCollections: batch element missing name %s", bson.Raw(ed).String())
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return nameSetOutcome{names: out, ok: true}
}

func runListDatabasesOutcomePayload(t *testing.T, b *backends, row surface.Guarantee, payload listDatabasesOutcomePayload, dbs []string, absent string) {
	t.Helper()
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	must := append([]string{"admin", "config", "local"}, dbs...)
	runChecks(t, b, []Check{listDatabasesProbe(payload.nameOnly, must, absent)})
}

func listDatabasesNameSet(t failer, c *mongo.Client, nameOnly bool) nameSetOutcome {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("admin").RunCommand(context.Background(), bD(bE("listDatabases", 1), bE("nameOnly", nameOnly))).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nameSetOutcome{code: ce.Code}
		}
		fatalOp(t, "listDatabases", err)
		return nameSetOutcome{}
	}
	arr, ok := res.Lookup("databases").ArrayOK()
	if !ok {
		t.Fatalf("listDatabases: missing databases array in %s", res.String())
	}
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		t.Fatalf("listDatabases databases: %v", err)
	}
	out := make([]string, 0, len(elems))
	for _, e := range elems {
		ed, ok := e.Value().DocumentOK()
		if !ok {
			t.Fatalf("listDatabases: non-document database element %s", e.Value().String())
		}
		n, ok := bson.Raw(ed).Lookup("name").StringValueOK()
		if !ok {
			t.Fatalf("listDatabases: database element missing name %s", bson.Raw(ed).String())
		}
		out = append(out, n)
	}
	return nameSetOutcome{names: out, ok: true}
}

// runUpdate sends a raw update command and projects the reply, distinguishing a command-level error
// (ok:0), per-statement write errors (ok:1 + writeErrors), and success — paralleling runDelete.
func runUpdate(t failer, c *mongo.Client, coll string, updates bson.A) updateOutcome {
	t.Helper()
	reply := runWriteCommand(t, c, "update", bD(bE("update", coll), bE("updates", updates)))
	if reply.failed {
		return updateOutcome{failed: true, cmdErr: reply.cmdErr}
	}
	out := updateOutcomeFromRaw(reply.raw)
	if reply.hasWriteException {
		out.errIndexes = reply.writeErrIndexes
		out.errCodes = reply.writeErrCodes
	}
	return out
}

func compareUpdateOutcome(t failer, oracle, moncko updateOutcome) {
	t.Helper()
	if compareCommandFailure(t, "update", oracle.failed, oracle.cmdErr, moncko.failed, moncko.cmdErr) {
		return
	}
	if oracle.n != moncko.n || oracle.nMod != moncko.nMod || oracle.upserted != moncko.upserted {
		t.Errorf("update result differs: oracle(n=%d,nMod=%d,ups=%v) moncko(n=%d,nMod=%d,ups=%v)",
			oracle.n, oracle.nMod, oracle.upserted, moncko.n, moncko.nMod, moncko.upserted)
	}
	compareWriteErrors(t, "update", oracle.errIndexes, oracle.errCodes, moncko.errIndexes, moncko.errCodes)
}

// seedUpdateCompareIn runs one generated update against a reused, freshly-cleared collection on both
// backends and asserts the full outcome (command/write-error parity, n/nModified/upserted) AND the
// resulting collection match — a class-v (mutation + post-state) Seq over the typed core (updateProbe then
// postStateProbe).
func seedUpdateCompareIn(t failer, b *backends, coll string, docs []bson.Raw, filter bson.D, u any, multi, upsert bool) {
	t.Helper()
	updates := bson.A{bD(bE("q", filter), bE("u", u), bE("multi", multi), bE("upsert", upsert))}
	// The post-state is field-order-insensitive: an update's $set/upsert-constructed documents have a non-
	// contractual field order (testing.md §5); values and array order are still exact.
	runSeq(t, b, coll, docs, []Check{
		updateProbe(coll, updates),
		postStateProbe(coll, "post-update", docs, bsoncompare.Logical(constructedDocPathsFromUpdate(u)...)),
	})
}
