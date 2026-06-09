package expr

import (
	"testing"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
)

// TestCoerceToStringDate pins coerceToString's Date lift: an in-range-year Date coerces to the UTC ISO string
// (kIsoFormatStringZ "%Y-%m-%dT%H:%M:%S.%LZ" — the identical render $convert/$toString(Date) use, value.cpp
// Value::coerceToString). This is the single chokepoint $substrBytes/$substr/$substrCP/$toLower/$toUpper/
// $strcasecmp all coerce through, so pinning it here gives the six operators teeth without an oracle.
func TestCoerceToStringDate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		millis int64
		want   string
	}{
		{"epoch", 0, "1970-01-01T00:00:00.000Z"},
		{"sub-second", 1234567890123, "2009-02-13T23:31:30.123Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := coerceToString(value.Datetime(tc.millis))
			if err != nil {
				t.Fatalf("coerceToString(Datetime(%d)) error: %v", tc.millis, err)
			}
			if got != tc.want {
				t.Fatalf("coerceToString(Datetime(%d)) = %q, want %q", tc.millis, got, tc.want)
			}
		})
	}
}

// TestCoerceToStringDateOutOfRange pins the year ∉ [0,9999] edge: coerceToString surfaces formatDate's 18537
// range error (never a silent wrong string), exactly as $toString(Date) does. 253402300800000 ms is year 10000
// (Jan 1), the first millis past the [0,9999] pad bound.
func TestCoerceToStringDateOutOfRange(t *testing.T) {
	_, err := coerceToString(value.Datetime(253402300800000))
	assertExprCode(t, err, mongoerr.CodeDateToStringRange)
}

// TestCoerceToStringTimestampUnimplemented pins that a Timestamp stays loud-unimplemented (115): mongod coerces
// it via the ctime/local-tz Timestamp::toStringPretty (a year-dropped, server-TZ-dependent form outside moncko's
// UTC date subsystem), which is deferred rather than rendered as a silent wrong string.
func TestCoerceToStringTimestampUnimplemented(t *testing.T) {
	_, err := coerceToString(value.Timestamp{T: 1700000000, I: 5})
	assertExprCode(t, err, mongoerr.CodeCommandNotSupported)
}
