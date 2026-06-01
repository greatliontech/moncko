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

## Next

**Design phase complete — the whole map (4 layers + the harness) is sketched.** Next is the **first
build: Cut C** ([`testing.md`](testing.md)):
1. **Cut C — the harness + the minimal vertical it drives, co-built** (`testing.md` §2): the
   `net.Pipe`+`ContextDialer` transport + handshake + `ping`/`buildInfo`/`insert`/`find`(+`sort`), and
   the symmetric two-client differential primitive + contract-relevant-projection oracle +
   `genValue`/`genDocument` + the no-oracle property tests. This subsumes/retires `numeric_diff_test.go`.
   Then the recorded corpus + digest-key + build-tag split.
2. **Build incrementally behind the differential** (architecture.md §7) — `expr` → `query` → `pipeline`
   → `command` breadth, each growing the generator suite + per-operator assertion sets, against the
   complete definitions in the sketches (define ALL, implement incrementally). Build-start checkpoints
   below.

**Build rhythm shift:** Cut C is the **first code**. From here the cadence is change-set commits (brief
plan → implement → adversarial review loop per chunk → commit when asked), not doc commits.

Then build incrementally behind the differential (architecture.md §7), starting with `expr`. **Build-start checkpoints:**
- **value-readiness audit** (at `expr` build-start) — confirm `value` exposes what `expr`/`query` need (`CoerceToBool`, numeric promotion, `Document`/`Array` traversal accessors, the `$type` set). Additions, not a reshape — the value model is source-grounded + differentially confirmed.
- **operator-declaration facility** — one facility shared by `expr`+`query` (arity/operand-shape + traversal); start concrete (structs + shared bases/helpers), extract a declarative spec only once several real operators prove the duplication. See `expr.md` §7.
- **`internal/value` breadth** — full ordering/round-trip property tests + binary-subtype2, via the harness.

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
