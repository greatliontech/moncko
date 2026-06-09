# coerceToString does not coerce Date/Timestamp (blocks $substr*/$toLower/$toUpper/$strcasecmp on temporal operands)

Lands: when `coerceToString` formats Date (and verified-Timestamp) via the already-implemented UTC date
formatter, instead of loud-failing `115`

## The gap

`internal/expr/string.go:143-144` — `coerceToString` loud-fails `115` (`mongoerr.Unimplemented`) on a
Date/Timestamp operand:

> Date and Timestamp DO coerce in mongod (ISO / pretty), but that formatting is part of the date subsystem
> and is loud-unimplemented here until it lands (never a silent wrong string).

`coerceToString` is the coercion used by `$substrBytes`/`$substr`/`$substrCP`, `$toLower`/`$toUpper`, and
`$strcasecmp`. So on a Date/Timestamp operand those operators loud-fail `115` while mongod coerces the operand
to a string and computes a value. The differential corpora currently **exclude** Date/Timestamp from the
string-coercible regions to stay honest (`internal/mongotest/expr_substr_regions_test.go`, `genStringCoercibleV`;
`genCaseFieldV`); the catalogue records "Date/Timestamp are in neither (loud-unimplemented 115, excluded from
every coerceToString corpus)".

## Why this is NOT timelib-blocked (the smoking gun)

This is the date→**string OUTPUT** direction, not the timelib-blocked free-form **input** parse
(`datefromstring.md`). The exact machinery already exists and is byte-exact:

- `internal/expr/convert.go:423` — `$convert`/`$toString` of a Date→string is **implemented**:
  `formatDate("%Y-%m-%dT%H:%M:%S.%LZ", int64(v.(value.Datetime)), time.UTC)`. So `{$toString: <Date>}` already
  works byte-exact (UTC ISO is byte-exact for all dates, per `date-tz-snapshot.md` — only historical *named*
  zones diverge; this is fixed-format UTC).

`coerceToString` loud-fails Date only because it does not call this same `formatDate`. The fix for Date is to
route it through the identical UTC-ISO format — a few lines reusing existing code, no new subsystem.

## The one prod-verification that gates it (Spec-first / derisk)

Confirm against the oracle before cutting:
1. **Date** — that mongod's `Value::coerceToString(Date)` uses the same `%Y-%m-%dT%H:%M:%S.%LZ` UTC format as
   `$convert`→string (expected — both go through the same date-to-string path in mongod). If so, `$substr*`/
   `$toLower(<Date>)` reduce to substring/casing of that fixed string.
2. **Timestamp** — whether mongod's `coerceToString` actually coerces a **Timestamp** and to what exact "pretty"
   form (e.g. `Timestamp(<seconds>, <increment>)`), or rejects it. The `convTable` already has Timestamp→Date
   (convert.go:434) but Timestamp→string via `coerceToString` is unverified here. Pin the exact bytes; if mongod
   rejects Timestamp in this context, only Date lifts and Timestamp stays excluded.

## On resolution

Route Date (and verified-Timestamp) through `formatDate`/the pretty form in `coerceToString`; drop the `115`
loud-fail. Then widen the success sources (`genStringCoercibleV`, `genCaseFieldV`, the `stringCoercible`/
`isStringCoercibleVal` classifier in `expr_regions_helpers_test.go`) to include Date/Timestamp — moving them from
"excluded from both regions" into the `$substr*`/string-case success region — and update the catalogue comment.
Promote the rationale (the shared UTC-ISO format) into the `coerceToString` comment, then delete this issue doc.
