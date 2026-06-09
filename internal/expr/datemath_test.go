package expr

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/greatliontech/moncko/internal/mongoerr"
)

// assertDateCode asserts err is a mongoerr.CommandError carrying code.
func assertDateCode(t *testing.T, err error, code mongoerr.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %d, got nil", code)
	}
	var ce *mongoerr.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("expected mongoerr.CommandError, got %T: %v", err, err)
	}
	if ce.Code != code {
		t.Fatalf("error code = %d, want %d (%v)", ce.Code, code, err)
	}
}

// TestDateArithOverflowGuards pins the representable-range guards moncko's date arithmetic mirrors from mongod
// (date_time_support.cpp): an extreme Datetime arithmetic result raises mongod's exact overflow code instead of
// silently wrapping. Each case is a reachable in-spec input whose result overflows int64 by a gross margin (so
// it is independent of the sub-second ±1-second edge effect; see the conformance TestDiffDateArithOverflow and
// docs/issues/date-extreme-subsecond-boundary.md). dateDiff's non-millisecond units and dateAdd's day-or-larger
// units route through the seconds multiply (5166406); the millisecond unit through the duration add (159).
func TestDateArithOverflowGuards(t *testing.T) {
	const sow = startOfWeekDefault

	t.Run("dateSubtract day from int64-min overflows (the filed repro)", func(t *testing.T) {
		// $dateSubtract{startDate: int64-min, unit: day, amount: 1} == dateAdd(min, day, -1): mongod 5166406.
		_, err := dateAddUnit(math.MinInt64, unitDay, -1, time.UTC)
		assertDateCode(t, err, mongoerr.CodeDateAddOverflow)
	})
	t.Run("dateAdd day past int64-max overflows", func(t *testing.T) {
		_, err := dateAddUnit(math.MaxInt64, unitDay, 1, time.UTC)
		assertDateCode(t, err, mongoerr.CodeDateAddOverflow)
	})
	t.Run("dateAdd millisecond past int64-min is DurationOverflow (159)", func(t *testing.T) {
		_, err := dateAddUnit(math.MinInt64, unitMillisecond, -1, time.UTC)
		assertDateCode(t, err, mongoerr.CodeDurationOverflow)
	})
	t.Run("dateDiff millisecond across the int64 extremes overflows", func(t *testing.T) {
		_, err := dateDiffUnit(math.MinInt64, math.MaxInt64, unitMillisecond, time.UTC, sow)
		assertDateCode(t, err, mongoerr.CodeDateDiffOverflow)
	})
	t.Run("dateTrunc hour at int64-min overflows the date-reference shift", func(t *testing.T) {
		_, err := truncateDate(math.MinInt64, unitHour, 1, time.UTC, sow)
		assertDateCode(t, err, mongoerr.CodeDateTruncOverflowShift)
	})
	t.Run("dateTrunc huge fixed binSize overflows binSize*millisPerUnit", func(t *testing.T) {
		_, err := truncateDate(0, unitHour, math.MaxInt64, time.UTC, sow)
		assertDateCode(t, err, mongoerr.CodeDateTruncOverflowBinSize)
	})
	t.Run("dateTrunc result subtraction overflows (shift OK, bin-lowering underflows)", func(t *testing.T) {
		// A moderately-extreme date (the date−reference shift does NOT overflow) with a huge millisecond binSize
		// (so binSize×1 does NOT overflow either) drives date−distanceToBinLowerBound below int64 → 5439001.
		_, err := truncateDate(math.MinInt64+1_000_000_000_000, unitMillisecond, 8_000_000_000_000_000_000, time.UTC, sow)
		assertDateCode(t, err, mongoerr.CodeDateTruncOverflowResult)
	})

	// Sanity: a normal-range result does NOT error (the guards do not over-trigger).
	t.Run("normal-range dateAdd succeeds", func(t *testing.T) {
		if _, err := dateAddUnit(1_700_000_000_000, unitDay, 1, time.UTC); err != nil {
			t.Fatalf("unexpected error on a non-overflowing dateAdd: %v", err)
		}
	})
	t.Run("normal-range dateDiff succeeds", func(t *testing.T) {
		if _, err := dateDiffUnit(0, 1_700_000_000_000, unitMillisecond, time.UTC, sow); err != nil {
			t.Fatalf("unexpected error on a non-overflowing dateDiff: %v", err)
		}
	})
}
