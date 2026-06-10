//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"pgregory.net/rapid"
)

// The typed differential core (docs/design/differential-core.md §4) — the concrete realization of
// testing.md §4 (the differential primitive) over the proven Check/move/runSeq shape. Chunk 1.2: the core
// + the findResult probe builders; no family is migrated onto it yet (chunk 2 lands the region layer).

// seqState carries ONE backend's handles across a sequence (a cursor id; grows as carried-state families
// land in chunk 5). runSeq threads TWO — oracle's and moncko's — and never crosses them: invariant I5 is
// structural (two values, by construction).
type seqState struct {
	cursorID int64
}

// move[O] is the universal differential step (§4.1): advance EACH backend from THAT backend's state to an
// outcome O, then compare the two outcomes by cmp. A symmetric Probe is the move whose advance ignores st
// (identical command on both backends — I2); a carried Step (a cursor getMore) is the move whose advance
// reads st. The fields are unexported, so a trial builds a move only via the typed builders below: cmp
// comes from a CLOSED bsoncompare.Spec (no ad-hoc comparison — I1) and O ties the run's output to the
// compare's input (a findResult cannot be compared as a cmdReply — I4).
type move[O any] struct {
	advance func(t failer, c *mongo.Client, st *seqState) O
	cmp     func(t failer, oracle, moncko O)
}

// Check is the erased move, so one sequence holds steps of differing outcome type O.
type Check interface {
	check(t failer, b *backends, oracle, moncko *seqState)
}

func (m move[O]) check(t failer, b *backends, os, ms *seqState) {
	t.Helper()
	guardOracle(t) // I3: a verdict is asserted only when the oracle is up (the oracle-down latch is a process-wide global — §5 I3)
	m.cmp(t, m.advance(t, b.oracle, os), m.advance(t, b.moncko, ms))
}

// Trial describes ONE property-test iteration as data: what to seed into coll, then the ordered steps to
// check. Because it is one closure over a single *rapid.T, the corpus draw and the step draws SHARE the
// draw (coupling is free); an empty []Check is a Skip.
type Trial func(t *rapid.T, coll string) (corpus []bson.Raw, steps []Check)

// runTrial runs a Trial: draw its corpus + steps, then seed and run them via runSeq.
func runTrial(t *rapid.T, b *backends, coll string, trial Trial) {
	t.Helper()
	corpus, steps := trial(t, coll)
	runSeq(t, b, coll, corpus, steps)
}

// runSeq is the single driver for both the symmetric (Trial) and carried-state (Seq) cases: clear the
// reused collection, seed the corpus on both backends, then thread two per-backend states through the
// steps. A non-stateful Trial is the case where every step's advance ignores state. It takes a failer (not
// *rapid.T) so a deterministic one-shot check (no property generator — e.g. the $rand not-folded test) can
// reuse it with a plain *testing.T; runTrial supplies the *rapid.T for the property-generated case.
func runSeq(t failer, b *backends, coll string, corpus []bson.Raw, steps []Check) {
	t.Helper()
	clearColl(t, b, coll)
	if len(corpus) > 0 {
		insertBoth(t, b, coll, corpus)
	}
	runChecks(t, b, steps)
}

// runChecks threads two per-backend states (I5) through the steps over an ALREADY-established fixture — the
// seedless core of runSeq. A family whose fixture is ASYMMETRIC (the fail-loud geo/text runners create an
// index on the oracle only, which insertBoth's symmetric seed cannot express) sets it up itself, then runs
// its Probes here; runSeq is the common case that seeds a symmetric corpus first.
func runChecks(t failer, b *backends, steps []Check) {
	t.Helper()
	var oracle, moncko seqState
	for _, s := range steps {
		s.check(t, b, &oracle, &moncko)
	}
}

// --- findResult relations + probe builders (I4: the builder ties the run's findResult to a findResult relation) ---

// findCmp builds the move cmp for a findResult relation from a CLOSED bsoncompare.Spec. The trust-critical
// projection (failed-parity → error-code → the spec's document relation) IS compareResults — reused, not
// rewritten; findCmp only supplies the closed §5 relation.
func findCmp(spec bsoncompare.Spec) func(t failer, oracle, moncko findResult) {
	return func(t failer, oracle, moncko findResult) { compareResults(t, oracle, moncko, spec) }
}

// aggCmdProbe is a symmetric Probe over a full aggregate COMMAND, so the caller can attach extra command
// fields (e.g. a hint), compared by spec. The caller's pipeline must impose a total sort (a leading/trailing
// $sort that includes _id) for an ordered spec — projectPipeline does (I6).
func aggCmdProbe(cmd bson.D, spec bsoncompare.Spec) Check {
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     findCmp(spec),
	}
}

// aggProbe is a symmetric Probe over the standard aggregate command (aggregate+pipeline+cursor) for coll —
// the no-extra-fields case of aggCmdProbe.
func aggProbe(coll string, pipeline bson.A, spec bsoncompare.Spec) Check {
	return aggCmdProbe(bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD())), spec)
}

// findProbeOnDB is a symmetric Probe over a find on db.coll with a TOTAL sort (the caller's sort + the _id:1
// tiebreak — I6) and compares the result documents by spec. findProbe is the db "d" case; the dropDatabase
// post-state reads a non-"d" database back.
func findProbeOnDB(db, coll string, filter, sort bson.D, spec bsoncompare.Spec) Check {
	o := options.Find().SetSort(withIDTiebreak(sort))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFindOnDB(t, c, db, coll, filter, o) },
		cmp:     findCmp(spec),
	}
}

// findProbe is a symmetric Probe over a find on the test database "d" (the db "d" case of findProbeOnDB).
func findProbe(coll string, filter, sort bson.D, spec bsoncompare.Spec) Check {
	return findProbeOnDB("d", coll, filter, sort, spec)
}

// findHintProbe is findProbe with an index hint attached (a find OPTION, unlike update/delete where the hint
// is a statement field). A hint that resolves to no index is a command error; a valid hint never changes which
// documents match — so the spec comparison is the same as an un-hinted find.
func findHintProbe(coll string, filter, sort bson.D, hint any, spec bsoncompare.Spec) Check {
	o := options.Find().SetSort(withIDTiebreak(sort)).SetHint(hint)
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFind(t, c, coll, filter, o) },
		cmp:     findCmp(spec),
	}
}

// findProjProbe is findProbe with a projection attached (a find with both a projection and a total sort —
// the _id:1 tiebreak, I6). A projection reshapes each result document but never changes which documents
// match, so the spec comparison is the same as an un-projected find.
func findProjProbe(coll string, filter, projection, sort bson.D, spec bsoncompare.Spec) Check {
	o := options.Find().SetProjection(projection).SetSort(withIDTiebreak(sort))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFind(t, c, coll, filter, o) },
		cmp:     findCmp(spec),
	}
}

// withIDTiebreak appends a trailing {_id:1} to a sort unless _id is already a sort key (I6).
func withIDTiebreak(sort bson.D) bson.D {
	for _, e := range sort {
		if e.Key == "_id" {
			return sort
		}
	}
	return append(append(bson.D{}, sort...), bE("_id", 1))
}

// projectPipeline is [$sort{_id:1}, $project{spec}] — the leading total-sort tiebreak (I6) makes the
// ordered document comparison valid (mongod does not guarantee order without a sort).
func projectPipeline(projection bson.D) bson.A {
	return bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$project", projection))}
}

// projectTrial is the lowering of every independent single-probe region family: seed n corpus docs
// (genDoc), then one aggregate [$sort, $project] (genSpec) compared by spec. It reproduces TestDiffRegions'
// per-run body — chunk 2 migrates the region families onto it and the suite stays green (the byte-for-byte
// proof).
func projectTrial(ndocs int, emptyOK bool, genDoc func(*rapid.T, int) bson.Raw, genSpec func(*rapid.T) bson.D, spec bsoncompare.Spec) Trial {
	return func(t *rapid.T, coll string) ([]bson.Raw, []Check) {
		lo := 1
		if emptyOK {
			lo = 0
		}
		n := rapid.IntRange(lo, ndocs).Draw(t, "ndocs")
		corpus := make([]bson.Raw, n)
		for i := range corpus {
			corpus[i] = genDoc(t, i)
		}
		return corpus, []Check{aggProbe(coll, projectPipeline(genSpec(t)), spec)}
	}
}

// projectErrorTrial is the per-outcome ERROR region's lowering (docs/design/surface.md §3.1): seed n corpus
// docs whose operand is of a kind the atom rejects (genDoc), then one aggregate [$sort, $project] (genSpec)
// that both backends must REJECT with the same eval-time error code (aggBothFailProbe). The error twin of
// projectTrial — no compare spec (an error region asserts failure parity, not a document compare), and no
// emptyOK: an error region needs ≥1 document to error on, so an empty corpus is never valid (it would make the
// $project trivially succeed and the run vacuous). Always seeds ≥1, by construction.
func projectErrorTrial(ndocs int, genDoc func(*rapid.T, int) bson.Raw, genSpec func(*rapid.T) bson.D) Trial {
	return func(t *rapid.T, coll string) ([]bson.Raw, []Check) {
		n := rapid.IntRange(1, ndocs).Draw(t, "ndocs")
		corpus := make([]bson.Raw, n)
		for i := range corpus {
			corpus[i] = genDoc(t, i)
		}
		return corpus, []Check{aggBothFailProbe(coll, projectPipeline(genSpec(t)))}
	}
}

// parseError is the findResult relation for a parse-error differential: it composes the trust-critical
// cross-backend relation (compareResults/ByteExact — failed-parity + code agreement; a parse failure carries
// no result docs) with the per-backend ground truth that BOTH backends REJECT the pipeline with the specific
// expected error code. The compareResults arm catches a cross-backend disagreement; the per-backend arm
// catches the cases parity alone cannot — both backends succeeding (parity holds, but a parse error was
// required) or both agreeing on the WRONG code. expected is fixture data, so the relation stays closed (I1).
func parseError(expected int32) func(t failer, oracle, moncko findResult) {
	return func(t failer, oracle, moncko findResult) {
		compareResults(t, oracle, moncko, bsoncompare.ByteExact())
		for _, s := range []struct {
			label string
			got   findResult
		}{{"oracle", oracle}, {"moncko", moncko}} {
			if !s.got.failed {
				t.Errorf("%s: expected parse error %d, got success", s.label, expected)
			} else if s.got.code != expected {
				t.Errorf("%s: parse error code=%d, want %d", s.label, s.got.code, expected)
			}
		}
	}
}

// aggParseErrorProbe runs an aggregate pipeline on both backends and asserts both reject it with the expected
// parse-error code (parseError).
func aggParseErrorProbe(coll string, pipeline bson.A, expected int32) Check {
	cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     parseError(expected),
	}
}

// bothFailCtx is the findResult relation for an eval-error region (docs/design/surface.md §3.1): both backends
// must REJECT, and with the SAME error code — the data-dependent twin of parseError, pinning NO fixed code (the
// eval error code depends on the operand the atom rejects). The per-backend "must fail" arm rules out both
// backends silently succeeding (which cross-backend parity alone would pass — both returning the same docs);
// compareResults supplies the failed-parity + code agreement. ctx labels the input that should have errored.
func bothFailCtx(ctx string) func(t failer, oracle, moncko findResult) {
	return func(t failer, oracle, moncko findResult) {
		if !oracle.failed || !moncko.failed {
			t.Fatalf("expected both backends to reject%s: oracle failed=%v(code=%d) moncko failed=%v(code=%d)",
				ctx, oracle.failed, oracle.code, moncko.failed, moncko.code)
			return
		}
		compareResults(t, oracle, moncko, bsoncompare.ByteExact())
	}
}

// bothFail is the context-free eval-error relation — the aggBothFailProbe / region error-run case, where the
// pipeline under test is evident from the run.
func bothFail(t failer, oracle, moncko findResult) { bothFailCtx("")(t, oracle, moncko) }

// aggBothFailProbe runs an aggregate pipeline on both backends and asserts both reject it with the same
// data-dependent error code (bothFail) — the per-outcome error region's run in TestDiffRegions.
func aggBothFailProbe(coll string, pipeline bson.A) Check {
	cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     bothFail,
	}
}

// findParseErrorProbe runs a find on both backends and asserts both reject it with the expected parse-error code
// (parseError) — the find-based twin of aggParseErrorProbe.
func findParseErrorProbe(coll string, filter bson.D, expected int32) Check {
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFind(t, c, coll, filter) },
		cmp:     parseError(expected),
	}
}

// --- propertyCheck: the one non-equality relation (differential-core.md §4.2; testing.md §5 `property`) ---

// propertyCheck builds a move cmp that applies pred to EACH backend's outcome independently. For a
// non-deterministic operator under test ($rand/$sample) the two backends draw their own values and do NOT
// match each other, so a cross-backend equality (findCmp) is meaningless; instead each backend must
// independently satisfy a named property. It is the single sanctioned predicate-bearing relation — NOT an
// ad-hoc-comparator hatch (I1): it compares the two outcomes to NEITHER, only asserting a per-backend
// property, so it cannot weaken an equality compare into a sloppy one. The soundness that earns it — pred MUST
// run on BOTH backends, else a moncko-only violation slips through — is pinned by
// TestSeqPropertyCheckAssertsBothBackends.
func propertyCheck[O any](pred func(t failer, label string, out O)) func(t failer, oracle, moncko O) {
	return func(t failer, oracle, moncko O) {
		pred(t, "oracle", oracle)
		pred(t, "moncko", moncko)
	}
}

// propertyProbe is a symmetric Probe (I2) whose relation is a per-backend property, not a cross-backend
// compare: run the aggregate on both backends, assert pred on each. The caller's pipeline imposes any order
// it needs (a property over a result sequence — e.g. "≥2 distinct values" — is order-insensitive, so unlike
// an ordered equality compare it requires no total sort).
func propertyProbe(coll string, pipeline bson.A, pred func(t failer, label string, out findResult)) Check {
	cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     propertyCheck(pred),
	}
}

// propertyCmdProbe is propertyProbe over a full aggregate COMMAND (so a caller can reuse a prebuilt cmd): run
// the aggregate on both backends, assert pred on each (propertyCheck). The regression tests that assert each
// backend's output equals a fixed expected value use this — the per-backend equality subsumes the cross-backend
// compare (if both equal the same expected value, they equal each other).
func propertyCmdProbe(cmd bson.D, pred func(t failer, label string, out findResult)) Check {
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     propertyCheck(pred),
	}
}

// aggCmdCheckedProbe runs cmd on both backends, compares cross-backend by spec AND asserts pred on each backend
// — for a test that wants both the differential equality and a per-backend regression property the equality
// does not subsume (e.g. "no field b.x survived"). The cmp composes the closed findCmp(spec) with the
// sanctioned per-backend propertyCheck, both over the single advance output.
func aggCmdCheckedProbe(cmd bson.D, spec bsoncompare.Spec, pred func(t failer, label string, out findResult)) Check {
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp: func(t failer, oracle, moncko findResult) {
			compareResults(t, oracle, moncko, spec)
			pred(t, "oracle", oracle)
			pred(t, "moncko", moncko)
		},
	}
}

// updateCheckedProbe runs an update on both backends, compares the write outcome cross-backend
// (compareUpdateOutcome) AND asserts pred on each backend — the updateOutcome twin of aggCmdCheckedProbe,
// for an update whose per-backend outcome must also satisfy a regression property the cross-backend
// compare does not subsume (e.g. "the write error is exactly index 0 / code C").
func updateCheckedProbe(coll string, updates bson.A, pred func(t failer, label string, out updateOutcome)) Check {
	return move[updateOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) updateOutcome { return runUpdate(t, c, coll, updates) },
		cmp: func(t failer, oracle, moncko updateOutcome) {
			compareUpdateOutcome(t, oracle, moncko)
			pred(t, "oracle", oracle)
			pred(t, "moncko", moncko)
		},
	}
}

// findCheckedProbe runs a find (total sort via the _id:1 tiebreak, I6) on both backends, compares the
// result cross-backend by spec AND asserts pred on each backend — the find twin of aggCmdCheckedProbe.
func findCheckedProbe(coll string, filter, sort bson.D, spec bsoncompare.Spec, pred func(t failer, label string, out findResult)) Check {
	o := options.Find().SetSort(withIDTiebreak(sort))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFind(t, c, coll, filter, o) },
		cmp: func(t failer, oracle, moncko findResult) {
			compareResults(t, oracle, moncko, spec)
			pred(t, "oracle", oracle)
			pred(t, "moncko", moncko)
		},
	}
}

// --- mutation + post-state probes (differential-core.md §6 class v) ---
//
// A class-v family is a Seq of two Probes over one seeded corpus: a mutation Probe (run the write, compare
// the write outcome) followed by a post-state Probe (read the collection back, compare the resulting state).
// The two probes have DIFFERENT outcome types — updateProbe/famProbe carry a write outcome, postStateProbe a
// findResult — so I4's run↔compare linkage holds ACROSS outcome types in one []Check: a mismatched O is a
// compile error. The mutation mutates the shared server-side collection on both backends in lockstep (a
// symmetric Probe, I2), and runSeq's step order guarantees the readback observes the post-mutation state.

// insertProbe runs one insert command on both backends and compares the insert outcome (inserted count +
// per-statement write errors) — a move over insertOutcome.
func insertProbe(coll string, docs []bson.Raw, ordered bool) Check {
	return move[insertOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) insertOutcome {
			return runInsert(t, c, coll, docs, ordered)
		},
		cmp: compareInsertOutcome,
	}
}

// updateProbe runs one update command on both backends and compares the write outcome (n / nModified /
// upserted / write-errors) — a move over updateOutcome, not findResult.
func updateProbe(coll string, updates bson.A) Check {
	return move[updateOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) updateOutcome { return runUpdate(t, c, coll, updates) },
		cmp:     compareUpdateOutcome,
	}
}

// deleteProbe runs one delete command on both backends and compares the write outcome (deleted count +
// write-errors) — a move over deleteOutcome.
func deleteProbe(coll string, deletes bson.A, ordered bool) Check {
	return move[deleteOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) deleteOutcome {
			return runDelete(t, c, coll, deletes, ordered)
		},
		cmp: compareDeleteOutcome,
	}
}

// famProbe runs one findAndModify on both backends and compares the famOutcome (reply + the pre/post-image).
func famProbe(coll string, cmd bson.D) Check {
	return move[famOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) famOutcome { return runFindAndModify(t, c, cmd) },
		cmp:     compareFAM,
	}
}

// postStateProbe reads the whole collection back by _id on both backends and compares the post-mutation state
// with the mutation+post-state relation (compareMutationPostState: an untouched doc must be byte-exact to its
// original, a touched doc is compared by spec). It captures the seeded originals; it is the shared second arm
// of every class-v Seq. runFindAllByID sorts by _id, so the ordered compare is total (I6).
func postStateProbe(coll, label string, originals []bson.Raw, spec bsoncompare.Spec) Check {
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runFindAllByID(t, c, coll) },
		cmp: func(t failer, oracle, moncko findResult) {
			compareMutationPostState(t, label, oracle, moncko, originals, spec)
		},
	}
}

// --- command-outcome relations + probe builders (differential-core.md §4.2; §6 class iv) ---
//
// A command runner's outcome is the (reply, code, ok) envelope of a single RunCommand — the doc-bearing
// findResult arm cannot express it (the contract spans the OK bit + the command-error code, not just a
// document sequence). A command Probe runs one command on both backends and compares the two cmdOutcomes by
// a CLOSED named relation, exactly as updateProbe/famProbe bake their write-outcome relations (I1: no ad-hoc
// command comparator; I4: a findResult relation on a cmdOutcome is a compile error). Where a relation needs
// the reply DOCUMENT it delegates to a bsoncompare.Spec; the OK/code envelope and moncko's loud-code policy
// (CommandNotSupported) stay here in the test machinery — the §3 boundary (compare-oracle ⊥ test-machinery).

// cmdOutcome is one backend's reply to a single command: the raw reply on success (nil on failure), the
// MongoDB command-error code on failure (0 on success), and the success bit.
type cmdOutcome struct {
	reply bson.Raw
	code  int32
	ok    bool
}

// runCmdOutcome runs cmd against db on one backend and projects its (reply, code, ok) envelope — the shared
// advance of every command Probe. db lets a Probe target a specific database (admin for cluster commands,
// the test db for collection commands).
func runCmdOutcome(t failer, c *mongo.Client, db string, cmd bson.D) cmdOutcome {
	reply, code, ok := runCmdOnDB(t, c, db, cmd)
	return cmdOutcome{reply: reply, code: code, ok: ok}
}

// compareCmdBothOK is the lenient command-outcome relation: BOTH backends must accept the command (the
// fixture is one both must tolerate — e.g. an unknown top-level field), the reply intentionally not
// compared. It is the faithful realization of the runner's "both tolerate" contract (declared commandOutcome
// in testing.md §5; here the stronger both-ok the always-succeed lenient fixtures actually require).
func compareCmdBothOK(t failer, oracle, moncko cmdOutcome) {
	t.Helper()
	if !oracle.ok || !moncko.ok || oracle.code != moncko.code {
		t.Errorf("lenient command outcome differs: oracle ok=%v code=%d, moncko ok=%v code=%d", oracle.ok, oracle.code, moncko.ok, moncko.code)
	}
}

// compareCmdBothReject is the both-reject relation (surface EvidenceBothReject): BOTH backends must reject
// the command — moncko with the loud CommandNotSupported (pinned), the oracle with its own code (logged,
// intentionally not matched). The guarantee is "neither silently succeeds" for an internal-only operator a
// client cannot invoke.
func compareCmdBothReject(t failer, oracle, moncko cmdOutcome) {
	t.Helper()
	if oracle.ok {
		t.Fatalf("oracle accepted a both-reject fixture (expected rejection)")
	}
	if moncko.ok {
		t.Fatalf("moncko accepted a both-reject fixture; expected loud %d", mongoerr.CodeCommandNotSupported)
	}
	if moncko.code != int32(mongoerr.CodeCommandNotSupported) {
		t.Fatalf("moncko code=%d, want %d (oracle rejected with code %d, not matched)", moncko.code, mongoerr.CodeCommandNotSupported, oracle.code)
	}
}

// lenientProbe runs cmd on both backends in db and asserts both accept it (compareCmdBothOK).
func lenientProbe(db string, cmd bson.D) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     compareCmdBothOK,
	}
}

// bothRejectProbe runs cmd on both backends in db and asserts both reject it, moncko loudly
// (compareCmdBothReject).
func bothRejectProbe(db string, cmd bson.D) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     compareCmdBothReject,
	}
}

// compareCmdOracleOKMonckoUnsupported is the §5 oracleOKMonckoUnsupported asymmetry relation (NOT parity):
// the oracle must accept the command and moncko must reject it with the loud CommandNotSupported (115). It
// proves a MongoDB-valid surface is classified as explicitly unimplemented rather than silently succeeding
// or degrading. A rejecting oracle is fatal — it means a broken fixture, not a moncko divergence.
func compareCmdOracleOKMonckoUnsupported(t failer, oracle, moncko cmdOutcome) {
	t.Helper()
	if !oracle.ok {
		t.Fatalf("oracle rejected a fail-loud fixture with code %d; expected success", oracle.code)
	}
	if moncko.ok {
		t.Fatalf("moncko accepted a fail-loud fixture; expected loud unimplemented code %d", mongoerr.CodeCommandNotSupported)
	}
	if moncko.code != int32(mongoerr.CodeCommandNotSupported) {
		t.Fatalf("moncko error code=%d, want %d", moncko.code, mongoerr.CodeCommandNotSupported)
	}
}

// failLoudProbe runs cmd on both backends in db and asserts the oracle accepts it while moncko loud-rejects
// it (compareCmdOracleOKMonckoUnsupported).
func failLoudProbe(db string, cmd bson.D) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     compareCmdOracleOKMonckoUnsupported,
	}
}

// cmdReply builds a command relation: success/failure + error-code parity (the trust-critical
// compareCommandFailure projection), and on success the reply DOCUMENT compared by a CLOSED bsoncompare.Spec
// the caller binds (create/rename pass ByteExact — their full ok-only reply is contract-relevant). The
// closed spec keeps this on the I1 ladder (no ad-hoc reply comparator).
func cmdReply(spec bsoncompare.Spec) func(t failer, oracle, moncko cmdOutcome) {
	return func(t failer, oracle, moncko cmdOutcome) {
		if compareCommandFailure(t, "command reply", !oracle.ok, oracle.code, !moncko.ok, moncko.code) {
			return
		}
		if !bsoncompare.DocsEqual(oracle.reply, moncko.reply, spec) {
			t.Errorf("command reply differs (%s): oracle=%s moncko=%s", spec, oracle.reply.String(), moncko.reply.String())
		}
	}
}

// cmdReplyProbe runs cmd on both backends in db and compares success/failure + (on success) the reply by
// spec (cmdReply).
func cmdReplyProbe(db string, cmd bson.D, spec bsoncompare.Spec) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     cmdReply(spec),
	}
}

// compareCmdBothFail is the command-error relation (surface EvidenceCommandError; the §5 errorCode mode for
// commands): BOTH backends must reject the command with the SAME error code. Unlike compareCmdBothReject
// (which pins moncko's loud CommandNotSupported for an internal-only operator), the codes must AGREE
// cross-backend — genuine error-parity for an operation both backends implement but that the input makes
// invalid.
func compareCmdBothFail(t failer, oracle, moncko cmdOutcome) {
	t.Helper()
	compareCommandFailure(t, "command error", !oracle.ok, oracle.code, !moncko.ok, moncko.code)
	if oracle.ok || moncko.ok {
		t.Errorf("command succeeded; expected both backends to reject (oracle ok=%v moncko ok=%v)", oracle.ok, moncko.ok)
	}
}

// commandErrorProbe runs cmd on both backends in db and asserts both reject it with the same code
// (compareCmdBothFail).
func commandErrorProbe(db string, cmd bson.D) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     compareCmdBothFail,
	}
}

// compareCmdParity is the pure command-outcome-parity relation (surface CompareCommandOutcome + ExpectationParity;
// testing.md §5 commandOutcome mode): success/failure + error-code parity, the reply intentionally NOT compared.
// dropDatabase's contract-relevant outcome is just the ok bit and (on failure) the code — its reply carries
// non-contractual fields. Unlike compareCmdBothOK (which requires BOTH succeed) this asserts only that the two
// backends AGREE, faithful to the declared parity contract.
func compareCmdParity(t failer, oracle, moncko cmdOutcome) {
	t.Helper()
	compareCommandFailure(t, "command parity", !oracle.ok, oracle.code, !moncko.ok, moncko.code)
}

// cmdParityProbe runs cmd on both backends in db and asserts success/failure + code parity, the reply ignored
// (compareCmdParity).
func cmdParityProbe(db string, cmd bson.D) Check {
	return move[cmdOutcome]{
		advance: func(t failer, c *mongo.Client, _ *seqState) cmdOutcome { return runCmdOutcome(t, c, db, cmd) },
		cmp:     compareCmdParity,
	}
}

// ===== Self-tests (oracle-free: synthetic findResults, fake advances, builder structure) =====

// TestSeqMoveThreadsPerBackendState pins I5 + I2: move.check advances EACH backend from ITS OWN seqState
// (the two are never crossed) and applies advance to both. The states are seeded ASYMMETRICALLY — the
// oracle's in a 100-lineage, the moncko's in a 200-lineage — so a crossing (feeding the oracle's outcome
// from the moncko state, or vice versa) is observable; a symmetric fake would hide the swap.
func TestSeqMoveThreadsPerBackendState(t *testing.T) {
	m := move[int64]{
		advance: func(_ failer, _ *mongo.Client, st *seqState) int64 {
			st.cursorID++ // mutate THIS backend's own state
			return st.cursorID
		},
		cmp: func(t failer, oracle, moncko int64) {
			if oracle < 100 || oracle >= 200 {
				t.Errorf("oracle outcome %d is not from the oracle's state (100-lineage) — I5 crossing", oracle)
			}
			if moncko < 200 {
				t.Errorf("moncko outcome %d is not from the moncko's state (200-lineage) — I5 crossing", moncko)
			}
		},
	}
	os := seqState{cursorID: 100}
	ms := seqState{cursorID: 200}
	b := &backends{} // nil clients — the fake advance ignores them
	rec := &recordingFailer{}
	m.check(rec, b, &os, &ms)
	m.check(rec, b, &os, &ms)
	if rec.errors != 0 {
		t.Fatalf("move.check fed a backend from the wrong state (I5 crossing): %d errors", rec.errors)
	}
	if os.cursorID != 102 || ms.cursorID != 202 {
		t.Fatalf("each backend's state must advance independently (I5), got os=%d ms=%d", os.cursorID, ms.cursorID)
	}
}

// TestSeqCarriesCursorID pins the carried-state CONSUMER across a 2-step Seq — the cursor open→getMore shape
// (I5): step 2 (getMore) reads the cursor id step 1 (open) stored in its OWN backend's seqState, never the
// other backend's. The two states are seeded distinctly (oracle 70, moncko 90) and step 1 increments, so a
// crossing — feeding a getMore the other backend's id — yields the wrong value and is caught. Oracle-free.
func TestSeqCarriesCursorID(t *testing.T) {
	open := move[int64]{
		advance: func(_ failer, _ *mongo.Client, st *seqState) int64 { st.cursorID++; return st.cursorID },
		cmp:     func(failer, int64, int64) {},
	}
	getMore := move[int64]{
		advance: func(_ failer, _ *mongo.Client, st *seqState) int64 { return st.cursorID },
		cmp: func(t failer, oracle, moncko int64) {
			if oracle != 71 {
				t.Errorf("oracle getMore read cursor id %d, want its own 71 (I5 crossing)", oracle)
			}
			if moncko != 91 {
				t.Errorf("moncko getMore read cursor id %d, want its own 91 (I5 crossing)", moncko)
			}
		},
	}
	os := seqState{cursorID: 70}
	ms := seqState{cursorID: 90}
	b := &backends{}
	rec := &recordingFailer{}
	open.check(rec, b, &os, &ms)
	getMore.check(rec, b, &os, &ms)
	if rec.errors != 0 {
		t.Fatalf("cursor-id carry crossed backends or did not persist (I5): %d errors", rec.errors)
	}
}

// TestSeqFindCmpPreservesCompareResults pins that the findResult relation builder is a faithful wrapper of
// the trust-critical compareResults — same verdict for each closed §5 mode. The pairs DISCRIMINATE the
// modes (fieldReorder separates byteExact from logical; doubleLowBit separates logical from bounded;
// orderDiffers separates ordered from set) so a mis-wired builder would change a verdict and be caught.
func TestSeqFindCmpPreservesCompareResults(t *testing.T) {
	a := docWithID(1, bE("v", int32(1)))
	bdoc := docWithID(2, bE("v", int32(2)))
	cases := []struct {
		name string
		spec bsoncompare.Spec
	}{
		{"byteExact", bsoncompare.ByteExact()},
		{"logical", bsoncompare.Logical()},
		{"logicalSet", bsoncompare.LogicalSet()},
		{"boundedDouble", bsoncompare.BoundedDouble("v")},
	}
	pairs := []struct {
		name string
		o, m findResult
	}{
		{"equal", findResult{docs: []bson.Raw{a, bdoc}}, findResult{docs: []bson.Raw{a, bdoc}}},
		{"orderDiffers", findResult{docs: []bson.Raw{a, bdoc}}, findResult{docs: []bson.Raw{bdoc, a}}},
		{"fieldReorder",
			findResult{docs: []bson.Raw{docWithID(1, bE("x", int32(1)), bE("y", int32(2)))}},
			findResult{docs: []bson.Raw{docWithID(1, bE("y", int32(2)), bE("x", int32(1)))}}},
		{"doubleLowBit",
			findResult{docs: []bson.Raw{docWithID(1, bE("v", 1.0))}},
			findResult{docs: []bson.Raw{docWithID(1, bE("v", 1.0+5e-10))}}},
		{"bothFailDiffCode", findResult{failed: true, code: 5}, findResult{failed: true, code: 6}},
		{"failVsOk", findResult{failed: true, code: 5}, findResult{docs: []bson.Raw{a}}},
	}
	for _, c := range cases {
		cmp := findCmp(c.spec)
		for _, p := range pairs {
			viaBuilder := &recordingFailer{}
			cmp(viaBuilder, p.o, p.m)
			direct := &recordingFailer{}
			compareResults(direct, p.o, p.m, c.spec)
			if (viaBuilder.errors > 0) != (direct.errors > 0) {
				t.Errorf("%s/%s: findCmp verdict (errors=%d) != compareResults verdict (errors=%d)",
					c.name, p.name, viaBuilder.errors, direct.errors)
			}
		}
	}
}

// TestSeqInjectsSortTiebreak pins I6: the ordered-compare builders impose a total sort with a unique _id
// tiebreak (mongod does not guarantee order without a sort).
func TestSeqInjectsSortTiebreak(t *testing.T) {
	pipe := projectPipeline(bD(bE("r", int32(1))))
	first, ok := pipe[0].(bson.D)
	if !ok || len(first) != 1 || first[0].Key != "$sort" {
		t.Fatalf("projectPipeline must lead with $sort, got %v", pipe)
	}
	sortKeys, ok := first[0].Value.(bson.D)
	if !ok || len(sortKeys) != 1 || sortKeys[0].Key != "_id" {
		t.Fatalf("projectPipeline $sort must be {_id:1}, got %v", first[0].Value)
	}
	if got := withIDTiebreak(bson.D{bE("v", int32(1))}); len(got) != 2 || got[1].Key != "_id" {
		t.Fatalf("withIDTiebreak must append _id, got %v", got)
	}
	if got := withIDTiebreak(bson.D{bE("_id", int32(-1))}); len(got) != 1 {
		t.Fatalf("withIDTiebreak must not double-add _id, got %v", got)
	}
}

// TestSeqPropertyCheckAssertsBothBackends pins the §4.2 property relation's soundness invariant: pred runs on
// EACH backend independently and the outcomes are compared to NEITHER. A violation on EITHER backend must be
// caught (so a moncko-only $rand bug cannot slip), and a satisfying pair must pass. The pairs DISCRIMINATE —
// one outcome in [0,1), the other 5.0 — so a builder that ran pred on only one backend would miss the
// violation on the other side and this test would fail (mutation: drop the moncko pred call → moncko-violates
// survives).
func TestSeqPropertyCheckAssertsBothBackends(t *testing.T) {
	pred := func(t failer, label string, out findResult) {
		for _, d := range out.docs {
			if f, ok := d.Lookup("r").DoubleOK(); !ok || !(f >= 0 && f < 1) {
				t.Errorf("%s: result %s outside the property [0,1)", label, d.String())
			}
		}
	}
	cmp := propertyCheck(pred)
	good := findResult{docs: []bson.Raw{docWithID(0, bE("r", 0.5))}}
	bad := findResult{docs: []bson.Raw{docWithID(0, bE("r", 5.0))}}
	for _, c := range []struct {
		name           string
		oracle, moncko findResult
		wantErr        bool
	}{
		{"both-good", good, good, false},
		{"moncko-violates", good, bad, true}, // caught only if pred ran on the moncko side
		{"oracle-violates", bad, good, true}, // caught only if pred ran on the oracle side
		{"both-violate", bad, bad, true},
	} {
		rec := &recordingFailer{}
		cmp(rec, c.oracle, c.moncko)
		if (rec.errors > 0) != c.wantErr {
			t.Errorf("%s: propertyCheck errors=%d, wantErr=%v (pred must run on both backends, compare neither)", c.name, rec.errors, c.wantErr)
		}
	}
}

// TestSeqCmdRelations pins the command-outcome relations' verdicts on discriminating cmdOutcome pairs. The
// pairs DISCRIMINATE the modes — bothOK passes only when BOTH accept (a reply difference is ignored, a
// moncko/oracle rejection is caught); bothReject passes only when both reject AND moncko pins the loud
// CommandNotSupported code — so a mis-wired relation (one that ignores a backend's failure, or drops the
// loud-code check) changes a verdict and is caught. Oracle-free.
func TestSeqCmdRelations(t *testing.T) {
	ok := cmdOutcome{reply: docWithID(1, bE("v", int32(1))), ok: true}
	okOther := cmdOutcome{reply: docWithID(2, bE("v", int32(2))), ok: true}
	loud := cmdOutcome{code: int32(mongoerr.CodeCommandNotSupported)}
	fail73 := cmdOutcome{code: 73}
	fail5 := cmdOutcome{code: 5}
	for _, c := range []struct {
		name           string
		cmp            func(failer, cmdOutcome, cmdOutcome)
		oracle, moncko cmdOutcome
		wantFail       bool
	}{
		// bothOK: both must accept; the reply is not compared.
		{"bothOK/both-accept", compareCmdBothOK, ok, okOther, false}, // replies differ, but bothOK ignores them
		{"bothOK/moncko-rejects", compareCmdBothOK, ok, fail5, true},
		{"bothOK/oracle-rejects", compareCmdBothOK, fail5, ok, true},
		{"bothOK/both-reject", compareCmdBothOK, fail5, fail5, true},
		// bothReject: both must reject, moncko with the loud code (the oracle's code is not matched).
		{"bothReject/oracle-fail-moncko-loud", compareCmdBothReject, fail73, loud, false},
		{"bothReject/moncko-accepts", compareCmdBothReject, fail73, ok, true},
		{"bothReject/moncko-wrong-code", compareCmdBothReject, fail73, fail5, true},
		{"bothReject/oracle-accepts", compareCmdBothReject, ok, loud, true},
		// asymmetry: oracle must accept, moncko must reject with the loud code.
		{"asym/oracle-ok-moncko-loud", compareCmdOracleOKMonckoUnsupported, ok, loud, false},
		{"asym/moncko-accepts", compareCmdOracleOKMonckoUnsupported, ok, ok, true},
		{"asym/moncko-wrong-code", compareCmdOracleOKMonckoUnsupported, ok, fail5, true},
		{"asym/oracle-rejects", compareCmdOracleOKMonckoUnsupported, fail5, loud, true},
		// cmdReply: parity, and on success the reply compared by spec (ByteExact here).
		{"cmdReply/both-ok-equal", cmdReply(bsoncompare.ByteExact()), ok, ok, false},
		{"cmdReply/both-ok-differ", cmdReply(bsoncompare.ByteExact()), ok, okOther, true}, // both accept but replies differ
		{"cmdReply/ok-vs-fail", cmdReply(bsoncompare.ByteExact()), ok, fail5, true},
		{"cmdReply/both-fail-same", cmdReply(bsoncompare.ByteExact()), fail5, fail5, false},
		// a failed outcome carrying a (synthetic) reply: the failure path MUST skip the reply compare, so two
		// failures with the same code pass even though their replies differ (drop the early return → this fails).
		{"cmdReply/both-fail-reply-skipped", cmdReply(bsoncompare.ByteExact()), cmdOutcome{reply: ok.reply, code: 5}, cmdOutcome{reply: okOther.reply, code: 5}, false},
		{"cmdReply/both-fail-diff", cmdReply(bsoncompare.ByteExact()), fail5, fail73, true},
		// command error: both must reject with the SAME code (codes agree cross-backend).
		{"bothFail/both-fail-same", compareCmdBothFail, fail5, fail5, false},
		{"bothFail/both-fail-diff", compareCmdBothFail, fail5, fail73, true},
		{"bothFail/oracle-accepts", compareCmdBothFail, ok, fail5, true},
		{"bothFail/moncko-accepts", compareCmdBothFail, fail5, ok, true},
		{"bothFail/both-accept", compareCmdBothFail, ok, ok, true},
		// parity: success/failure + (on failure) code parity; the reply is not compared, and unlike bothFail
		// both-accept is allowed (it asserts only that the two AGREE).
		{"parity/both-ok", compareCmdParity, ok, okOther, false}, // both accept, replies differ but parity ignores them
		{"parity/oracle-ok-moncko-fail", compareCmdParity, ok, fail5, true},
		{"parity/oracle-fail-moncko-ok", compareCmdParity, fail5, ok, true},
		{"parity/both-fail-same", compareCmdParity, fail5, fail5, false},
		{"parity/both-fail-diff", compareCmdParity, fail5, fail73, true},
	} {
		rec := &recordingFailer{}
		c.cmp(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}

// TestSeqRunChecksRunsEveryStep pins that runChecks drives EVERY step. A vacuous loop that ran none would
// make every differential (parity and asymmetry alike) pass silently — the worst failure mode, undetectable
// by any parity test. The fake step's advance ignores its nil client; its cmp counts invocations. Oracle-free.
func TestSeqRunChecksRunsEveryStep(t *testing.T) {
	var ran int
	step := move[int]{
		advance: func(_ failer, _ *mongo.Client, _ *seqState) int { return 0 },
		cmp:     func(_ failer, _, _ int) { ran++ },
	}
	runChecks(&recordingFailer{}, &backends{}, []Check{step, step, step})
	if ran != 3 {
		t.Fatalf("runChecks ran %d/3 steps", ran)
	}
}

// TestSeqParseError pins the parse-error relation on discriminating findResult pairs. The cases isolate what
// the per-backend arm adds OVER the cross-backend compareResults: both-wrong-code (the backends agree, so
// compareResults passes, but the agreed code is not the expected one) and both-succeed (parity holds, but a
// parse error was required) — a relation that dropped the per-backend failed/code checks would pass these.
// codes-differ is caught by compareResults itself. Oracle-free.
func TestSeqParseError(t *testing.T) {
	failExpected := findResult{failed: true, code: 40066}
	failOther := findResult{failed: true, code: 99}
	success := findResult{docs: []bson.Raw{docWithID(1, bE("a", int32(1)))}}
	cmp := parseError(40066)
	for _, c := range []struct {
		name           string
		oracle, moncko findResult
		wantFail       bool
	}{
		{"both-fail-expected", failExpected, failExpected, false},
		{"both-wrong-code", failOther, failOther, true}, // agreed code, but != expected (per-backend code arm)
		{"both-succeed", success, success, true},        // parity holds, but a parse error was required (failed arm)
		{"codes-differ", failExpected, failOther, true}, // cross-backend code mismatch (compareResults arm)
		{"oracle-succeeds", success, failExpected, true},
		{"moncko-succeeds", failExpected, success, true},
	} {
		rec := &recordingFailer{}
		cmp(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}

// TestSeqBothFail pins the bothFail relation (the per-outcome error region's run, docs/design/surface.md §3.1):
// BOTH backends must REJECT, with equal error codes. The both-succeed row is the load-bearing one — the
// per-backend "must fail" guard rules out an error region passing vacuously when both backends silently succeed
// (which cross-backend code parity alone would pass). It is the data-dependent twin of parseError, without the
// fixed-code arm. Oracle-free; this is the discriminating net behind aggBothFailProbe/findBothFailProbe.
func TestSeqBothFail(t *testing.T) {
	failA := findResult{failed: true, code: 40066}
	failB := findResult{failed: true, code: 99}
	success := findResult{docs: []bson.Raw{docWithID(1, bE("a", int32(1)))}}
	for _, c := range []struct {
		name           string
		oracle, moncko findResult
		wantFail       bool
	}{
		{"both-fail-same-code", failA, failA, false},
		{"both-fail-different-code", failA, failB, true}, // both rejected, codes differ (compareResults arm)
		{"both-succeed", success, success, true},         // parity holds, but an error was required (guard arm)
		{"oracle-succeeds", success, failA, true},
		{"moncko-succeeds", failA, success, true},
	} {
		rec := &recordingFailer{}
		bothFail(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}

// TestSeqNameSetRelations pins the name-set command relations (listCollections / listDatabases) on
// discriminating nameSetOutcome pairs. nameSetEquals requires BOTH backends to equal the fixture set;
// nameSetContains requires BOTH to contain every required name AND exclude the absent one (extra names are
// allowed — it is membership, not equality) — so a mis-wired relation that checks only one backend or drops
// the membership/exclusion changes a verdict and is caught. Oracle-free.
func TestSeqNameSetRelations(t *testing.T) {
	ab := nameSetOutcome{names: []string{"a", "b"}, ok: true}
	abc := nameSetOutcome{names: []string{"a", "b", "c"}, ok: true}
	a := nameSetOutcome{names: []string{"a"}, ok: true}
	abz := nameSetOutcome{names: []string{"a", "b", "z"}, ok: true}
	fail5 := nameSetOutcome{code: 5}
	fail6 := nameSetOutcome{code: 6}
	for _, c := range []struct {
		name           string
		cmp            func(failer, nameSetOutcome, nameSetOutcome)
		oracle, moncko nameSetOutcome
		wantFail       bool
	}{
		// nameSetEquals(want={a,b}): both must equal the fixture set exactly.
		{"equals/both-match", nameSetEquals([]string{"a", "b"}), ab, ab, false},
		{"equals/moncko-extra", nameSetEquals([]string{"a", "b"}), ab, abc, true},
		{"equals/oracle-extra", nameSetEquals([]string{"a", "b"}), abc, ab, true},
		{"equals/ok-vs-fail", nameSetEquals([]string{"a", "b"}), ab, fail5, true},
		{"equals/both-fail-same", nameSetEquals([]string{"a", "b"}), fail5, fail5, false},
		{"equals/both-fail-diff", nameSetEquals([]string{"a", "b"}), fail5, fail6, true},
		// nameSetContains(must={a,b}, absent="z"): both must contain a,b and exclude z; extras allowed.
		{"contains/both-ok-extras", nameSetContains([]string{"a", "b"}, "z"), ab, abc, false},
		{"contains/moncko-missing", nameSetContains([]string{"a", "b"}, "z"), ab, a, true},
		{"contains/oracle-missing", nameSetContains([]string{"a", "b"}, "z"), a, ab, true},
		{"contains/moncko-has-absent", nameSetContains([]string{"a", "b"}, "z"), ab, abz, true},
		{"contains/oracle-has-absent", nameSetContains([]string{"a", "b"}, "z"), abz, ab, true},
		{"contains/ok-vs-fail", nameSetContains([]string{"a", "b"}, "z"), ab, fail5, true},
		{"contains/both-fail-same", nameSetContains([]string{"a", "b"}, "z"), fail5, fail5, false},
	} {
		rec := &recordingFailer{}
		c.cmp(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}

// TestSeqIndexRelations pins the index DDL relations (createIndexes / listIndexes / dropIndexes) on
// discriminating outcome pairs. compareIndexCreate compares the full projected outcome
// (before/after/created/note); compareIndexList compares the index-name set + each name's spec by Logical;
// compareIndexDrop compares nIndexesWas. Each relation delegates its success/failure + code parity to
// compareCommandFailure, so an ok-vs-fail or both-fail-different-code pair fails. A relation that dropped any
// projected field would pass a case this table marks wantFail. Oracle-free.
func TestSeqIndexRelations(t *testing.T) {
	// createIndexes
	cOK := indexCreateOutcome{before: 1, after: 2}
	for _, c := range []struct {
		name           string
		oracle, moncko indexCreateOutcome
		wantFail       bool
	}{
		{"create/both-equal", cOK, cOK, false},
		{"create/before-differs", cOK, indexCreateOutcome{before: 0, after: 2}, true},
		{"create/after-differs", cOK, indexCreateOutcome{before: 1, after: 3}, true},
		{"create/created-differs", indexCreateOutcome{after: 2, created: true}, indexCreateOutcome{after: 2}, true},
		{"create/note-differs", indexCreateOutcome{after: 2, hasNote: true}, indexCreateOutcome{after: 2}, true},
		{"create/ok-vs-fail", cOK, indexCreateOutcome{failed: true, code: 5}, true},
		{"create/both-fail-same", indexCreateOutcome{failed: true, code: 5}, indexCreateOutcome{failed: true, code: 5}, false},
		{"create/both-fail-diff", indexCreateOutcome{failed: true, code: 5}, indexCreateOutcome{failed: true, code: 6}, true},
	} {
		rec := &recordingFailer{}
		compareIndexCreate(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}

	// listIndexes
	specA1 := rawDoc(bD(bE("key", bD(bE("a", int32(1)))), bE("name", "a_1")))
	specA2 := rawDoc(bD(bE("key", bD(bE("a", int32(-1)))), bE("name", "a_1"))) // same name, different key direction
	specB := rawDoc(bD(bE("key", bD(bE("b", int32(1)))), bE("name", "b_1")))
	lOK := indexListOutcome{byName: map[string]bson.Raw{"a_1": specA1}}
	for _, c := range []struct {
		name           string
		oracle, moncko indexListOutcome
		wantFail       bool
	}{
		{"list/both-equal", lOK, indexListOutcome{byName: map[string]bson.Raw{"a_1": specA1}}, false},
		{"list/count-differs", lOK, indexListOutcome{byName: map[string]bson.Raw{"a_1": specA1, "b_1": specB}}, true},
		{"list/name-mismatch", lOK, indexListOutcome{byName: map[string]bson.Raw{"b_1": specB}}, true}, // same count, a_1 absent on moncko
		{"list/spec-differs", lOK, indexListOutcome{byName: map[string]bson.Raw{"a_1": specA2}}, true}, // same name, spec not Logical-equal
		{"list/ok-vs-fail", lOK, indexListOutcome{failed: true, code: 5}, true},
		{"list/both-fail-diff", indexListOutcome{failed: true, code: 5}, indexListOutcome{failed: true, code: 6}, true},
	} {
		rec := &recordingFailer{}
		compareIndexList(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}

	// dropIndexes
	dOK := indexDropOutcome{nWas: 3}
	for _, c := range []struct {
		name           string
		oracle, moncko indexDropOutcome
		wantFail       bool
	}{
		{"drop/both-equal", dOK, dOK, false},
		{"drop/nWas-differs", dOK, indexDropOutcome{nWas: 2}, true},
		{"drop/ok-vs-fail", dOK, indexDropOutcome{failed: true, code: 5}, true},
		{"drop/both-fail-same", indexDropOutcome{failed: true, code: 5}, indexDropOutcome{failed: true, code: 5}, false},
		{"drop/both-fail-diff", indexDropOutcome{failed: true, code: 5}, indexDropOutcome{failed: true, code: 6}, true},
	} {
		rec := &recordingFailer{}
		compareIndexDrop(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}

// TestSeqGroupSetRelation pins the $addToSet relation (groupSetCmp), which compares a named field as a per-_id
// sorted multiset (the $addToSet element order is non-contractual). The equal-but-reordered case proves the
// sort normalizes order; element/size/group-count divergences and a success/failure mismatch each fail.
// Oracle-free.
func TestSeqGroupSetRelation(t *testing.T) {
	doc := func(id int, set bson.A) bson.Raw { return docWithID(id, bE("st", set)) }
	g1 := findResult{docs: []bson.Raw{doc(1, bson.A{int32(1), int32(2), int32(3)})}}
	cmp := groupSetCmp("st")
	for _, c := range []struct {
		name           string
		oracle, moncko findResult
		wantFail       bool
	}{
		{"equal-reordered", g1, findResult{docs: []bson.Raw{doc(1, bson.A{int32(3), int32(1), int32(2)})}}, false},
		{"element-differs", g1, findResult{docs: []bson.Raw{doc(1, bson.A{int32(1), int32(2), int32(9)})}}, true},
		{"size-differs", g1, findResult{docs: []bson.Raw{doc(1, bson.A{int32(1), int32(2)})}}, true},
		{"group-count-differs", findResult{docs: []bson.Raw{doc(1, bson.A{int32(1)}), doc(2, bson.A{int32(2)})}}, g1, true},
		{"ok-vs-fail", g1, findResult{failed: true, code: 5}, true},
		{"both-fail-same", findResult{failed: true, code: 5}, findResult{failed: true, code: 5}, false},
	} {
		rec := &recordingFailer{}
		cmp(rec, c.oracle, c.moncko)
		if got := rec.errors > 0 || rec.fatal; got != c.wantFail {
			t.Errorf("%s: failed=%v, want %v", c.name, got, c.wantFail)
		}
	}
}
