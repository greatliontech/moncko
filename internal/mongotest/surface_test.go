package mongotest

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/greatliontech/moncko/internal/command"
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/pipeline"
	"github.com/greatliontech/moncko/internal/query"
	"github.com/greatliontech/moncko/internal/surface"
)

func TestSurfaceGuaranteesHaveEvidence(t *testing.T) {
	rows := allSurfaceGuarantees()
	evidence := surfaceEvidence()
	boundedPaths := surfaceBoundedDoublePaths()
	seen := map[string]surface.Guarantee{}
	for _, row := range rows {
		if row.Atom.Family == "" || row.Atom.Name == "" || row.Region == "" {
			t.Fatalf("incomplete surface guarantee row: %#v", row)
		}
		if !row.Expectation.Valid() {
			t.Fatalf("%s: invalid expectation %q", describeSurface(row), row.Expectation)
		}
		if !row.Compare.Valid() {
			t.Fatalf("%s: invalid compare mode %q", describeSurface(row), row.Compare)
		}
		if !row.Oracle.Valid() {
			t.Fatalf("%s: invalid oracle posture %q", describeSurface(row), row.Oracle)
		}
		if !row.Placement.Valid() {
			t.Fatalf("%s: invalid placement %q", describeSurface(row), row.Placement)
		}
		if !row.Evidence.Valid() {
			t.Fatalf("%s: invalid evidence binding %#v", describeSurface(row), row.Evidence)
		}
		if !row.RunnerConsistent() {
			t.Fatalf("%s: row shape inconsistent with runner %q contract", describeSurface(row), row.Evidence.Runner)
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, evidenceCase := range row.Evidence.Cases {
			if seenCases[evidenceCase] {
				t.Fatalf("%s: duplicate evidence case %q", describeSurface(row), evidenceCase)
			}
			seenCases[evidenceCase] = true
		}
		if row.Issue != "" && !strings.HasPrefix(row.Issue, "docs/issues/") {
			t.Fatalf("%s: issue note must be a docs/issues path, got %q", describeSurface(row), row.Issue)
		}
		if prev, ok := seen[row.Key()]; ok {
			t.Fatalf("duplicate surface guarantee key %s:\nfirst=%s\nsecond=%s", row.Key(), describeSurface(prev), describeSurface(row))
		}
		seen[row.Key()] = row
		if len(evidence[row.Key()]) == 0 {
			t.Fatalf("%s: missing executable evidence", describeSurface(row))
		}
		if row.Compare == surface.CompareBoundedDoubleApprox {
			paths := boundedPaths[row.Key()]
			if len(paths) == 0 {
				t.Fatalf("%s: missing bounded double approximation paths", describeSurface(row))
			}
			for _, path := range paths {
				if path == "" || strings.Contains(path, ".") || strings.Contains(path, "[]") {
					t.Fatalf("%s: invalid bounded double approximation path %q", describeSurface(row), path)
				}
			}
		}
	}
	for key, ev := range evidence {
		if _, ok := seen[key]; !ok {
			t.Fatalf("stale surface evidence %q -> %v", key, ev)
		}
	}
	for key, paths := range boundedPaths {
		row, ok := seen[key]
		if !ok {
			t.Fatalf("stale bounded double approximation paths %q -> %v", key, paths)
		}
		if row.Compare != surface.CompareBoundedDoubleApprox {
			t.Fatalf("bounded double approximation paths declared for non-bounded row %s -> %v", describeSurface(row), paths)
		}
	}
}

func TestFailLoudPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range failLoudSurfaceGuarantees() {
		if row.Expectation != surface.ExpectationFailLoud || row.Compare != surface.CompareOracleOKMonckoUnsupported || row.Oracle != surface.OracleStandaloneOK {
			t.Fatalf("%s: incompatible fail-loud evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := failLoudPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("fail-loud payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty fail-loud payload list", describeSurface(row))
		}
		for _, payload := range payloads {
			if payload.label == "" || payload.cmd == nil {
				t.Fatalf("%s: incomplete fail-loud payload %#v", describeSurface(row), payload)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing fail-loud payload", describeSurface(row))
		}
	}
}

func TestCommandErrorPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range commandErrorSurfaceGuarantees() {
		if row.Expectation != surface.ExpectationError || row.Compare != surface.CompareErrorCode || row.Oracle != surface.OracleStandaloneRejects || row.Placement != surface.PlacementCommandError {
			t.Fatalf("%s: incompatible command error evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := commandErrorPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("command error payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty command error payload list", describeSurface(row))
		}
		for _, payload := range payloads {
			if payload.label == "" {
				t.Fatalf("%s: command error payload missing label: %#v", describeSurface(row), payload)
			}
			switch payload.setup {
			case commandErrorSetupNone, commandErrorSetupSeed:
				if payload.cmd == nil || payload.getMoreCmd != nil {
					t.Fatalf("%s: command error payload has incompatible command shape: %#v", describeSurface(row), payload)
				}
			case commandErrorSetupCursor:
				if payload.cmd != nil || payload.getMoreCmd == nil {
					t.Fatalf("%s: cursor command error payload has incompatible command shape: %#v", describeSurface(row), payload)
				}
			default:
				t.Fatalf("%s: unknown command error setup %q", describeSurface(row), payload.setup)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing command error payload", describeSurface(row))
		}
	}
}

func TestLenientCommandOutcomePayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range lenientCommandOutcomeSurfaceGuarantees() {
		if !isLenientCommandOutcomeSurface(row) {
			t.Fatalf("%s: incompatible lenient command outcome evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := lenientCommandOutcomePayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("lenient command outcome payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty lenient command outcome payload list", describeSurface(row))
		}
		for _, payload := range payloads {
			if payload.label == "" || payload.cmd == nil {
				t.Fatalf("%s: incomplete lenient command outcome payload %#v", describeSurface(row), payload)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing lenient command outcome payload", describeSurface(row))
		}
	}
}

func TestStageParseErrorPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range stageParseErrorSurfaceGuarantees() {
		if !isStageParseErrorSurface(row) {
			t.Fatalf("%s: incompatible stage parse error evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := stageParseErrorPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("stage parse error payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty stage parse error payload list", describeSurface(row))
		}
		wantCases, ok := stageParseErrorExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing stage parse expected code", describeSurface(row))
		}
		if _, ok := stageParseErrorExpectedCode(row); !ok {
			t.Fatalf("%s: missing stage parse expected code", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || len(payload.pipeline) == 0 || !payload.evidenceCase.Valid() || payload.expectedCode == 0 {
				t.Fatalf("%s: incomplete stage parse error payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected stage parse evidence case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate stage parse evidence case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing stage parse evidence case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing stage parse error payload", describeSurface(row))
		}
	}
}

func TestMetaParseErrorPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range metaParseErrorSurfaceGuarantees() {
		if !isMetaParseErrorSurface(row) {
			t.Fatalf("%s: incompatible meta parse error evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := metaParseErrorPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("meta parse error payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty meta parse error payload list", describeSurface(row))
		}
		wantCases, ok := metaParseErrorExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing meta parse error case contract", describeSurface(row))
		}
		if _, ok := metaParseErrorExpectedCode(row); !ok {
			t.Fatalf("%s: missing meta parse expected code", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete meta parse error payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected meta parse evidence case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate meta parse evidence case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing meta parse evidence case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing meta parse error payload", describeSurface(row))
		}
	}
}

func TestCreateCommandReplyPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range createCommandReplySurfaceGuarantees() {
		if !isCreateCommandReplySurface(row) {
			t.Fatalf("%s: incompatible create command reply evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := createCommandReplyPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("create command reply payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty create command reply payload list", describeSurface(row))
		}
		wantCases, ok := createCommandReplyExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing create command reply case contract", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete create command reply payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected create command reply case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate create command reply case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing create command reply case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing create command reply payload", describeSurface(row))
		}
	}
}

func TestDropCommandReplyPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range dropCommandReplySurfaceGuarantees() {
		if !isDropCommandReplySurface(row) {
			t.Fatalf("%s: incompatible drop command reply evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := dropCommandReplyPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("drop command reply payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty drop command reply payload list", describeSurface(row))
		}
		wantCases, ok := dropCommandReplyExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing drop command reply case contract", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete drop command reply payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected drop command reply case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate drop command reply case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing drop command reply case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing drop command reply payload", describeSurface(row))
		}
	}
}

func TestDropDatabaseOutcomePayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range dropDatabaseOutcomeSurfaceGuarantees() {
		if !isDropDatabaseOutcomeSurface(row) {
			t.Fatalf("%s: incompatible dropDatabase outcome evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := dropDatabaseOutcomePayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("dropDatabase outcome payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty dropDatabase outcome payload list", describeSurface(row))
		}
		wantCases, ok := dropDatabaseOutcomeExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing dropDatabase outcome case contract", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete dropDatabase outcome payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected dropDatabase outcome case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate dropDatabase outcome case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing dropDatabase outcome case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing dropDatabase outcome payload", describeSurface(row))
		}
	}
}

func TestListDatabasesOutcomePayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range listDatabasesOutcomeSurfaceGuarantees() {
		if !isListDatabasesOutcomeSurface(row) {
			t.Fatalf("%s: incompatible listDatabases outcome evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := listDatabasesOutcomePayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("listDatabases outcome payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty listDatabases outcome payload list", describeSurface(row))
		}
		wantCases, ok := listDatabasesOutcomeExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing listDatabases outcome case contract", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete listDatabases outcome payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected listDatabases outcome case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate listDatabases outcome case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing listDatabases outcome case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing listDatabases outcome payload", describeSurface(row))
		}
	}
}

func TestListCollectionsReplyPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range listCollectionsReplySurfaceGuarantees() {
		if !isListCollectionsReplySurface(row) {
			t.Fatalf("%s: incompatible listCollections reply evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := listCollectionsReplyPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("listCollections reply payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty listCollections reply payload list", describeSurface(row))
		}
		wantCases, ok := listCollectionsReplyExpectedCases(row)
		if !ok {
			t.Fatalf("%s: missing listCollections reply case contract", describeSurface(row))
		}
		seenCases := map[surface.EvidenceCase]bool{}
		for _, payload := range payloads {
			if payload.label == "" || payload.cmd == nil || !payload.evidenceCase.Valid() {
				t.Fatalf("%s: incomplete listCollections reply payload %#v", describeSurface(row), payload)
			}
			if !wantCases[payload.evidenceCase] {
				t.Fatalf("%s: unexpected listCollections reply case %q", describeSurface(row), payload.evidenceCase)
			}
			if seenCases[payload.evidenceCase] {
				t.Fatalf("%s: duplicate listCollections reply case %q", describeSurface(row), payload.evidenceCase)
			}
			seenCases[payload.evidenceCase] = true
		}
		for evidenceCase := range wantCases {
			if !seenCases[evidenceCase] {
				t.Fatalf("%s: missing listCollections reply case %q", describeSurface(row), evidenceCase)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing listCollections reply payload", describeSurface(row))
		}
	}
}

func TestRenameCommandReplyPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range renameCommandReplySurfaceGuarantees() {
		if !isRenameCommandReplySurface(row) {
			t.Fatalf("%s: incompatible rename command reply evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := renameCommandReplyPayloadsBySurface()
	expectedStates := renameCommandReplyExpectedStates()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("rename command reply payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty rename command reply payload list", describeSurface(row))
		}
		if _, ok := renameCommandReplyExpectedCases(row); !ok {
			t.Fatalf("%s: missing rename command reply case contract", describeSurface(row))
		}
		seenStates := map[renameCommandReplyState]bool{}
		for _, payload := range payloads {
			if payload.label == "" {
				t.Fatalf("%s: incomplete rename command reply payload %#v", describeSurface(row), payload)
			}
			if !expectedStates[payload.state] {
				t.Fatalf("%s: unexpected rename command reply state %#v", describeSurface(row), payload.state)
			}
			if seenStates[payload.state] {
				t.Fatalf("%s: duplicate rename command reply state %#v", describeSurface(row), payload.state)
			}
			seenStates[payload.state] = true
		}
		for state := range expectedStates {
			if !seenStates[state] {
				t.Fatalf("%s: missing rename command reply state %#v", describeSurface(row), state)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing rename command reply payload", describeSurface(row))
		}
	}
}

func TestCursorBatchPayloadsMatchDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range cursorBatchSurfaceGuarantees() {
		if row.Expectation != surface.ExpectationParity || row.Compare != surface.CompareByteExact || row.Oracle != surface.OracleStandaloneOK || row.Placement != surface.PlacementCursorReply {
			t.Fatalf("%s: incompatible cursor batch evidence binding", describeSurface(row))
		}
		declared[row.Key()] = row
	}
	payloadsByKey := cursorBatchPayloadsBySurface()
	for key, payloads := range payloadsByKey {
		row, ok := declared[key]
		if !ok {
			t.Fatalf("cursor batch payloads for undeclared surface row %q -> %v", key, payloads)
		}
		if len(payloads) == 0 {
			t.Fatalf("%s: empty cursor batch payload list", describeSurface(row))
		}
		for _, payload := range payloads {
			if payload.label == "" || payload.want.batchField == "" || payload.want.docs < 0 {
				t.Fatalf("%s: incomplete cursor batch payload %#v", describeSurface(row), payload)
			}
			switch payload.setup {
			case cursorBatchSetupInitial:
				if payload.cmd == nil || payload.getMoreCmd != nil || payload.want.batchField != "firstBatch" {
					t.Fatalf("%s: initial cursor batch payload has incompatible shape: %#v", describeSurface(row), payload)
				}
			case cursorBatchSetupOpenFindCursor:
				if payload.cmd != nil || payload.getMoreCmd == nil || payload.want.batchField != "nextBatch" {
					t.Fatalf("%s: getMore cursor batch payload has incompatible shape: %#v", describeSurface(row), payload)
				}
			default:
				t.Fatalf("%s: unknown cursor batch setup %q", describeSurface(row), payload.setup)
			}
		}
	}
	for key, row := range declared {
		if len(payloadsByKey[key]) == 0 {
			t.Fatalf("%s: missing cursor batch payload", describeSurface(row))
		}
	}
}

func TestExprParityEvidenceMatchesDeclaredSurfaceRows(t *testing.T) {
	declared := map[string]surface.Guarantee{}
	for _, row := range allSurfaceGuarantees() {
		declared[row.Key()] = row
	}
	covered := map[string]string{}
	for _, spec := range exprParityEvidenceSpecs {
		if spec.label == "" || spec.region == "" || spec.compare == "" || len(spec.ops) == 0 {
			t.Fatalf("incomplete expr parity evidence spec: %#v", spec)
		}
		seenOps := map[string]bool{}
		for _, op := range spec.ops {
			if seenOps[op] {
				t.Fatalf("%s: duplicate expr op %q", spec.label, op)
			}
			seenOps[op] = true
			key := evidenceKey(surface.FamilyExpr, op, spec.region)
			row, ok := declared[key]
			if !ok {
				t.Fatalf("%s: expr parity evidence for undeclared row %q", spec.label, key)
			}
			if row.Evidence.Runner != surface.EvidenceExprParity || row.Expectation != surface.ExpectationParity || row.Compare != spec.compare || row.Oracle != surface.OracleStandaloneOK || row.Placement != surface.PlacementEvalTime {
				t.Fatalf("%s: row has incompatible guarantee: %s", spec.label, describeSurface(row))
			}
			if prev := covered[key]; prev != "" {
				t.Fatalf("expr parity row %s covered by both %s and %s", describeSurface(row), prev, spec.label)
			}
			covered[key] = spec.label
		}
	}
	for _, row := range allSurfaceGuarantees() {
		if row.Evidence.Runner != surface.EvidenceExprParity {
			continue
		}
		if covered[row.Key()] == "" {
			t.Fatalf("%s: missing expr parity evidence spec", describeSurface(row))
		}
	}
}

func allSurfaceGuarantees() []surface.Guarantee {
	var rows []surface.Guarantee
	for _, fn := range []func() []surface.Guarantee{
		command.SurfaceGuarantees,
		query.SurfaceGuarantees,
		expr.SurfaceGuarantees,
		pipeline.SurfaceGuarantees,
	} {
		rows = append(rows, fn()...)
	}
	return rows
}

func failLoudSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceFailLoud)
}

func commandErrorSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceCommandError)
}

func lenientCommandOutcomeSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceLenientCommandOutcome)
}

func stageParseErrorSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceStageParseError)
}

func metaParseErrorSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceMetaParseError)
}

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

func isStageParseErrorSurface(row surface.Guarantee) bool {
	if row.Evidence.Runner != surface.EvidenceStageParseError || row.Atom.Family != surface.FamilyStage || row.Expectation != surface.ExpectationError || row.Compare != surface.CompareErrorCode || row.Oracle != surface.OracleStandaloneRejects || row.Placement != surface.PlacementParseTime {
		return false
	}
	_, ok := stageParseErrorExpectedCases(row)
	return ok
}

func isLenientCommandOutcomeSurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceLenientCommandOutcome && row.Atom.Family == surface.FamilyCommand && (row.Atom.Name == "hello" || row.Atom.Name == "ismaster") && row.Region == "unknown top-level field tolerated" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareCommandOutcome && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) == 0
}

func stageParseErrorExpectedCode(row surface.Guarantee) (mongoerr.Code, bool) {
	cases, ok := stageParseErrorExpectedCases(row)
	if !ok || len(cases) != 1 {
		return 0, false
	}
	for evidenceCase := range cases {
		switch evidenceCase {
		case surface.EvidenceCaseSortEmptySpec:
			return mongoerr.CodeSortStageEmpty, true
		case surface.EvidenceCaseSortDuplicateKey:
			return mongoerr.CodeSortKeyDuplicate, true
		case surface.EvidenceCaseProjectExpressionLookingSubprojection:
			return mongoerr.CodeFieldPathDollar, true
		case surface.EvidenceCaseOutNonFinalPosition:
			return mongoerr.CodeStageLastOnly, true
		case surface.EvidenceCaseOutSpecType:
			return mongoerr.CodeOutSpecType, true
		case surface.EvidenceCaseOutObjectMissingDB:
			return mongoerr.CodeIDLFailedToParse, true
		case surface.EvidenceCaseOutObjectUnknownField:
			return mongoerr.CodeIDLUnknownField, true
		case surface.EvidenceCaseMergeNonFinalPosition:
			return mongoerr.CodeStageLastOnly, true
		case surface.EvidenceCaseMergeObjectUnknownField:
			return mongoerr.CodeIDLUnknownField, true
		case surface.EvidenceCaseMergeSpecType:
			return mongoerr.CodeTypeMismatch, true
		case surface.EvidenceCaseMergeEmptyStringTarget:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeIntoCollEmpty:
			return mongoerr.CodeMergeIntoCollEmpty, true
		case surface.EvidenceCaseMergeObjectMissingInto:
			return mongoerr.CodeIDLFailedToParse, true
		case surface.EvidenceCaseMergeOnType:
			return mongoerr.CodeMergeOnType, true
		case surface.EvidenceCaseMergeOnElementType:
			return mongoerr.CodeMergeOnElem, true
		case surface.EvidenceCaseMergeOnEmptyArray:
			return mongoerr.CodeMergeOnEmpty, true
		case surface.EvidenceCaseMergeOnDuplicateField:
			return mongoerr.CodeMergeOnDuplicate, true
		case surface.EvidenceCaseMergeOnEmptyFieldPath:
			return mongoerr.CodeFieldPathEmptyPath, true
		case surface.EvidenceCaseMergeOnTrailingDotFieldPath:
			return mongoerr.CodeFieldPathEndDot, true
		case surface.EvidenceCaseMergeWhenMatchedType:
			return mongoerr.CodeMergeWhenMatchedType, true
		case surface.EvidenceCaseMergeWhenMatchedInvalidMode:
			return mongoerr.CodeBadValue, true
		case surface.EvidenceCaseMergeWhenNotMatchedInvalidMode:
			return mongoerr.CodeBadValue, true
		case surface.EvidenceCaseMergeLetWithoutPipeline:
			return mongoerr.CodeMergeLetNonPipeline, true
		case surface.EvidenceCaseMergeLetReservedNew:
			return mongoerr.CodeMergeLetReservedNew, true
		case surface.EvidenceCaseMergeOnFieldPathTooDeep:
			return mongoerr.CodeOverflow, true
		case surface.EvidenceCaseMergeOnAllowedDollarMissingIndex:
			return mongoerr.CodeMergeOnNoIndex, true
		case surface.EvidenceCaseMergeWhenMatchedPipelineElementType:
			return mongoerr.CodeTypeMismatch, true
		case surface.EvidenceCaseMergeWhenMatchedPipelineEmptyStage:
			return mongoerr.CodeLiteStageOneField, true
		case surface.EvidenceCaseMergeWhenMatchedPipelineMultiField:
			return mongoerr.CodeLiteStageOneField, true
		case surface.EvidenceCaseMergeWhenMatchedPipelineUnknownStage:
			return mongoerr.CodeUnknownStage, true
		case surface.EvidenceCaseMergeWhenMatchedLookupSpecType:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedLookupCollectionless:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedLookupEmptyFrom:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeWhenMatchedLookupObjectFrom:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedUnionWithSpecType:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedUnionWithCollectionless:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedFacetNestedLookup:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedGraphLookupFromType:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedGraphLookupEmptyFrom:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeWhenMatchedGraphLookupObjectFrom:
			return mongoerr.CodeFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedOutEmptyTarget:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeWhenMatchedOutObjectEmptyColl:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeWhenMatchedMergeEmptyTarget:
			return mongoerr.CodeInvalidNamespace, true
		case surface.EvidenceCaseMergeWhenMatchedMergeObjectEmptyTarget:
			return mongoerr.CodeMergeIntoEmpty, true
		case surface.EvidenceCaseMergeWhenMatchedMergeOnType:
			return mongoerr.CodeMergeOnType, true
		case surface.EvidenceCaseMergeWhenMatchedMergeLetType:
			return mongoerr.CodeTypeMismatch, true
		case surface.EvidenceCaseMergeWhenMatchedMergeVersionEmpty:
			return mongoerr.CodeIDLFailedToParse, true
		case surface.EvidenceCaseMergeWhenMatchedMergeInnerPipelineElement:
			return mongoerr.CodeTypeMismatch, true
		case surface.EvidenceCaseMergeWhenMatchedPipelineBeforeOn:
			return mongoerr.CodeTypeMismatch, true
		case surface.EvidenceCaseMergeFailDiscardCombo:
			return mongoerr.CodeMergeModeCombo, true
		}
	}
	return 0, false
}

func stageParseErrorExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if row.Evidence.Runner != surface.EvidenceStageParseError || len(row.Evidence.Cases) == 0 {
		return nil, false
	}
	return evidenceCaseSet(row.Evidence.Cases), true
}

func isMetaParseErrorSurface(row surface.Guarantee) bool {
	if row.Evidence.Runner != surface.EvidenceMetaParseError || row.Atom.Family != surface.FamilyExpr || row.Atom.Name != "$meta" || row.Expectation != surface.ExpectationError || row.Compare != surface.CompareErrorCode || row.Oracle != surface.OracleStandaloneRejects || row.Placement != surface.PlacementParseTime {
		return false
	}
	_, ok := metaParseErrorExpectedCases(row)
	return ok
}

func metaParseErrorExpectedCode(row surface.Guarantee) (mongoerr.Code, bool) {
	cases, ok := metaParseErrorExpectedCases(row)
	if !ok || len(cases) != 1 {
		return 0, false
	}
	for evidenceCase := range cases {
		switch evidenceCase {
		case surface.EvidenceCaseMetaNonString:
			return mongoerr.CodeMetaNonString, true
		case surface.EvidenceCaseMetaUnknownName:
			return mongoerr.CodeMetaUnknown, true
		case surface.EvidenceCaseMetaScoreFeatureFlag, surface.EvidenceCaseMetaScoreDetailsFeatureFlag:
			return mongoerr.CodeFailedToParse, true
		}
	}
	return 0, false
}

func metaParseErrorExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if row.Evidence.Runner != surface.EvidenceMetaParseError || len(row.Evidence.Cases) == 0 {
		return nil, false
	}
	return evidenceCaseSet(row.Evidence.Cases), true
}

func dropCommandReplySurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceDropCommandReply)
}

func dropDatabaseOutcomeSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceDropDatabaseOutcome)
}

func listDatabasesOutcomeSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceListDatabasesOutcome)
}

func createCommandReplySurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceCreateCommandReply)
}

func listCollectionsReplySurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceListCollectionsReply)
}

func renameCommandReplySurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceRenameCommandReply)
}

func isCreateCommandReplySurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceCreateCommandReply && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "create" && row.Region == "target states byte-exact ok reply" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareByteExact && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) > 0
}

func createCommandReplyExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isCreateCommandReplySurface(row) {
		return nil, false
	}
	want := map[surface.EvidenceCase]bool{
		surface.EvidenceCaseAbsent:   true,
		surface.EvidenceCaseEmpty:    true,
		surface.EvidenceCaseWithDocs: true,
	}
	got := evidenceCaseSet(row.Evidence.Cases)
	if len(row.Evidence.Cases) != len(want) {
		return nil, false
	}
	for evidenceCase := range want {
		if !got[evidenceCase] {
			return nil, false
		}
	}
	return want, true
}

func isDropCommandReplySurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceDropCommandReply && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "drop" && row.Region == "target states ns/nIndexesWas reply and empty post-state" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareByteExact && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) > 0
}

func dropCommandReplyExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isDropCommandReplySurface(row) {
		return nil, false
	}
	return evidenceCaseSet(row.Evidence.Cases), true
}

func isDropDatabaseOutcomeSurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceDropDatabaseOutcome && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "dropdatabase" && row.Region == "database states command outcome and empty seeded collections" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareCommandOutcome && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) > 0
}

func dropDatabaseOutcomeExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isDropDatabaseOutcomeSurface(row) {
		return nil, false
	}
	want := map[surface.EvidenceCase]bool{
		surface.EvidenceCaseDropDatabaseSingleCollection:    true,
		surface.EvidenceCaseDropDatabaseMultipleCollections: true,
		surface.EvidenceCaseDropDatabaseAbsent:              true,
		surface.EvidenceCaseDropDatabaseRedrop:              true,
	}
	got := evidenceCaseSet(row.Evidence.Cases)
	if len(row.Evidence.Cases) != len(want) {
		return nil, false
	}
	for evidenceCase := range want {
		if !got[evidenceCase] {
			return nil, false
		}
	}
	return want, true
}

func isListDatabasesOutcomeSurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceListDatabasesOutcome && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "listdatabases" && row.Region == "nameOnly/full command outcome and required/absent name membership" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareCommandOutcome && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) > 0
}

func listDatabasesOutcomeExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isListDatabasesOutcomeSurface(row) {
		return nil, false
	}
	want := map[surface.EvidenceCase]bool{
		surface.EvidenceCaseListDatabasesNameOnly: true,
		surface.EvidenceCaseListDatabasesFull:     true,
	}
	got := evidenceCaseSet(row.Evidence.Cases)
	if len(row.Evidence.Cases) != len(want) {
		return nil, false
	}
	for evidenceCase := range want {
		if !got[evidenceCase] {
			return nil, false
		}
	}
	return want, true
}

func isListCollectionsReplySurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceListCollectionsReply && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "listcollections" && row.Region == "full/nameOnly/filter collection name set" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareLogicalSet && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCursorReply && len(row.Evidence.Cases) > 0
}

func listCollectionsReplyExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isListCollectionsReplySurface(row) {
		return nil, false
	}
	want := map[surface.EvidenceCase]bool{
		surface.EvidenceCaseListCollectionsFull:              true,
		surface.EvidenceCaseListCollectionsNameOnly:          true,
		surface.EvidenceCaseListCollectionsNameFilter:        true,
		surface.EvidenceCaseListCollectionsNameFilterNoMatch: true,
	}
	got := evidenceCaseSet(row.Evidence.Cases)
	if len(row.Evidence.Cases) != len(want) {
		return nil, false
	}
	for evidenceCase := range want {
		if !got[evidenceCase] {
			return nil, false
		}
	}
	return want, true
}

func isRenameCommandReplySurface(row surface.Guarantee) bool {
	return row.Evidence.Runner == surface.EvidenceRenameCommandReply && row.Atom.Family == surface.FamilyCommand && row.Atom.Name == "renamecollection" && row.Region == "state matrix ok/code reply and byte-exact post-state" && row.Expectation == surface.ExpectationParity && row.Compare == surface.CompareByteExact && row.Oracle == surface.OracleStandaloneOK && row.Placement == surface.PlacementCommandReply && len(row.Evidence.Cases) > 0
}

func renameCommandReplyExpectedCases(row surface.Guarantee) (map[surface.EvidenceCase]bool, bool) {
	if !isRenameCommandReplySurface(row) {
		return nil, false
	}
	want := map[surface.EvidenceCase]bool{surface.EvidenceCaseRenameStateMatrix: true}
	got := evidenceCaseSet(row.Evidence.Cases)
	if len(row.Evidence.Cases) != len(want) {
		return nil, false
	}
	for evidenceCase := range want {
		if !got[evidenceCase] {
			return nil, false
		}
	}
	return want, true
}

func renameCommandReplyExpectedStates() map[renameCommandReplyState]bool {
	states := map[renameCommandReplyState]bool{}
	for _, srcExists := range []bool{false, true} {
		for _, dstExists := range []bool{false, true} {
			for _, sameNS := range []bool{false, true} {
				for _, dropTarget := range []bool{false, true} {
					if sameNS && dstExists != srcExists {
						continue
					}
					states[renameCommandReplyState{srcExists: srcExists, dstExists: dstExists, sameNS: sameNS, dropTarget: dropTarget}] = true
				}
			}
		}
	}
	return states
}

func cursorBatchSurfaceGuarantees() []surface.Guarantee {
	return surfaceGuaranteesByEvidenceRunner(surface.EvidenceCursorBatch)
}

func describeSurface(g surface.Guarantee) string {
	return fmt.Sprintf("%s:%s region=%q expectation=%s compare=%s evidence-key=%q", g.Atom.Family, g.Atom.Name, g.Region, g.Expectation, g.Compare, g.Key())
}

func surfaceEvidence() map[string][]string {
	m := map[string][]string{}
	addFailLoudFixtureEvidence(m)
	addCommandErrorEvidence(m)
	addLenientCommandOutcomeEvidence(m)
	addStageParseErrorEvidence(m)
	addMetaParseErrorEvidence(m)
	addCreateCommandReplyEvidence(m)
	addDropCommandReplyEvidence(m)
	addDropDatabaseOutcomeEvidence(m)
	addListDatabasesOutcomeEvidence(m)
	addListCollectionsReplyEvidence(m)
	addRenameCommandReplyEvidence(m)
	addCursorBatchEvidence(m)
	addExprParityEvidence(m)
	return m
}

func surfaceBoundedDoublePaths() map[string][]string {
	m := map[string][]string{}
	for _, spec := range exprParityEvidenceSpecs {
		if len(spec.boundedPaths) == 0 {
			continue
		}
		for _, op := range spec.ops {
			m[evidenceKey(surface.FamilyExpr, op, spec.region)] = append([]string(nil), spec.boundedPaths...)
		}
	}
	return m
}

func evidenceKey(family surface.Family, name, region string) string {
	return surface.Guarantee{Atom: surface.Atom{Family: family, Name: name}, Region: region}.Key()
}

func evidenceCaseSet(cases []surface.EvidenceCase) map[surface.EvidenceCase]bool {
	m := map[surface.EvidenceCase]bool{}
	for _, evidenceCase := range cases {
		m[evidenceCase] = true
	}
	return m
}

type exprParityEvidenceSpec struct {
	label        string
	ops          []string
	region       string
	compare      surface.Compare
	boundedPaths []string
}

var exprDecimalArithByteExactOps = []string{"$add", "$subtract", "$multiply", "$divide", "$mod"}
var exprExactMathOps = []string{"$abs", "$ceil", "$floor", "$sqrt"}
var exprTranscendentalOps = []string{"$exp", "$ln", "$log10", "$log", "$pow"}
var exprTrigOps = []string{
	"$sin", "$cos", "$tan", "$asin", "$acos", "$atan", "$atanh", "$acosh",
	"$sinh", "$cosh", "$tanh", "$asinh", "$atan2", "$degreesToRadians", "$radiansToDegrees",
}
var exprUnaryTrigOps = exprOpsExcept(exprTrigOps, "$atan2")

var exprParityEvidenceSpecs = []exprParityEvidenceSpec{
	{label: "TestDiffDecimalArithBytesRapid", ops: exprDecimalArithByteExactOps, region: "decimal+int/long", compare: surface.CompareByteExact},
	{label: "TestDiffMathExactRapid", ops: exprExactMathOps, region: "int/long/double", compare: surface.CompareLogicalOrdered},
	{label: "TestDiffDecimalMathRapid", ops: exprExactMathOps, region: "decimal", compare: surface.CompareByteExact},
	{label: "TestDiffMathRapid", ops: exprTranscendentalOps, region: "int/long/double", compare: surface.CompareBoundedDoubleApprox, boundedPaths: []string{"r"}},
	{label: "TestDiffTrigRapid", ops: exprTrigOps, region: "int/long/double", compare: surface.CompareBoundedDoubleApprox, boundedPaths: []string{"r"}},
}

func addExprParityEvidence(m map[string][]string) {
	for _, spec := range exprParityEvidenceSpecs {
		for _, op := range spec.ops {
			m[evidenceKey(surface.FamilyExpr, op, spec.region)] = append(m[evidenceKey(surface.FamilyExpr, op, spec.region)], spec.label)
		}
	}
}

func exprOpsExcept(ops []string, excluded string) []string {
	out := make([]string, 0, len(ops))
	for _, op := range ops {
		if op != excluded {
			out = append(out, op)
		}
	}
	return out
}
