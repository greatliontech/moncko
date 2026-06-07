//go:build conformance

package mongotest

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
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
	guardOracle(t) // I3: a verdict is asserted only when the oracle is up (latch-home moves onto Backends in chunk 5, §5 I3)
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
// steps. A non-stateful Trial is the case where every step's advance ignores state.
func runSeq(t *rapid.T, b *backends, coll string, corpus []bson.Raw, steps []Check) {
	t.Helper()
	clearColl(t, b, coll)
	if len(corpus) > 0 {
		insertBoth(t, b, coll, corpus)
	}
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

// aggProbe is a symmetric Probe: run an aggregate over coll on both backends and compare the result
// documents by spec. The caller's pipeline must impose a total sort (a leading/trailing $sort that includes
// _id) for an ordered spec — projectPipeline does (I6).
func aggProbe(coll string, pipeline bson.A, spec bsoncompare.Spec) Check {
	cmd := bD(bE("aggregate", coll), bE("pipeline", pipeline), bE("cursor", bD()))
	return move[findResult]{
		advance: func(t failer, c *mongo.Client, _ *seqState) findResult { return runAggregate(t, c, cmd) },
		cmp:     findCmp(spec),
	}
}

// findProbe is a symmetric Probe over a find with a TOTAL sort (the caller's sort + the _id:1 tiebreak —
// I6) and compares the result documents by spec.
func findProbe(coll string, filter, sort bson.D, spec bsoncompare.Spec) Check {
	o := options.Find().SetSort(withIDTiebreak(sort))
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
