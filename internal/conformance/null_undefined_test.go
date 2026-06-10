//go:build conformance

package conformance

import (
	"context"
	"testing"

	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestDiffNullDoesNotMatchUndefined pins that a (deprecated) BSON undefined is insertable into MongoDB 8.0
// and that an explicit {a:null} query matches it on NEITHER backend. moncko's compareMatch null-rule
// special-cases a Missing element but deliberately not a stored Undefined; this confirms MongoDB 8.0 agrees
// ({a:null} matches null and missing, never undefined), so the asymmetry is correct, not a divergence. It
// is a single insert + two finds (not a rapid loop), so it never hammers the oracle with DDL.
func TestDiffNullDoesNotMatchUndefined(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	ctx := context.Background()

	d := value.NewDocument()
	d.Set("_id", value.Int32(1))
	d.Set("a", value.Undefined{})
	raw, err := d.ToRaw()
	if err != nil {
		t.Fatal(err)
	}
	insertBoth(t, b, coll, []bson.Raw{raw})

	count := func(filter bson.D) (int, int) {
		var ores, mres []bson.Raw
		oc, oerr := b.oracle.Database("d").Collection(coll).Find(ctx, filter)
		if oerr != nil {
			t.Fatalf("oracle find %v: %v", filter, oerr)
		}
		if err := oc.All(ctx, &ores); err != nil {
			t.Fatal(err)
		}
		mc, merr := b.moncko.Database("d").Collection(coll).Find(ctx, filter)
		if merr != nil {
			t.Fatalf("moncko find %v: %v", filter, merr)
		}
		if err := mc.All(ctx, &mres); err != nil {
			t.Fatal(err)
		}
		return len(ores), len(mres)
	}

	// The undefined document is stored uniformly (so the null-match result below is meaningful, not a
	// silently-dropped insert).
	if no, nm := count(bson.D{}); no != 1 || nm != 1 {
		t.Fatalf("stored undefined document differs: oracle=%d moncko=%d", no, nm)
	}
	// {a:null} matches null and missing, but not a stored undefined — on both backends.
	no, nm := count(bson.D{{Key: "a", Value: nil}})
	if no != nm {
		t.Errorf("{a:null} over a stored undefined differs: oracle=%d moncko=%d", no, nm)
	}
	if no != 0 {
		t.Errorf("expected {a:null} not to match a stored undefined; oracle matched %d", no)
	}
}
