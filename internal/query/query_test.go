package query

import (
	"errors"
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestRecognizedUnimplementedQueryOperatorsAreLoud(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter bson.D
	}{
		{"path $geoNear", bson.D{{Key: "a", Value: bson.D{{Key: "$geoNear", Value: bson.D{}}}}}},
		{"path $within", bson.D{{Key: "a", Value: bson.D{{Key: "$within", Value: bson.D{}}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, tc.filter))
			assertQueryCode(t, err, mongoerr.CodeCommandNotSupported)
		})
	}
}

// TestAlwaysBooleanPredicates pins the $alwaysTrue/$alwaysFalse contract: $alwaysTrue matches every
// document and $alwaysFalse none, the sole accepted argument is a numeric equal to 1 (in any numeric
// type), and every other argument — value != 1, non-integral, or non-numeric — is FailedToParse at
// parse time (mongod parseAlwaysBoolean). The selection + error parity is also checked against the
// oracle by the matcher-tree differential (TestDiffFindRapid).
func TestAlwaysBooleanPredicates(t *testing.T) {
	doc := bson.D{{Key: "a", Value: int32(1)}}
	if !matchRawFilter(t, bson.D{{Key: "$alwaysTrue", Value: int32(1)}}, doc) {
		t.Error("$alwaysTrue: 1 must match every document")
	}
	if matchRawFilter(t, bson.D{{Key: "$alwaysFalse", Value: int32(1)}}, doc) {
		t.Error("$alwaysFalse: 1 must match no document")
	}
	// Accepted in any numeric type that equals the integer 1.
	for _, arg := range []any{int32(1), int64(1), 1.0} {
		if !matchRawFilter(t, bson.D{{Key: "$alwaysTrue", Value: arg}}, doc) {
			t.Errorf("$alwaysTrue with integral-1 arg %v (%T) must match", arg, arg)
		}
	}
	// Every other argument is FailedToParse (parse = validation, before any document is examined).
	for _, tc := range []struct {
		name string
		arg  any
	}{
		{"zero", int32(0)},
		{"two", int32(2)},
		{"nonintegral", 1.5},
		{"string", "x"},
		{"bool", true},
	} {
		t.Run("badarg/"+tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, bson.D{{Key: "$alwaysFalse", Value: tc.arg}}))
			assertQueryCode(t, err, mongoerr.CodeFailedToParse)
		})
	}
}

// TestSampleRatePredicate pins the $sampleRate parse contract: the boundaries are deterministic (p==0
// matches no document, p==1 every document), 0<p<1 parses as a probabilistic predicate, and out-of-range
// / NaN / non-numeric arguments are BadValue at parse time. It is top-level only — inside a field operator
// sub-document it is an unknown operator (BadValue), matching MongoDB 8.0's sub-document rejection. The
// probabilistic selection itself is non-deterministic, so it is verified against the oracle by the
// EvidenceSampleRate contract differential (TestDiffSampleRateRapid / TestDiffSampleRateNotFolded).
//
// The sub-document rejection is BadValue on both backends (moncko: unknown path operator via parseSub;
// mongod: unknown operator at a field sub-document, or a rejected sub-document operator inside $elemMatch).
func TestSampleRatePredicate(t *testing.T) {
	doc := bson.D{{Key: "a", Value: int32(1)}}
	if matchRawFilter(t, bson.D{{Key: "$sampleRate", Value: 0.0}}, doc) {
		t.Error("$sampleRate: 0.0 must match no document")
	}
	if !matchRawFilter(t, bson.D{{Key: "$sampleRate", Value: 1.0}}, doc) {
		t.Error("$sampleRate: 1.0 must match every document")
	}
	if matchRawFilter(t, bson.D{{Key: "$sampleRate", Value: int32(0)}}, doc) {
		t.Error("$sampleRate: int 0 must match no document")
	}
	if !matchRawFilter(t, bson.D{{Key: "$sampleRate", Value: int32(1)}}, doc) {
		t.Error("$sampleRate: int 1 must match every document")
	}
	if _, err := Parse(rawFilter(t, bson.D{{Key: "$sampleRate", Value: 0.5}})); err != nil {
		t.Errorf("$sampleRate: 0.5 must parse as a probabilistic predicate: %v", err)
	}
	for _, tc := range []struct {
		name string
		arg  any
	}{
		{"negative", -0.1},
		{"above-one", 1.5},
		{"two", int32(2)},
		{"nan", math.NaN()},
		{"string", "x"},
		{"bool", true},
	} {
		t.Run("badarg/"+tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, bson.D{{Key: "$sampleRate", Value: tc.arg}}))
			assertQueryCode(t, err, mongoerr.CodeBadValue)
		})
	}
	t.Run("sub-document-rejected", func(t *testing.T) {
		_, err := Parse(rawFilter(t, bson.D{{Key: "a", Value: bson.D{{Key: "$sampleRate", Value: 0.5}}}}))
		assertQueryCode(t, err, mongoerr.CodeBadValue)
	})
}

// TestSampleRateProbability pins the 0<p<1 desugaring ({$lt: [{$rand}, p]}): it must select with
// probability p. Parse once and evaluate many times (each Matches re-draws $rand); the observed rate must
// sit in a band around p — wide enough that a correct implementation effectively never flakes (~1e-11),
// tight enough to catch a wrong probability (a folded constant, 1-p, or a hardcoded value). This is the
// magnitude teeth the conformance not-folded property (proper-subset only) does not provide.
func TestSampleRateProbability(t *testing.T) {
	const (
		n  = 4000
		p  = 0.3
		lo = 0.25
		hi = 0.35
	)
	dr, err := bson.Marshal(bson.D{{Key: "a", Value: int32(1)}})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := value.FromRaw(bson.Raw(dr))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(rawFilter(t, bson.D{{Key: "$sampleRate", Value: p}}))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	matched := 0
	for range n {
		ok, err := m.Matches(doc, nil)
		if err != nil {
			t.Fatalf("match: %v", err)
		}
		if ok {
			matched++
		}
	}
	if rate := float64(matched) / n; rate < lo || rate > hi {
		t.Errorf("$sampleRate %v selected %d/%d (rate %.3f) — outside [%.2f,%.2f], the desugared probability looks wrong", p, matched, n, rate, lo, hi)
	}
}

func TestUnknownQueryOperatorsRemainBadValue(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter bson.D
	}{
		{"path", bson.D{{Key: "a", Value: bson.D{{Key: "$nosuch", Value: 1}}}}},
		{"top-level", bson.D{{Key: "$nosuch", Value: 1}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(rawFilter(t, tc.filter))
			assertQueryCode(t, err, mongoerr.CodeBadValue)
		})
	}
}

func rawFilter(t *testing.T, filter bson.D) bson.Raw {
	t.Helper()
	raw, err := bson.Marshal(filter)
	if err != nil {
		t.Fatal(err)
	}
	return bson.Raw(raw)
}

func assertQueryCode(t *testing.T, err error, code mongoerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %d", code)
	}
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongoerr.CommandError, got %T: %v", err, err)
	}
	if ce.Code != code {
		t.Fatalf("code = %d, want %d; err=%v", ce.Code, code, err)
	}
}
