# Build status & working notes

> Companion to [`architecture.md`](architecture.md) (the design). This file is the **current state**
> + **how we work**. Update it as cuts land.

## Where we are

Targeting **MongoDB 8.0 LTS** (oracle `mongo:8.0.x`; source clone at the `v8.0` branch). Module
`github.com/greatliontech/moncko`, go 1.26.3.

**Built & committed — the value model (`internal/value`) is complete:**
- `type.go` — `Type` (BSON type bytes) + `CanonicalRank` (faithful `canonicalizeBSONType` port) + `Name`.
- `value.go` — `Value` sealed interface, one concrete type per kind; **`Missing` distinct from `Null`** (its own kind, zero value).
- `compare.go` — `Compare`/`Equal`, a faithful `Value::compare` port (cross-type by rank; within-rank per kind; the verified corners: type-before-name in `Document::compare`, DBPointer ns-length, BinData length→subtype→bytes, precise long/double, NaN order, Symbol≡String, Missing≡Undefined). Ordered leaves use stdlib `cmp.Compare` (its float NaN/-0 order == mongo's).
- `decimal.go` — **Decimal128 is verified-parity** (NOT opted out): exact comparator via driver `BigInt` + `math/big`, NaN/±Inf/-0, precise cross-type. Differentially confirmed against real mongo.
- `codec.go` — `FromRaw`/`Decode` + `ToRaw`/`appendValue` via the driver `bson`/`bsoncore`; tombstones dropped on encode; byte round-trip exact.
- `document.go` — ordered `Document` with **tombstones** (Missing field keeps its slot, omitted by `ToRaw`).
- `numeric_diff_test.go` (`//go:build conformance`) — the seed live differential (Compare vs real mongo sort order).

**Open corner:** `// TODO(binary-subtype2)` in `codec.go` — subtype-2's inner 4-byte length prefix (compared-length +4). Nail it when the harness exists.

## Next (build order — see architecture.md §7)

1. **Cut C — the proper differential harness** (the `numeric_diff_test.go` probe is its seed): a single parameterized "seed both, run op, compare (byte/set/error-code)" primitive; **`pgregory.net/rapid`** generators with shrinking; model-based/stateful for later; testcontainers `mongo:8.0.x`; all behind `//go:build conformance`. Live = source of truth + a digest-keyed recorded corpus for fast CI.
2. **`internal/value` round-out** as the harness surfaces gaps (binary-subtype2, full ordering/round-trip property tests vs mongo).
3. **`expr`** — the aggregation-expression AST (the deep core; parse=validate, optimize=constant-fold, eval). Then `query`, then `pipeline` (with the Document tombstone semantics), then `command` breadth, `fault`, the scope ledger + meta-test.

## How we work (KEEP THIS)

- **Small, reviewable changes + discussion.** Before starting any change, give a **brief plan for quick approval**. Implement, then **STOP — do NOT auto-commit**; the diff is reviewed via `git diff`. **Commit only when asked.**
- **mongo owns the spec; the differential is the spec.** Verify behaviour against the source / real server — never guess, never re-derive from prose. (The trust trichotomy: every behaviour is *verified-parity* | *opted-partial-loud* | *unimplemented-loud*; silent wrong results are the one forbidden state.)
- **The design decisions [D1]–[D6] are settled** (architecture.md §8): interface-hierarchy `Value`; one value model everywhere; live+recorded tests behind a `conformance` build tag; a repo-scoped mini-framework is fine (abstraction yes, generality no); module path `github.com/greatliontech/moncko`; the POC anchors nothing.

## Reference checkouts (on this machine)

- **mongo source** — `~/repos/github.com/mongodb/mongo` at the **`v8.0`** branch. The canonical behaviour reference. Read it (blobless clone; `git -C` it). Switch branches only with reason.
- **old POC** — `~/repos/github.com/greatliontech/moncko`. A **pitfall-log only** — NOT a spec or code to port from (decision D6). It records *what went wrong* and the corners we found; consult it for hazards, not answers.

## Build & test

```
go build ./...                       # hermetic
go vet ./...
go test ./...                        # hermetic — no Docker, no skips
gofmt -l internal/                   # must be empty

# live differential (needs Docker + a mongo:8.0 oracle):
docker run -d --name moncko-mongo80 -p 47018:27017 mongo:8.0     # wait until ready
MONCKO_MONGO_URI=mongodb://localhost:47018 go test -tags conformance ./...
docker rm -f moncko-mongo80
```

> **Oracle pin:** `mongo:8.0.x` (pin a specific patch / digest before relying on the recorded corpus).
> `mongo:8.3.x` will **not** run on a host kernel ≥ 6.19 (SERVER-121912) — another reason for 8.0 LTS.

> **Editor:** open the repo root (`moncko-ng`) directly so gopls's workspace is this module (avoids
> "not in workspace" noise). A `go.work` is unnecessary.
