package mongotest

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/greatliontech/moncko/internal/command"
	"github.com/greatliontech/moncko/internal/expr"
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
		if !validExpectation(row.Expectation) {
			t.Fatalf("%s: invalid expectation %q", describeSurface(row), row.Expectation)
		}
		if !validCompare(row.Compare) {
			t.Fatalf("%s: invalid compare mode %q", describeSurface(row), row.Compare)
		}
		if row.Oracle == "" || row.Placement == "" {
			t.Fatalf("%s: missing oracle/placement", describeSurface(row))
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
	var rows []surface.Guarantee
	for _, row := range allSurfaceGuarantees() {
		if row.Expectation == surface.ExpectationFailLoud && row.Compare == surface.CompareOracleOKMonckoUnsupported && row.Oracle == surface.OracleStandaloneOK {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Key() < rows[j].Key() })
	return rows
}

func validExpectation(v surface.Expectation) bool {
	switch v {
	case surface.ExpectationParity, surface.ExpectationFailLoud, surface.ExpectationError:
		return true
	default:
		return false
	}
}

func validCompare(v surface.Compare) bool {
	switch v {
	case surface.CompareByteExact, surface.CompareLogicalOrdered, surface.CompareLogicalSet,
		surface.CompareBoundedDoubleApprox, surface.CompareErrorCode, surface.CompareOracleOKMonckoUnsupported:
		return true
	default:
		return false
	}
}

func describeSurface(g surface.Guarantee) string {
	return fmt.Sprintf("%s:%s region=%q expectation=%s compare=%s evidence-key=%q", g.Atom.Family, g.Atom.Name, g.Region, g.Expectation, g.Compare, g.Key())
}

func surfaceEvidence() map[string][]string {
	m := map[string][]string{}
	addFailLoudFixtureEvidence(m)

	for _, op := range []string{"$add", "$subtract", "$multiply", "$divide", "$mod"} {
		m[evidenceKey(surface.FamilyExpr, op, "decimal+int/long")] = []string{"TestDiffDecimalArithBytesRapid"}
	}
	for _, op := range []string{"$abs", "$ceil", "$floor", "$sqrt"} {
		m[evidenceKey(surface.FamilyExpr, op, "int/long/double")] = []string{"TestDiffMathExactRapid"}
		m[evidenceKey(surface.FamilyExpr, op, "decimal")] = []string{"TestDiffDecimalMathRapid"}
	}
	for _, op := range []string{"$exp", "$ln", "$log10", "$log", "$pow"} {
		m[evidenceKey(surface.FamilyExpr, op, "int/long/double")] = []string{"TestDiffMathRapid"}
	}
	for _, op := range []string{
		"$sin", "$cos", "$tan", "$asin", "$acos", "$atan", "$atanh", "$acosh",
		"$sinh", "$cosh", "$tanh", "$asinh", "$atan2", "$degreesToRadians", "$radiansToDegrees",
	} {
		m[evidenceKey(surface.FamilyExpr, op, "int/long/double")] = []string{"TestDiffTrigRapid"}
	}
	return m
}

func surfaceBoundedDoublePaths() map[string][]string {
	m := map[string][]string{}
	for _, op := range []string{"$exp", "$ln", "$log10", "$log", "$pow"} {
		m[evidenceKey(surface.FamilyExpr, op, "int/long/double")] = []string{"r"}
	}
	for _, op := range []string{
		"$sin", "$cos", "$tan", "$asin", "$acos", "$atan", "$atanh", "$acosh",
		"$sinh", "$cosh", "$tanh", "$asinh", "$atan2", "$degreesToRadians", "$radiansToDegrees",
	} {
		m[evidenceKey(surface.FamilyExpr, op, "int/long/double")] = []string{"r"}
	}
	return m
}

func evidenceKey(family surface.Family, name, region string) string {
	return surface.Guarantee{Atom: surface.Atom{Family: family, Name: name}, Region: region}.Key()
}
