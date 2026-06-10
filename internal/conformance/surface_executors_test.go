//go:build conformance

package conformance

import (
	"context"
	"sort"
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// surfaceGuaranteesByEvidenceRunner returns the declared guarantee rows bound to one evidence runner, in
// key order — the per-runner row slice the executor iterates. It lives in the conformance build because the
// executor is its only consumer (the hermetic checker reads the whole surface and filters in checkRows).
func surfaceGuaranteesByEvidenceRunner(runner surface.EvidenceRunner) []surface.Guarantee {
	var rows []surface.Guarantee
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner == runner {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key() < rows[j].Key() })
	return rows
}

// surfaceExecutor erases the payload type P so one conformance meta-test drives every payload runner's live
// differential against the oracle. It is the conformance half of the §8.1 runner registry; the hermetic
// half (payload shape + coverage validation) is surfaceChecker (surface_checkers_test.go). The split keeps
// payload validation in the hermetic suite — a single run-bearing registry would force it under the
// //go:build conformance tag, since run touches *backends. The two halves share the XPayloadsBySurface
// builders (docs/design/surface.md §8.1).
type surfaceExecutor interface {
	name() surface.EvidenceRunner
	execute(t *testing.T, b *backends)
}

// payloadExecutor is one runner's conformance half: the payload builders, a label extractor, the run
// closure (the existing per-runner runXPayload body, re-driven here), and an optional once-per-runner setup
// that seeds shared state (a database/collection an executor reuses across rows). setup's result is passed
// to every run call as env; setup is nil for runners with no shared state.
type payloadExecutor[P any] struct {
	runner   surface.EvidenceRunner
	payloads map[string][]P
	label    func(P) string
	setup    func(t *testing.T, b *backends) any
	run      func(t *testing.T, b *backends, env any, row surface.Guarantee, p P)
}

func (e payloadExecutor[P]) name() surface.EvidenceRunner { return e.runner }

func (e payloadExecutor[P]) execute(t *testing.T, b *backends) {
	t.Helper()
	var env any
	if e.setup != nil {
		env = e.setup(t, b)
	}
	for _, row := range surfaceGuaranteesByEvidenceRunner(e.runner) {
		row := row
		rowPayloads := e.payloads[row.Key()]
		t.Run(describeSurface(row), func(t *testing.T) {
			if len(rowPayloads) == 0 {
				t.Fatalf("%s: missing payload", describeSurface(row))
			}
			for _, p := range rowPayloads {
				p := p
				t.Run(e.label(p), func(t *testing.T) {
					e.run(t, b, env, row, p)
				})
			}
		})
	}
}

// listDatabasesExecEnv is the shared state for the listDatabases executor: the seeded databases that must
// appear in the reply and a never-created database name that must not.
type listDatabasesExecEnv struct {
	dbs    []string
	absent string
}

// surfaceExecutors is the conformance runner registry — one payloadExecutor per payload runner, mirroring
// surfaceCheckers. exprParity is excluded (rapid-generator-driven; its differential is the TestDiff*Rapid
// family, not a payload runner).
func surfaceExecutors() []surfaceExecutor {
	return []surfaceExecutor{
		payloadExecutor[failLoudPayload]{
			runner:   surface.EvidenceFailLoud,
			payloads: failLoudPayloadsBySurface(),
			label:    func(p failLoudPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p failLoudPayload) {
				runFailLoudPayload(t, b, p)
			},
		},
		payloadExecutor[failLoudPayload]{
			runner:   surface.EvidenceBothReject,
			payloads: bothRejectPayloadsBySurface(),
			label:    func(p failLoudPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p failLoudPayload) {
				runBothRejectPayload(t, b, p)
			},
		},
		payloadExecutor[commandErrorPayload]{
			runner:   surface.EvidenceCommandError,
			payloads: commandErrorPayloadsBySurface(),
			label:    func(p commandErrorPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p commandErrorPayload) {
				runCommandErrorPayload(t, b, p)
			},
		},
		payloadExecutor[lenientCommandOutcomePayload]{
			runner:   surface.EvidenceLenientCommandOutcome,
			payloads: lenientCommandOutcomePayloadsBySurface(),
			label:    func(p lenientCommandOutcomePayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p lenientCommandOutcomePayload) {
				runLenientCommandOutcomePayload(t, b, p)
			},
		},
		payloadExecutor[stageParseErrorPayload]{
			runner:   surface.EvidenceStageParseError,
			payloads: stageParseErrorPayloadsBySurface(),
			label:    func(p stageParseErrorPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, row surface.Guarantee, p stageParseErrorPayload) {
				runStageParseErrorPayload(t, b, row, p)
			},
		},
		payloadExecutor[metaParseErrorPayload]{
			runner:   surface.EvidenceMetaParseError,
			payloads: metaParseErrorPayloadsBySurface(),
			label:    func(p metaParseErrorPayload) string { return p.label },
			setup: func(t *testing.T, b *backends) any {
				coll := freshColl()
				t.Cleanup(func() { dropColl(b, coll) })
				clearAndSeedColl(t, b, coll, []bson.Raw{docWithID(1, bE("a", int32(1)))})
				return coll
			},
			run: func(t *testing.T, b *backends, env any, row surface.Guarantee, p metaParseErrorPayload) {
				runMetaParseErrorPayload(t, b, env.(string), row, p)
			},
		},
		payloadExecutor[exprParseErrorPayload]{
			runner:   surface.EvidenceExprParseError,
			payloads: exprParseErrorPayloadsBySurface(),
			label:    func(p exprParseErrorPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, row surface.Guarantee, p exprParseErrorPayload) {
				runExprParseErrorPayload(t, b, row, p)
			},
		},
		payloadExecutor[createCommandReplyPayload]{
			runner:   surface.EvidenceCreateCommandReply,
			payloads: createCommandReplyPayloadsBySurface(),
			label:    func(p createCommandReplyPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, row surface.Guarantee, p createCommandReplyPayload) {
				runCreateCommandReplyPayload(t, b, row, p)
			},
		},
		payloadExecutor[dropCommandReplyPayload]{
			runner:   surface.EvidenceDropCommandReply,
			payloads: dropCommandReplyPayloadsBySurface(),
			label:    func(p dropCommandReplyPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, row surface.Guarantee, p dropCommandReplyPayload) {
				runDropCommandReplyPayload(t, b, row, p)
			},
		},
		payloadExecutor[dropDatabaseOutcomePayload]{
			runner:   surface.EvidenceDropDatabaseOutcome,
			payloads: dropDatabaseOutcomePayloadsBySurface(),
			label:    func(p dropDatabaseOutcomePayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, row surface.Guarantee, p dropDatabaseOutcomePayload) {
				runDropDatabaseOutcomePayload(t, b, row, p)
			},
		},
		payloadExecutor[listDatabasesOutcomePayload]{
			runner:   surface.EvidenceListDatabasesOutcome,
			payloads: listDatabasesOutcomePayloadsBySurface(),
			label:    func(p listDatabasesOutcomePayload) string { return p.label },
			setup: func(t *testing.T, b *backends) any {
				ctx := context.Background()
				dbs := []string{"lda_" + freshColl(), "ldb_" + freshColl()}
				for _, db := range dbs {
					db := db
					t.Cleanup(func() { dropDatabaseBoth(b, db) })
				}
				for _, db := range dbs {
					if _, err := b.oracle.Database(db).Collection("c").InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
						t.Fatalf("oracle seed %s: %v", db, err)
					}
					if _, err := b.moncko.Database(db).Collection("c").InsertOne(ctx, vdoc(1, value.Int32(1))); err != nil {
						t.Fatalf("moncko seed %s: %v", db, err)
					}
				}
				return listDatabasesExecEnv{dbs: dbs, absent: "ldz_" + freshColl()}
			},
			run: func(t *testing.T, b *backends, env any, row surface.Guarantee, p listDatabasesOutcomePayload) {
				e := env.(listDatabasesExecEnv)
				runListDatabasesOutcomePayload(t, b, row, p, e.dbs, e.absent)
			},
		},
		payloadExecutor[listCollectionsReplyPayload]{
			runner:   surface.EvidenceListCollectionsReply,
			payloads: listCollectionsReplyPayloadsBySurface(),
			label:    func(p listCollectionsReplyPayload) string { return p.label },
			setup: func(t *testing.T, b *backends) any {
				ctx := context.Background()
				db := "lc_" + freshColl()
				t.Cleanup(func() { dropDatabaseBoth(b, db) })
				seedListCollectionsReplyDB(t, b, ctx, db)
				return db
			},
			run: func(t *testing.T, b *backends, env any, row surface.Guarantee, p listCollectionsReplyPayload) {
				runListCollectionsReplyPayload(t, b, env.(string), row, p)
			},
		},
		payloadExecutor[renameCommandReplyPayload]{
			runner:   surface.EvidenceRenameCommandReply,
			payloads: renameCommandReplyPayloadsBySurface(),
			label:    func(p renameCommandReplyPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p renameCommandReplyPayload) {
				runRenameCommandReplyPayload(t, b, p)
			},
		},
		payloadExecutor[cursorBatchPayload]{
			runner:   surface.EvidenceCursorBatch,
			payloads: cursorBatchPayloadsBySurface(),
			label:    func(p cursorBatchPayload) string { return p.label },
			run: func(t *testing.T, b *backends, _ any, _ surface.Guarantee, p cursorBatchPayload) {
				runCursorBatchPayload(t, b, p)
			},
		},
	}
}

// TestDiffSurfaceGuarantees replaces the ~12 per-runner TestDiffX…SurfaceGuarantees loops with one generic
// driver over surfaceExecutors (docs/design/surface.md §8.1). Each executor runs its runner's declared rows
// against both backends through the existing runXPayload bodies; the per-runner differences (shared setup,
// the run closure) are data.
func TestDiffSurfaceGuarantees(t *testing.T) {
	b := dialBackends(t)
	seen := map[surface.EvidenceRunner]bool{}
	for _, e := range surfaceExecutors() {
		if seen[e.name()] {
			t.Fatalf("duplicate surface executor for runner %q", e.name())
		}
		seen[e.name()] = true
		t.Run(string(e.name()), func(t *testing.T) {
			e.execute(t, b)
		})
	}
}

// TestSurfaceExecutorRunnerBijection pins that every payload runner has exactly one conformance executor —
// the executor-side twin of TestSurfaceCheckerRunnerBijection. It builds the registry but dials no backend,
// so it needs no oracle. Together the two bijection tests guarantee every payload runner is both validated
// (checker) and exercised (executor); a runner dropped from either registry fails loudly (§8 completeness).
func TestSurfaceExecutorRunnerBijection(t *testing.T) {
	var names []surface.EvidenceRunner
	for _, e := range surfaceExecutors() {
		names = append(names, e.name())
	}
	assertRunnerBijection(t, "executor", names)
}
