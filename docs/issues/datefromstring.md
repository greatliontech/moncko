# $dateFromString — loud-unimplemented (timelib free-form date parser)

Lands: when a faithful port of timelib's date-string parser exists (likely never for the no-format
free-form mode; the format mode could be done later if needed)

## Why it is not implemented

`$dateFromString` parses a string into a Date. mongod delegates to timelib:

- **No `format`** → `timelib_strtotime`, a re2c-generated free-form lexer (~25k generated lines,
  `src/third_party/timelib/dist/parse_date.c`) that accepts dozens of shapes — ISO 8601 variants,
  RFC 2822, US/EU numeric forms, textual months and ordinals, weekday names, and relative phrases
  ("yesterday", "next monday", "+1 week", "first day of"). Reproducing its exact accept/reject set,
  partial-fill rules, and warning/error positions byte-for-byte is not tractable without porting the
  whole lexer; a hand-rolled subset would *silently disagree* on the long tail of inputs.
- **With `format`** → `timelib_parse_from_format_with_map` over the restricted `kDateFromStringFormatMap`
  specifiers (`%b %B %d %G %H %j %L %m %M %S %u %V %Y %z %Z`; note it omits `%w` and `%U`). This path
  is more bounded but still carries timelib parsing quirks (whitespace handling, out-of-range component
  acceptance, the time-zone-in-string rejection rules, the missing-element `ConversionFailure`).

Per the Quality bar, shipping a partial parser that silently disagrees is worse than a loud failure, so
moncko loud-fails `$dateFromString` with `Unimplemented` (code 115, the recognized-but-unimplemented
marker) — never a wrong result. The same free-form parser backs `$convert`'s **string→date** cell
(`table[String][Date]` → `TimeZoneDatabase::fromString`), so that one `$convert` cell is loud-failed
(115) too; the rest of the `$convert` matrix is implemented (convert.go).

The output direction, `$dateToString`, IS implemented and verified (it is a closed strftime layer, not
a free-form parser).

## Handling (until/unless this lands)

`$dateFromString` stays in `unimplementedExprOps` (operators.go), and `$convert`'s string→date cell
returns `Unimplemented` from the conversion table, so both parse/evaluate to a loud `Unimplemented`
error. No differential exercises them (the result would be a real date on the oracle vs 115 on moncko —
the deliberate unimplemented-loud state, not a silent divergence).

## Resolution

If `$dateFromString` is needed, implement the `format`-mode parser first (the bounded specifier set),
verify it against the oracle with a differential, and document any residual timelib quirks; the
no-format free-form mode would require vendoring/porting `timelib_strtotime`. On completion remove it
from `unimplementedExprOps`, add the differential, and delete this issue.
