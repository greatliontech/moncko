//go:build conformance

package conformance

import (
	"math"
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// --- $sampleRate: the probabilistic match predicate (EvidenceSampleRate). mongod (parseSampleRate)
// simplifies the boundaries — 0.0 matches no document, 1.0 every document (deterministic) — and desugars
// 0 < p < 1 to {$expr: {$lt: [{$rand: {}}, p]}}, a per-document non-deterministic selection. The contract
// differential (differential-core.md §4.2): a valid arg → a property, an invalid arg → cross-backend
// error-code equality. The boundaries and the invalid args are deterministic, so they ride byte-exact
// agreement; the interior is verified per backend (the selection never matches across backends). ---

// sampleRateArgs spans int32/int64/double (valid boundaries, valid interior, and the invalid kinds). It
// omits NumberDecimal deliberately: the argument coerces through value.CoerceToDouble, whose decimal→double
// leg is independently evidenced byte-exact (big.Rat RTNE = Intel bid128_to_binary64), so a decimal arg
// coerces identically to mongod's numberDouble() and adds no parity signal here.
var sampleRateArgs = []struct {
	arg           any
	valid         bool // accepted by both backends
	deterministic bool // a boundary (p==0 → none, p==1 → all): selection is deterministic, else probabilistic
}{
	{int32(0), true, true},
	{0.0, true, true},
	{int64(0), true, true},
	{int32(1), true, true},
	{1.0, true, true},
	{0.5, true, false},
	{0.25, true, false},
	{0.9, true, false},
	{-0.1, false, false}, // out of [0,1]
	{1.5, false, false},  // out of [0,1]
	{int32(2), false, false},
	{math.NaN(), false, false}, // NaN rejected (the negated range test)
	{"x", false, false},        // non-numeric
	{true, false, false},       // non-numeric
}

func sampleRateCorpus(n int) []bson.Raw {
	corpus := make([]bson.Raw, n)
	for i := range corpus {
		d := value.NewDocument()
		d.Set("_id", value.Int32(int32(i)))
		raw, err := d.ToRaw()
		if err != nil {
			panic(err)
		}
		corpus[i] = raw
	}
	return corpus
}

// sampleRateSuccessProperty is the per-backend property for the 0 < p < 1 case: each backend accepts and
// runs the probabilistic match (the selection itself is non-deterministic, so it is not compared across
// backends — TestDiffSampleRateNotFolded pins the per-document behaviour).
func sampleRateSuccessProperty(t failer, label string, out findResult) {
	if out.failed {
		t.Errorf("%s: $sampleRate (0<p<1) match unexpectedly failed (code=%d)", label, out.code)
	}
}

// sampleRateTrial is the branching lowering of $sampleRate's parse contract (like randTrial): it seeds
// {_id} docs, draws an argument, and returns the Check the drawn argument warrants — a per-backend
// property for the probabilistic interior, byte-exact agreement for the deterministic boundaries (p==0 →
// empty, p==1 → all docs in _id order) and for the invalid args (both fail with the same code; aggProbe
// compares result bytes on dual success, error codes on dual failure).
func sampleRateTrial(t *rapid.T, coll string) ([]bson.Raw, []Check) {
	corpus := sampleRateCorpus(rapid.IntRange(1, 6).Draw(t, "ndocs"))
	sr := rapid.SampledFrom(sampleRateArgs).Draw(t, "srarg")
	pipe := bson.A{bD(bE("$sort", bD(bE("_id", 1)))), bD(bE("$match", bD(bE("$sampleRate", sr.arg))))}
	var check Check
	if sr.valid && !sr.deterministic {
		check = propertyProbe(coll, pipe, sampleRateSuccessProperty)
	} else {
		check = aggProbe(coll, pipe, bsoncompare.ByteExact())
	}
	return corpus, []Check{check}
}

// TestDiffSampleRateRapid: $sampleRate's parse contract — the boundaries select deterministically (none /
// all), 0 < p < 1 parses and runs on both backends, and every invalid argument (out of [0,1], NaN,
// non-numeric) fails with the same code — all by agreement against the oracle. rapid shrinks divergence.
func TestDiffSampleRateRapid(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	rapid.Check(t, func(t *rapid.T) {
		runTrial(t, b, coll, sampleRateTrial)
	})
}

// sampleRateNotFoldedProperty asserts $sampleRate with p=0.5 over n documents selects a PROPER, non-empty
// subset on each backend (0 < matched < n) — proving the predicate is evaluated per document, not folded
// to a constant tautology/contradiction. With n=50 and p=0.5 a false positive (all or none selected) has
// probability 2·0.5^50 ≈ 2e-15.
func sampleRateNotFoldedProperty(n int) func(t failer, label string, out findResult) {
	return func(t failer, label string, out findResult) {
		if out.failed {
			t.Errorf("%s: $sampleRate match failed (code=%d)", label, out.code)
			return
		}
		if len(out.docs) == 0 || len(out.docs) == n {
			t.Errorf("%s: $sampleRate p=0.5 selected %d/%d docs — looks constant-folded (expected a proper subset)", label, len(out.docs), n)
		}
	}
}

// TestDiffSampleRateNotFolded pins the probabilistic case as a per-document selection: p=0.5 over 50 docs
// must select a proper non-empty subset on each backend (the analogue of TestDiffRandNotFolded for $rand).
func TestDiffSampleRateNotFolded(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	const n = 50
	pipe := bson.A{bD(bE("$match", bD(bE("$sampleRate", 0.5))))}
	runSeq(t, b, coll, sampleRateCorpus(n), []Check{propertyProbe(coll, pipe, sampleRateNotFoldedProperty(n))})
}
