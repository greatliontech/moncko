# `$convert` and the `$to*` shorthands (the type-conversion engine)

Lands: when the $convert type-conversion engine is implemented

## Context

`$convert {input, to, onError?, onNull?, format?}` converts `input` to a target BSON type
(`expression.cpp` `ExpressionConvert` + its `ConversionTable`, v8.0). The `$to*` shorthands —
`$toString`, `$toObjectId`, `$toDate`, `$toDouble`, `$toInt`, `$toLong`, `$toDecimal`, `$toBool`
(and the feature-flagged `$toUUID`) — are `makeConversionAlias` wrappers that desugar to
`$convert` with a fixed `to` and no `onError`/`onNull`.

`to` is a string type alias, a numeric BSON type code, or `{type, subtype}`; a nullish `to`
makes the whole expression evaluate to `null`. A nullish `input` returns `onNull` (or `null`).
A conversion that raises `ConversionFailure` returns `onError` if present, else propagates the
error. Constant-foldable when `input`/`to`/`format`/`onError`/`onNull` are all constant.

## Why deferred

The conversion **matrix** is a large, self-contained subsystem with per-cell semantics, several
of which are their own mechanisms moncko has not built:

- **numeric → integer** range/finiteness checks (`double→int`/`long`, `decimal→int`/`long` with
  `kRoundTowardZero`, NaN/±Inf rejected) — `ConversionFailure` on overflow/NaN/Inf.
- **decimal → double** (`kRoundTiesToEven`, inexact allowed) and **double → string**
  (mongod's `fmt::format`, plus the `"-0"`/`"Infinity"`/`"NaN"` spellings).
- **string → number** via mongod's `NumberParser` (base-10 for int/long, base-0 for double/
  decimal, **rejecting `0x` hex**) — error text/codes are `ConversionFailure`.
- **string → date** via `TimeZoneDatabase::fromString` and **date → string** via the ISO
  `formatDate` — the date string parser/formatter is a separate subsystem (shared with the also-
  unimplemented `$dateFromString`/`$dateToString`/`$dateToParts`/… date operators).
- **string → objectId** (`OID::createFromString`), **objectId → date/string**, the
  bool/number/date cross-conversions, and the catch-all `*-to-Bool → true`.
- the **BinData** `format`/`subtype` surface (base64/base64url/hex/utf8/uuid) is feature-flagged
  (`gFeatureFlagBinDataConvert`) and FCV-gated — a distinct sub-mechanism on top of the matrix.

Implementing a partial matrix would silently disagree with mongod on the unimplemented cells, so
`$convert` and every `$to*` shorthand stay **loud-unimplemented**: they are in
`internal/expr/operators.go`'s `unimplementedExprOps`, so a `$convert`/`$to*` expression raises
`CommandNotSupported` (the unimplemented-loud state) rather than a wrong result. (`toString` was
missing from that set and returned the unrecognized-operator code 168; it is now in the set,
consistent with the rest of the family.)

## Demonstrated fault

`aggregate([{$project: {x: {$toInt: "$a"}}}])` (or any `$convert`) runs on mongod and is
`CommandNotSupported` on moncko. No differential covers it yet.

## Resolution

Port `ConversionTable` (the full input×target matrix) into `internal/expr`, add the
`ConversionFailure`-coded cast helpers (overflow/NaN/Inf checks, decimal rounding, number/date
string parsing, double/date formatting), parse `{input, to, onError?, onNull?, format?}` with the
nullish-`to`→null and nullish-`input`→`onNull` rules and the `onError` catch, register `$convert`
and the `$to*` aliases, remove them from `unimplementedExprOps`, and add a differential
(`TestDiffConvertRapid`) spanning the matrix and the `onError`/`onNull` paths. Then promote this
rationale into the implementation comment and delete this issue. The string↔date cells may land
with (or after) the date-operator subsystem.
