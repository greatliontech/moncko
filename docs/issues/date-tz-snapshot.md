# Named-timezone resolution uses Go's tz snapshot, not mongod's timelib bundle

Lands: when moncko bundles mongod's exact timelib tz-database snapshot (likely never — this is an
oracle-snapshot mismatch in historical/transition zone data, not a documented contract or a moncko bug)

## What moncko does

The date operators (`$year`/`$hour`/… extractors, and the later `$date*` arithmetic/format ops)
resolve a named timezone with Go's `time` package: a UTC offset (`±HH`/`±HHMM`/`±HH:MM`, parsed
exactly as `TimeZoneDatabase::parseUtcOffset`) or an IANA zone via `time.LoadLocation`, backed by the
embedded `time/tzdata` snapshot. mongod resolves against the tz database **bundled in its timelib
build** (a frozen snapshot — timelib lib 2022.10 with a recent tzdata bundle in mongo:8.0.23).

For the **UTC zone** the two are byte-identical across the entire `int64`-millis range (verified —
this is pure proleptic-Gregorian arithmetic). For **named/offset zones** in the **modern range** they
are byte-identical too: a probe of 90 identifiers (UTC/GMT aliases, `Etc/GMT±N`, legacy abbreviation
zones, ~50 IANA region zones incl. half-hour/45-min/Lord_Howe 30-min-DST zones and recent additions
like `America/Ciudad_Juarez`, plus offset specs and ~10 expected-bad strings) × 5 dates from
2001–2024 × 4 components showed **zero** divergence, and every unrecognized identifier (`+5`, `Z`,
`Local`, `""`, lowercase `utc`, bogus names) errors `40485` on both. Membership and offset arithmetic
agree.

## The gap

Two tz snapshots that differ in historical and transition data produce different broken-down
components for dates in the affected era. Probed divergences at `1900-01-01T00:00:00Z`: `EST`, `MET`,
`WET`, `CET` differ by tens of minutes / an hour (legacy LMT-vs-standard offset differences between
the two snapshots). A later conformance seed also found `WET` at `1992-09-27T01:00:00Z` diverging on
`$hour` across a DST-transition boundary (mongod `1`, Go tzdata `2`). The wider sweep recorded in the
design notes (21 zones × 1901–2035) isolated **Asia/Tehran 1978** and **Europe/Lisbon 1980** in the
post-1970 band; the `WET` 1992 boundary shows that abbreviation zones can have later transition-edge
mismatches too.

Direction of the gap: for an affected zone/date, moncko's component can differ from mongod's by the
snapshot's offset delta. It is never a crash; it is an artifact of using a *newer, more accurate* tz
database than mongod's frozen bundle.

A second, even narrower face of the same mismatch: **identifier-set membership** at IANA-version
boundaries — an exotic zone present in Go's tzdata but absent from mongod's bundle (or vice versa)
would resolve on one side and `40485` on the other. None was found across the realistic 90-identifier
probe; only truly version-edge names could trip it.

## Handling (until/unless this lands)

`TestDiffDateTZRapid` curates its envelope to the agreed-faithful region: named/alias/offset zones are
exercised over dates in **[1990, 2200]**, and the timezone **identifier set** excludes demonstrated
transition-edge mismatches such as `WET`, so the differential is byte-exact and non-flaky. UTC (no
timezone) is already exercised over the full `int64` range by `TestDiffDateExtractorsRapid`. Offset
zones (`+05:30` etc.) are pure arithmetic and faithful at any date; they are tested in the curated range
for simplicity. The identifier set is drawn from the verified-common list, so membership-edge names are
not exercised.

## Resolution

If byte-exact historical/transition-zone parity is ever required, vendor mongod's exact timelib tz
snapshot (and its DST resolution) behind the resolver, widen the differential to the full date range,
promote this rationale into `date.go`'s resolver comment, and delete this issue. Otherwise this stays a
documented, bounded oracle-snapshot mismatch.
