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

**Design phase (complete).** We produced source-grounded *shape-sketches* of every engine layer in
`docs/design/`, so the testing harness (Cut C) is designed against real surfaces, not guesses.
Committed sketches:
- [`expr.md`](expr.md) — aggregation-expression AST (lifecycle parse=validate/optimize/eval, `name→ParseFn` dispatch, field-path/array corners, variables, constant-folding boundary).
- [`query.md`](query.md) — match-expression AST (path-based + boolean; `ElementPath` array traversal; type-bracketed comparison; the `$expr`→`expr` seam).
- [`wire-command-store.md`](wire-command-store.md) — drivable boundary: OP_MSG framing + in-process `net.Pipe` transport (the harness linchpin), first-key command dispatch + the no-silent-field arg-validation seam, the full cursor-batching algorithm, byte-faithful in-memory store. Contract = full parity with a standalone `mongo:8.0` (the oracle config bounds the surface; define ALL, implement incrementally).
- [`pipeline.md`](pipeline.md) — aggregation-stage AST: lazy pull-stream of `Document`s (tombstones close `agg-missing-field-tombstone`), three sub-registries (stages / accumulators / window-functions), per-stage `StageConstraints` + optimizer (parity-critical constant-fold vs result-preserving reordering), sub-pipeline recursion, `$out`/`$merge` write stages. Full stage surface defined + classified.
- [`testing.md`](testing.md) — the differential harness (`internal/mongotest`) = the **Cut C** plan: symmetric two-client differential (real `mongo:8.0` vs moncko's `net.Pipe`, one driver), the **contract-relevant-projection** compare oracle (no more / no less — refines decision #4), `rapid` generators co-designed with the ASTs, live (testcontainers digest-pinned) + recorded-corpus behind `//go:build conformance`, model-based/stateful differential, the conformance-vs-lib-choice methodology.

Resolved during this phase (folded into `architecture.md`): **full parity is the default** (§0/§6 scope reframe — only external-engine behaviour is opted-partial; Decimal128 is parity); the `Expr`/`MatchExpr` node interface (exported `Eval`/`Matches` + `Optimize` methods, sealed by an unexported marker, `isConst` dropped).

## Build progress

Building incrementally behind the differential. Landed (newest first):
- **Cut C — the differential harness** (`internal/mongotest`): hermetic property tests (`Compare`
  total-order; codec byte-stable round-trip, rapid + shrinking) + the **live symmetric two-client
  differential** (real `mongo:8.0` via testcontainers, digest-pinned; `MONCKO_MONGO_URI` override;
  `//go:build conformance`). Value ordering + round-trip verified byte-exact against real mongo.
- **C.2 — store + read/write** (`internal/store`): byte-faithful in-memory store (RWMutex), `insert`
  (deterministic `_id`, dup-key 11000), `find` (match-all + sort via `value.Compare` + skip/limit +
  full cursor batching), `getMore`, `killCursors`. Non-empty filter / projection are loud
  `Unimplemented` until the matcher/projection land.
- **Command surface fully defined** (`internal/command`): every standalone command is a method on
  `*Dispatcher`; implemented ones run, the rest return `CommandNotSupported` (distinct from
  `CommandNotFound`). Implement = fill a method body.
- **C.1 — connect-and-ping vertical** (`internal/wire`, `internal/command`, `internal/mongoerr`,
  public `moncko.Server`): OP_MSG/OP_QUERY codec + in-process `net.Pipe` transport + handshake.

## Next

- **`query` (the matcher)** — the match-expression framework + its define-fully operator pass (every
  match operator a node; unimplemented → loud) + real `find` filters, differentially verified against
  the harness. Then `expr`, `pipeline`, `command` breadth — each growing the harness's generators +
  per-operator assertion sets, against the complete definitions in the sketches.

**Build-start checkpoints** (apply per layer as it lands):
- **value-readiness audit** — confirm `value` exposes what `expr`/`query` need (`CoerceToBool`,
  numeric promotion, `Document`/`Array` traversal accessors, the `$type` set). Additions, not a reshape.
- **operator-declaration facility** — one facility shared by `expr`+`query` (arity/operand-shape +
  traversal); start concrete, extract a declarative spec only once several real operators prove the
  duplication (`expr.md` §7).
- **`internal/value` breadth** — the recorded corpus / digest-keyed hermetic replay (the harness's
  corpus half is still to build) + binary-subtype2.

**Build rhythm:** change-set commits (brief plan → implement → tests/differential → commit when asked).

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
