package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/surface"
)

// surfaceChecker erases the payload type P so a single hermetic meta-test drives every payload runner.
// checkRows validates, for one runner token, that the declared guarantee rows and the attached payloads
// agree: each row's shape matches its RunnerDef (Guarantee.RunnerConsistent), every payload key names a
// declared row, every declared row carries payloads, each payload is structurally valid, and — for the
// case/state runners — the payload coverage keys exactly tile the row's required set. This is the test-side
// twin of surface.Runners, with the per-runner differences reduced to data (docs/design/surface.md §8.1).
//
// It is the hermetic half of the §8.1 runner registry; the conformance half (executor, the run closures)
// lives in a //go:build conformance file so payload-shape validation stays in the hermetic suite. The two
// share the same XPayloadsBySurface builders.
type surfaceChecker interface {
	name() surface.EvidenceRunner
	checkRows(t *testing.T, rows []surface.Guarantee)
}

// payloadChecker is one runner's hermetic contract+payloads. The generic checkRows logic lives once; the
// per-runner differences are the fields. coverage and expected are nil for caseless runners; valid is nil
// for a runner whose payloads need no shape check beyond a non-empty label.
type payloadChecker[P any] struct {
	runner   surface.EvidenceRunner
	payloads map[string][]P
	label    func(P) string
	valid    func(t *testing.T, row surface.Guarantee, p P)
	coverage func(P) any                   // the coverage key a payload covers; nil ⟺ caseless runner
	expected func(surface.Guarantee) []any // the coverage keys a row requires; nil ⟺ caseless runner
}

func (c payloadChecker[P]) name() surface.EvidenceRunner { return c.runner }

func (c payloadChecker[P]) checkRows(t *testing.T, rows []surface.Guarantee) {
	t.Helper()
	declared := map[string]surface.Guarantee{}
	for _, row := range rows {
		if row.Evidence.Runner != c.runner {
			continue
		}
		if !row.RunnerConsistent() {
			t.Fatalf("%s: row shape inconsistent with runner %q contract", describeSurface(row), c.runner)
		}
		declared[row.Key()] = row
	}
	for key, payloads := range c.payloads {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("%s payloads for undeclared surface row %q -> %d payload(s)", c.runner, key, len(payloads))
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty payload list", describeSurface(row))
		}
		var want []any
		wantSet := map[any]bool{}
		if c.coverage != nil {
			want = c.expected(row)
			for _, k := range want {
				wantSet[k] = true
			}
		}
		seen := map[any]bool{}
		for _, p := range payloads {
			if c.label(p) == "" {
				t.Fatalf("%s: payload missing label", describeSurface(row))
			}
			if c.valid != nil {
				c.valid(t, row, p)
			}
			if c.coverage != nil {
				k := c.coverage(p)
				if !wantSet[k] {
					t.Fatalf("%s: unexpected payload coverage key %v", describeSurface(row), k)
				}
				if seen[k] {
					t.Fatalf("%s: duplicate payload coverage key %v", describeSurface(row), k)
				}
				seen[k] = true
			}
		}
		if c.coverage != nil {
			for _, k := range want {
				if !seen[k] {
					t.Fatalf("%s: missing payload coverage key %v", describeSurface(row), k)
				}
			}
		}
	}
	for key, row := range declared {
		if len(c.payloads[key]) == 0 {
			t.Fatalf("%s: missing payload", describeSurface(row))
		}
	}
}

// evidenceCasesAsKeys projects a row's evidence cases to the coverage-key domain. For the case runners the
// coverage key is the EvidenceCase itself.
func evidenceCasesAsKeys(cases []surface.EvidenceCase) []any {
	out := make([]any, len(cases))
	for i, c := range cases {
		out[i] = c
	}
	return out
}

// renameStateKeys projects the rename state matrix to the coverage-key domain. rename is the one runner
// whose coverage is over command-reply states, not evidence cases (its single case renameStateMatrix is a
// marker, not the coverage domain), so its expected set is renameCommandReplyExpectedStates().
func renameStateKeys() []any {
	states := renameCommandReplyExpectedStates()
	out := make([]any, 0, len(states))
	for s := range states {
		out = append(out, s)
	}
	return out
}

// surfaceCheckers is the hermetic runner registry — one payloadChecker per payload runner. exprParity is
// not here: it is spine-region-driven (per-region differentials TestDiffRegions),
// checked by the region cover-declared-rows tests, not a payload runner.
func surfaceCheckers() []surfaceChecker {
	rowCases := func(row surface.Guarantee) []any { return evidenceCasesAsKeys(row.Evidence.Cases) }
	return []surfaceChecker{
		payloadChecker[failLoudPayload]{
			runner:   surface.EvidenceFailLoud,
			payloads: failLoudPayloadsBySurface(),
			label:    func(p failLoudPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p failLoudPayload) {
				if p.cmd == nil {
					t.Fatalf("%s: incomplete fail-loud payload %#v", describeSurface(row), p)
				}
			},
		},
		payloadChecker[failLoudPayload]{
			runner:   surface.EvidenceBothReject,
			payloads: bothRejectPayloadsBySurface(),
			label:    func(p failLoudPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p failLoudPayload) {
				if p.cmd == nil {
					t.Fatalf("%s: incomplete both-reject payload %#v", describeSurface(row), p)
				}
			},
		},
		payloadChecker[commandErrorPayload]{
			runner:   surface.EvidenceCommandError,
			payloads: commandErrorPayloadsBySurface(),
			label:    func(p commandErrorPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p commandErrorPayload) {
				switch p.setup {
				case commandErrorSetupNone, commandErrorSetupSeed:
					if p.cmd == nil || p.getMoreCmd != nil {
						t.Fatalf("%s: command error payload has incompatible command shape: %#v", describeSurface(row), p)
					}
				case commandErrorSetupCursor:
					if p.cmd != nil || p.getMoreCmd == nil {
						t.Fatalf("%s: cursor command error payload has incompatible command shape: %#v", describeSurface(row), p)
					}
				default:
					t.Fatalf("%s: unknown command error setup %q", describeSurface(row), p.setup)
				}
			},
		},
		payloadChecker[lenientCommandOutcomePayload]{
			runner:   surface.EvidenceLenientCommandOutcome,
			payloads: lenientCommandOutcomePayloadsBySurface(),
			label:    func(p lenientCommandOutcomePayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p lenientCommandOutcomePayload) {
				if p.cmd == nil {
					t.Fatalf("%s: incomplete lenient command outcome payload %#v", describeSurface(row), p)
				}
			},
		},
		payloadChecker[stageParseErrorPayload]{
			runner:   surface.EvidenceStageParseError,
			payloads: stageParseErrorPayloadsBySurface(),
			label:    func(p stageParseErrorPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p stageParseErrorPayload) {
				if len(p.pipeline) == 0 || !p.evidenceCase.Valid() || p.expectedCode == 0 {
					t.Fatalf("%s: incomplete stage parse error payload %#v", describeSurface(row), p)
				}
				if _, ok := stageParseErrorExpectedCode(row); !ok {
					t.Fatalf("%s: missing stage parse expected code", describeSurface(row))
				}
			},
			coverage: func(p stageParseErrorPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[metaParseErrorPayload]{
			runner:   surface.EvidenceMetaParseError,
			payloads: metaParseErrorPayloadsBySurface(),
			label:    func(p metaParseErrorPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p metaParseErrorPayload) {
				if !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete meta parse error payload %#v", describeSurface(row), p)
				}
				if _, ok := metaParseErrorExpectedCode(row); !ok {
					t.Fatalf("%s: missing meta parse expected code", describeSurface(row))
				}
			},
			coverage: func(p metaParseErrorPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[exprParseErrorPayload]{
			runner:   surface.EvidenceExprParseError,
			payloads: exprParseErrorPayloadsBySurface(),
			label:    func(p exprParseErrorPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p exprParseErrorPayload) {
				if p.pipeline == nil {
					t.Fatalf("%s: incomplete expr parse error payload %#v", describeSurface(row), p)
				}
				if _, ok := exprParseErrorExpectedCode(row); !ok {
					t.Fatalf("%s: missing expr parse expected code", describeSurface(row))
				}
			},
			coverage: func(p exprParseErrorPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[createCommandReplyPayload]{
			runner:   surface.EvidenceCreateCommandReply,
			payloads: createCommandReplyPayloadsBySurface(),
			label:    func(p createCommandReplyPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p createCommandReplyPayload) {
				if !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete create command reply payload %#v", describeSurface(row), p)
				}
			},
			coverage: func(p createCommandReplyPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[dropCommandReplyPayload]{
			runner:   surface.EvidenceDropCommandReply,
			payloads: dropCommandReplyPayloadsBySurface(),
			label:    func(p dropCommandReplyPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p dropCommandReplyPayload) {
				if !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete drop command reply payload %#v", describeSurface(row), p)
				}
			},
			coverage: func(p dropCommandReplyPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[dropDatabaseOutcomePayload]{
			runner:   surface.EvidenceDropDatabaseOutcome,
			payloads: dropDatabaseOutcomePayloadsBySurface(),
			label:    func(p dropDatabaseOutcomePayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p dropDatabaseOutcomePayload) {
				if !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete dropDatabase outcome payload %#v", describeSurface(row), p)
				}
			},
			coverage: func(p dropDatabaseOutcomePayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[listDatabasesOutcomePayload]{
			runner:   surface.EvidenceListDatabasesOutcome,
			payloads: listDatabasesOutcomePayloadsBySurface(),
			label:    func(p listDatabasesOutcomePayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p listDatabasesOutcomePayload) {
				if !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete listDatabases outcome payload %#v", describeSurface(row), p)
				}
			},
			coverage: func(p listDatabasesOutcomePayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[listCollectionsReplyPayload]{
			runner:   surface.EvidenceListCollectionsReply,
			payloads: listCollectionsReplyPayloadsBySurface(),
			label:    func(p listCollectionsReplyPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p listCollectionsReplyPayload) {
				if p.cmd == nil || !p.evidenceCase.Valid() {
					t.Fatalf("%s: incomplete listCollections reply payload %#v", describeSurface(row), p)
				}
			},
			coverage: func(p listCollectionsReplyPayload) any { return p.evidenceCase },
			expected: rowCases,
		},
		payloadChecker[renameCommandReplyPayload]{
			runner:   surface.EvidenceRenameCommandReply,
			payloads: renameCommandReplyPayloadsBySurface(),
			label:    func(p renameCommandReplyPayload) string { return p.label },
			coverage: func(p renameCommandReplyPayload) any { return p.state },
			expected: func(surface.Guarantee) []any { return renameStateKeys() },
		},
		payloadChecker[cursorBatchPayload]{
			runner:   surface.EvidenceCursorBatch,
			payloads: cursorBatchPayloadsBySurface(),
			label:    func(p cursorBatchPayload) string { return p.label },
			valid: func(t *testing.T, row surface.Guarantee, p cursorBatchPayload) {
				if p.want.batchField == "" || p.want.docs < 0 {
					t.Fatalf("%s: incomplete cursor batch payload %#v", describeSurface(row), p)
				}
				switch p.setup {
				case cursorBatchSetupInitial:
					if p.cmd == nil || p.getMoreCmd != nil || p.want.batchField != "firstBatch" {
						t.Fatalf("%s: initial cursor batch payload has incompatible shape: %#v", describeSurface(row), p)
					}
				case cursorBatchSetupOpenFindCursor:
					if p.cmd != nil || p.getMoreCmd == nil || p.want.batchField != "nextBatch" {
						t.Fatalf("%s: getMore cursor batch payload has incompatible shape: %#v", describeSurface(row), p)
					}
				default:
					t.Fatalf("%s: unknown cursor batch setup %q", describeSurface(row), p.setup)
				}
			},
		},
	}
}

// TestSurfacePayloadsMatchDeclaredRows replaces the ~12 per-runner *PayloadsMatchDeclaredSurfaceRows
// clones with one generic driver over surfaceCheckers (docs/design/surface.md §8.1). Each checker validates
// its runner's rows-vs-payloads agreement once; the per-runner shape and coverage differences are data.
func TestSurfacePayloadsMatchDeclaredRows(t *testing.T) {
	rows := allSurfaceGuarantees()
	seen := map[surface.EvidenceRunner]bool{}
	for _, c := range surfaceCheckers() {
		if seen[c.name()] {
			t.Fatalf("duplicate surface checker for runner %q", c.name())
		}
		seen[c.name()] = true
		t.Run(string(c.name()), func(t *testing.T) {
			c.checkRows(t, rows)
		})
	}
}

// nonPayloadRunners are the surface.Runners tokens NOT driven by a payload registry. exprParity is
// spine-region-driven (checked by the region cover-declared-rows tests), so it has neither a payloadChecker
// nor a payloadExecutor.
var nonPayloadRunners = map[surface.EvidenceRunner]bool{
	surface.EvidenceExprParity:          true,
	surface.EvidenceExprEvalError:       true, // spine-region-driven: the error region's both-reject probe in TestDiffRegions
	surface.EvidenceExprTree:            true, // evidenced by the genExpr tree differential (addExprTreeRegionEvidence)
	surface.EvidenceExprRand:            true, // evidenced by the $rand contract tests (addExprRandEvidence)
	surface.EvidenceQueryTree:           true, // evidenced by the genFilter matcher-tree differential (addQueryTreeRegionEvidence)
	surface.EvidenceSampleRate:          true, // evidenced by the $sampleRate contract tests (addSampleRateEvidence)
	surface.EvidenceCommandDifferential: true, // evidenced by command differentials (addCommandDifferentialEvidence)
	surface.EvidenceStageDifferential:   true, // evidenced by stage differentials (addStageDifferentialEvidence)
}

// assertRunnerBijection pins the RunnerDef↔runner bijection (docs/design/surface.md §8): every payload
// runner — every surface.Runners token except the non-payload ones — is registered exactly once, and every
// registered token is a declared payload runner. Collapsing the ~12 per-runner clones into one registry
// means a runner accidentally dropped from the registry would otherwise vanish silently (the old world had
// one named test per runner, so a deletion was visible); this is the net that restores that signal. It is
// shared by the hermetic checker registry and the conformance executor registry.
func assertRunnerBijection(t *testing.T, kind string, registered []surface.EvidenceRunner) {
	t.Helper()
	count := map[surface.EvidenceRunner]int{}
	for _, name := range registered {
		if _, ok := surface.Runners[name]; !ok {
			t.Fatalf("%s names unknown runner %q (not in surface.Runners)", kind, name)
		}
		if nonPayloadRunners[name] {
			t.Fatalf("%s registered for non-payload runner %q", kind, name)
		}
		count[name]++
	}
	for name := range surface.Runners {
		if nonPayloadRunners[name] {
			continue
		}
		if count[name] != 1 {
			t.Fatalf("payload runner %q has %d %s(s); want exactly 1", name, count[name], kind)
		}
	}
}

// TestSurfaceCheckerRunnerBijection pins that every payload runner has exactly one hermetic checker.
func TestSurfaceCheckerRunnerBijection(t *testing.T) {
	var names []surface.EvidenceRunner
	for _, c := range surfaceCheckers() {
		names = append(names, c.name())
	}
	assertRunnerBijection(t, "checker", names)
}
