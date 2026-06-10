# coerceToString does not coerce a Timestamp (blocks $substr*/$toLower/$toUpper/$strcasecmp on a Timestamp operand)

Lands: when moncko models mongod's server-local-timezone `Timestamp::toStringPretty` form (environment-coupled —
likely deferred, like the historical-tz snapshot)

## The gap

`internal/expr/string.go` `coerceToString` loud-fails `115` (`mongoerr.Unimplemented`) on a **Timestamp** operand.
The Date case of the same function is implemented (it renders the UTC ISO string — see the `coerceToString`
comment and `internal/expr/string_test.go`), but Timestamp stays deferred. So `$substrBytes`/`$substr`/`$substrCP`,
`$toLower`/`$toUpper`, and `$strcasecmp` loud-fail `115` on a Timestamp operand while mongod coerces it. The
differential corpora **exclude** Timestamp from the string-coercible regions (`isDateOrTimestampVal` in
`internal/conformance/expr_substr_regions_test.go`) to stay honest.

## Why it is deferred (the format is environment-coupled, not low-hanging)

mongod's `Value::coerceToString` Timestamp case (`src/mongo/db/exec/document_value/value.cpp:628-629`) is:

```cpp
case bsonTimestamp:
    return getTimestamp().toStringPretty();
```

and `Timestamp::toStringPretty()` (`src/mongo/bson/timestamp.cpp:49-53`) is
`time_t_to_String_short(secs) << ':' << i`, where `time_t_to_String_short`
(`src/mongo/util/time_support.cpp:146-168`) is **`ctime_r`-based**: it formats via `ctime`/`localtime` (the
process's **local timezone**, not UTC), truncates at `buf[19]`, and skips the weekday — yielding
`"%b %e %H:%M:%S"` (month abbrev, space-padded day, time-of-day) with the **year dropped**, then appends
`":<increment>"`. For example a Timestamp `(secs, 5)` coerces to roughly `"Jun  9 21:49:08:5"`.

Two properties put this outside the clean UTC date subsystem moncko reuses for Date:

- **Server-local timezone.** `ctime`/`localtime` render in the mongod process's local TZ. moncko's date
  formatting is UTC-only by design (`date-tz-snapshot.md`); reproducing this byte-exact would couple moncko's
  correctness to the oracle container's `TZ` environment, a fragility the rest of the date handling avoids.
- **Year-dropped, ctime-exact spacing.** The output is `ctime`'s fixed English `asctime` format minus the year,
  with `%e` space-padding — reproducible only by porting `time_t_to_String_short`'s exact truncation.

So Timestamp stays loud-`115` (never a silent wrong string) until that environment-coupled form is modeled —
the same fidelity class as the historical-tz snapshot, likely deferred.

## On resolution

Implement `coerceToString(Timestamp)` as the `time_t_to_String_short(secs):increment` form (after pinning the
oracle's exact bytes and resolving the local-TZ coupling), drop the `115`, then widen the success sources
(`genStringCoercibleV`/`genStringCaseCoercibleV` and the `isDateOrTimestampVal` exclusion in
`internal/conformance/expr_substr_regions_test.go`) to include Timestamp, and delete this issue doc.
