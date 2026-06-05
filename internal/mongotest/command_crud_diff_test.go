//go:build conformance

package mongotest

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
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
		compareFindAllByID(t, b, coll, byteExactSpec())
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
		compareFindAllByID(t, b, coll, byteExactSpec())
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

func TestDiffCreateCommandReplySurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := createCommandReplyPayloadsBySurface()
	for _, row := range createCommandReplySurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing create command reply payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runCreateCommandReplyPayload(t, b, row, payload)
				})
			}
		})
	}
}

func runCreateCommandReplyPayload(t *testing.T, b *backends, row surface.Guarantee, payload createCommandReplyPayload) {
	t.Helper()
	if !isCreateCommandReplySurface(row) {
		t.Fatalf("%s: incompatible create command reply row", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	coll := freshColl()
	defer dropColl(b, coll)
	setupCollState(t, b, coll, createCommandReplyCollState(t, payload))
	compareCreateCommandReply(t, b, payload.label, coll)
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

// compareCreateCommandReply compares create's contract-relevant reply: success/failure, command error
// code, and on success the full ok-only reply bytes.
func compareCreateCommandReply(t *testing.T, b *backends, label, coll string) {
	t.Helper()
	o, oc, ook := runCmd(t, b.oracle, bD(bE("create", coll)))
	m, mc, mok := runCmd(t, b.moncko, bD(bE("create", coll)))
	if ook != mok || oc != mc {
		t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", label, ook, oc, mok, mc)
		return
	}
	if !ook {
		return
	}
	if !bytes.Equal(o, m) {
		t.Errorf("%s reply differs: oracle=%s moncko=%s", label, o.String(), m.String())
	}
}

func TestDiffDropCommandReplySurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := dropCommandReplyPayloadsBySurface()
	for _, row := range dropCommandReplySurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing drop command reply payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runDropCommandReplyPayload(t, b, row, payload)
				})
			}
		})
	}
}

func runDropCommandReplyPayload(t *testing.T, b *backends, row surface.Guarantee, payload dropCommandReplyPayload) {
	t.Helper()
	if !isDropCommandReplySurface(row) {
		t.Fatalf("%s: incompatible drop command reply row", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	coll := freshColl()
	defer dropColl(b, coll)
	setupCollState(t, b, coll, dropCommandReplyCollState(t, payload))
	compareDropCommandReply(t, b, payload.label, coll)
	compareResults(t, runFind(t, b.oracle, coll, bson.D{}), runFind(t, b.moncko, coll, bson.D{}), byteExactSpec())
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

// compareDropCommandReply compares drop's contract-relevant reply fields: success/failure, command
// error code, and on success the ns and nIndexesWas fields with exact BSON type/value.
func compareDropCommandReply(t *testing.T, b *backends, label, coll string) {
	t.Helper()
	o, oc, ook := runCmd(t, b.oracle, bD(bE("drop", coll)))
	m, mc, mok := runCmd(t, b.moncko, bD(bE("drop", coll)))
	if ook != mok || oc != mc {
		t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", label, ook, oc, mok, mc)
		return
	}
	if !ook {
		return
	}
	on, mn := o.Lookup("ns"), m.Lookup("ns")
	if on.Type != mn.Type || !bytes.Equal(on.Value, mn.Value) {
		t.Errorf("%s ns differs: oracle=(type %d) moncko=(type %d)", label, on.Type, mn.Type)
	}
	oi, mi := o.Lookup("nIndexesWas"), m.Lookup("nIndexesWas")
	if oi.Type != mi.Type || !bytes.Equal(oi.Value, mi.Value) {
		t.Errorf("%s nIndexesWas differs: oracle=(type %d) moncko=(type %d)", label, oi.Type, mi.Type)
	}
}

func TestDiffLenientCommandOutcomeSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	payloads := lenientCommandOutcomePayloadsBySurface()
	for _, row := range lenientCommandOutcomeSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing lenient command outcome payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runLenientCommandOutcomePayload(t, b, row, payload)
				})
			}
		})
	}
}

func runLenientCommandOutcomePayload(t *testing.T, b *backends, row surface.Guarantee, payload lenientCommandOutcomePayload) {
	t.Helper()
	if !isLenientCommandOutcomeSurface(row) {
		t.Fatalf("%s: incompatible lenient command outcome row", describeSurface(row))
	}
	_, oc, ook := runCmd(t, b.oracle, payload.cmd)
	_, mc, mok := runCmd(t, b.moncko, payload.cmd)
	if !ook || !mok || oc != mc {
		t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", payload.label, ook, oc, mok, mc)
	}
}

func TestDiffRenameCommandReplySurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	byID := options.Find().SetSort(bson.D{{Key: "_id", Value: 1}})
	payloads := renameCommandReplyPayloadsBySurface()
	for _, row := range renameCommandReplySurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing rename command reply payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runRenameCommandReplyPayload(t, b, ctx, byID, row, payload)
				})
			}
		})
	}
}

func runRenameCommandReplyPayload(t *testing.T, b *backends, ctx context.Context, byID *options.FindOptionsBuilder, row surface.Guarantee, payload renameCommandReplyPayload) {
	t.Helper()
	if !isRenameCommandReplySurface(row) {
		t.Fatalf("%s: incompatible rename command reply row", describeSurface(row))
	}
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
	o, oc, ook := runAdminCommandReply(t, b.oracle, ctx, cmd)
	m, mc, mok := runAdminCommandReply(t, b.moncko, ctx, cmd)
	if ook != mok || oc != mc {
		t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", payload.label, ook, oc, mok, mc)
		return
	}
	if ook && !bytes.Equal(o, m) {
		t.Errorf("%s reply differs: oracle=%s moncko=%s", payload.label, o.String(), m.String())
	}
	compareResults(t, runFind(t, b.oracle, dst, bD(), byID), runFind(t, b.moncko, dst, bD(), byID), byteExactSpec())
	if !payload.state.sameNS {
		compareResults(t, runFind(t, b.oracle, src, bD(), byID), runFind(t, b.moncko, src, bD(), byID), byteExactSpec())
	}
}

func runAdminCommandReply(t failer, c *mongo.Client, ctx context.Context, cmd bson.D) (bson.Raw, int32, bool) {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("admin").RunCommand(ctx, cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nil, ce.Code, false
		}
		fatalOp(t, "admin command", err)
		return nil, 0, false
	}
	return res, 0, true
}

func TestDiffDropDatabaseOutcomeSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	payloads := dropDatabaseOutcomePayloadsBySurface()
	for _, row := range dropDatabaseOutcomeSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing dropDatabase outcome payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runDropDatabaseOutcomePayload(t, b, ctx, row, payload)
				})
			}
		})
	}
}

func runDropDatabaseOutcomePayload(t *testing.T, b *backends, ctx context.Context, row surface.Guarantee, payload dropDatabaseOutcomePayload) {
	t.Helper()
	if !isDropDatabaseOutcomeSurface(row) {
		t.Fatalf("%s: incompatible dropDatabase outcome row", describeSurface(row))
	}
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

func TestDiffListCollectionsReplySurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	ctx := context.Background()
	db := "lc_" + freshColl()
	defer dropDatabaseBoth(b, db)
	seedListCollectionsReplyDB(t, b, ctx, db)
	payloads := listCollectionsReplyPayloadsBySurface()
	for _, row := range listCollectionsReplySurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing listCollections reply payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runListCollectionsReplyPayload(t, b, ctx, db, row, payload)
				})
			}
		})
	}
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

func runListCollectionsReplyPayload(t *testing.T, b *backends, ctx context.Context, db string, row surface.Guarantee, payload listCollectionsReplyPayload) {
	t.Helper()
	if !isListCollectionsReplySurface(row) {
		t.Fatalf("%s: incompatible listCollections reply row", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	o, oc, ook := listCollectionNameSet(t, b.oracle, ctx, db, payload.cmd)
	m, mc, mok := listCollectionNameSet(t, b.moncko, ctx, db, payload.cmd)
	if ook != mok || oc != mc {
		t.Errorf("%s: oracle ok=%v code=%d, moncko ok=%v code=%d", payload.label, ook, oc, mok, mc)
		return
	}
	if !ook {
		return
	}
	if !slices.Equal(o, payload.wantNames) {
		t.Errorf("%s oracle collection names differ from fixture: got=%v want=%v", payload.label, o, payload.wantNames)
	}
	if !slices.Equal(m, payload.wantNames) {
		t.Errorf("%s moncko collection names differ from fixture: got=%v want=%v", payload.label, m, payload.wantNames)
	}
	if !slices.Equal(o, m) {
		t.Errorf("%s collection names differ: oracle=%v moncko=%v", payload.label, o, m)
	}
}

func listCollectionNameSet(t failer, c *mongo.Client, ctx context.Context, db string, cmd bson.D) ([]string, int32, bool) {
	t.Helper()
	guardOracle(t)
	res, err := c.Database(db).RunCommand(ctx, cmd).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return nil, ce.Code, false
		}
		fatalOp(t, "listCollections", err)
		return nil, 0, false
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
	return out, 0, true
}

func TestDiffListDatabasesOutcomeSurfaceGuarantees(t *testing.T) {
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
	absent := "ldz_" + freshColl()
	payloads := listDatabasesOutcomePayloadsBySurface()
	for _, row := range listDatabasesOutcomeSurfaceGuarantees() {
		row := row
		rowPayloads := payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing listDatabases outcome payload", describeSurface(row))
			}
			for _, payload := range rowPayloads {
				payload := payload
				t.Run(payload.label, func(t *testing.T) {
					runListDatabasesOutcomePayload(t, b, ctx, row, payload, dbs, absent)
				})
			}
		})
	}
}

func runListDatabasesOutcomePayload(t *testing.T, b *backends, ctx context.Context, row surface.Guarantee, payload listDatabasesOutcomePayload, dbs []string, absent string) {
	t.Helper()
	if !isListDatabasesOutcomeSurface(row) {
		t.Fatalf("%s: incompatible listDatabases outcome row", describeSurface(row))
	}
	if !evidenceCaseSet(row.Evidence.Cases)[payload.evidenceCase] {
		t.Fatalf("%s: payload case %q is not declared by %s", payload.label, payload.evidenceCase, describeSurface(row))
	}
	oracle := runListDatabasesOutcome(t, b.oracle, ctx, payload.nameOnly)
	moncko := runListDatabasesOutcome(t, b.moncko, ctx, payload.nameOnly)
	if oracle.outcome.ok != moncko.outcome.ok || oracle.outcome.code != moncko.outcome.code {
		t.Errorf("%s listDatabases: oracle ok=%v code=%d, moncko ok=%v code=%d", payload.label, oracle.outcome.ok, oracle.outcome.code, moncko.outcome.ok, moncko.outcome.code)
		return
	}
	if !oracle.outcome.ok {
		return
	}
	for _, db := range append([]string{"admin", "config", "local"}, dbs...) {
		if !slices.Contains(oracle.names, db) {
			t.Errorf("%s oracle listDatabases missing %q (got %v)", payload.label, db, oracle.names)
		}
		if !slices.Contains(moncko.names, db) {
			t.Errorf("%s moncko listDatabases missing %q (got %v)", payload.label, db, moncko.names)
		}
	}
	if slices.Contains(oracle.names, absent) || slices.Contains(moncko.names, absent) {
		t.Errorf("%s never-created db %q listed: oracle=%v moncko=%v", payload.label, absent, slices.Contains(oracle.names, absent), slices.Contains(moncko.names, absent))
	}
}

type listDatabasesOutcome struct {
	names   []string
	outcome commandOutcome
}

func runListDatabasesOutcome(t failer, c *mongo.Client, ctx context.Context, nameOnly bool) listDatabasesOutcome {
	t.Helper()
	guardOracle(t)
	res, err := c.Database("admin").RunCommand(ctx, bD(bE("listDatabases", 1), bE("nameOnly", nameOnly))).Raw()
	if err != nil {
		var ce mongo.CommandError
		if errors.As(err, &ce) {
			return listDatabasesOutcome{outcome: commandOutcome{code: ce.Code}}
		}
		fatalOp(t, "listDatabases", err)
		return listDatabasesOutcome{}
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
	return listDatabasesOutcome{names: out, outcome: commandOutcome{ok: true}}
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
// resulting collection match.
func seedUpdateCompareIn(t failer, b *backends, coll string, docs []bson.Raw, filter bson.D, u any, multi, upsert bool) {
	t.Helper()
	withSeededColl(t, b, coll, docs, func() {
		updates := bson.A{bD(bE("q", filter), bE("u", u), bE("multi", multi), bE("upsert", upsert))}
		compareUpdateOutcome(t, runUpdate(t, b.oracle, coll, updates), runUpdate(t, b.moncko, coll, updates))
		// Field-order-insensitive: an update's $set/upsert-constructed documents have a non-contractual field
		// order (testing.md §5); values and array order are still exact.
		compareMutationPostStateByID(t, "post-update", b, coll, docs, logicalSpec(constructedDocPathsFromUpdate(u)...))
	})
}
