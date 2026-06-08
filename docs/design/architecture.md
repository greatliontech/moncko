# moncko — architecture & design

> Ground-up rebuild. Target: **MongoDB 8.0.23** — the `r8.0.23` source ref, verified against
> **`mongo:8.0.23`** (server, pinned by digest). 8.0 is the current LTS line (what most deployments run)
> and runs on any supported kernel; the 8.3 rapid release was dropped (it churns quarterly and its
> kernel guard won't run on newer dev hosts). This is the design we align on before building; the
> six decisions [D1]–[D6] are **resolved** (§8) and folded into the relevant sections.

The previous tree (now a POC in the old repo) taught us the behaviour and the failure modes. This
is the redesign those lessons point to. Three problems drove it; each section below answers one,
plus the foundation (value model) and the plan.

---

## 0. The product & the trust model

moncko is an **in-process MongoDB mock you can trust**: drop it in where a real `mongod` would be,
and it behaves identically — or it tells you, loudly, that it can't.

**The trichotomy.** Every observable behaviour is in exactly one state, and never silently outside
it:

1. **verified-parity** — byte-/code-identical to mongo, *proven* by the differential against the
   real server. The default and the goal.
2. **opted-partial** — a deliberate, documented, **loud** divergence, reserved for behaviour that
   needs an external engine we choose not to embed (e.g. no JavaScript runtime → `$where`/`$function`
   loud-fail). Encountering the unsupported slice is a loud error, never a wrong answer.
3. **unimplemented** — a loud error, never a guess.

The single unforgivable state is **silent wrong result**. Trust is exactly the absence of state 4.

**Consequences that shape everything:**
- **mongo owns the spec; the differential *is* the spec** (§1).
- **Loud-fail is a first-class design element**, not an afterthought — the type system and the
  parser are built so that "we can't faithfully do this" is reachable and explicit (§3, §6).
- **The oracle is pinned**: source `r8.0.23`, server `mongo:8.0.23` *by image digest*. A trust-by-
  differential design is only as trustworthy as a fixed oracle; a floating tag silently moves the
  spec under us (§5).

---

## 1. Spec ownership (problem 1) — we don't own behaviour, mongo does

The POC's deepest mistake was making **prose the authority** ("code conforms to spec"), then
spending the whole effort correcting that prose against mongo via probing. The prose was a lossy
copy of the real spec with extra maintenance cost and false authority.

**Inversion:**
- The **executable contract is the differential test** against real `mongo:8.0.23`. It can't drift,
  it's always current, it's the source of truth for *what mongo does*.
- **Our docs own only what mongo doesn't define for us:**
  - the **scope ledger** — what's verified-parity / opted-partial / unimplemented, each with its
    loud boundary (§6);
  - **moncko-specific surfaces** — in-process transport, deterministic clock / ObjectID sources,
    fault injection (mongo has no contract for these);
  - the **conformance strategy** — how we verify (§5);
  - **references** to canonical mongo (pinned `r8.0.23` source paths + manual URLs), never restating
    behaviour.
- **Behavioural prose survives only at opted-partial boundaries** — the one place we legitimately
  own a contract, because the divergence is *our* decision (e.g. "RE2, so these PCRE constructs
  loud-fail"). Everywhere else, the test is the doc.

Net: the POC's `docs/specs/*` behavioural re-derivations do **not** carry over. What carries over is
a scope ledger, a "how we verify" doc, and reference pointers.

---

## 2. The value model (the foundation)

Everything sits on this; it's the long pole and the densest fidelity surface. Grounded in mongo's
`Value`/`Document` (`src/mongo/db/exec/document_value/`, r8.0.23).

### 2.1 Two representations, one boundary

A faithful mock must respect a hard constraint the POC half-ignored: **stored documents round-trip
byte-for-byte.** Insert bytes == find bytes (mongo preserves stored BSON; multiple BSON encodings of
"the same" value exist, so decode→re-encode is *not* guaranteed identical). Therefore:

- **Stored / wire documents are raw BSON bytes** (`bson.Raw`). Byte-faithful, never re-encoded on a
  passthrough read.
- **Computed values are a Go-native `Value`** — produced by expression/projection/stage evaluation,
  encoded to BSON only at the edge (cursor batch). Eval over `Value`s is idiomatic; eval over raw
  bytes was a source of POC pain.

The boundary: **decode-on-demand**. Matching and evaluation decode the raw bytes they touch into
`Value`s; they never round-trip the *whole* stored doc unless a stage actually rewrites it. A
passthrough find returns stored bytes untouched.

**[D2 — resolved: one model.]** The matcher runs on `Value` too — one model everywhere, no second
raw-bytes path to keep in sync. Decode-on-demand feeds it; a passthrough find still returns stored
bytes untouched. Correctness-first; we measure only if it ever proves to matter.

### 2.2 `Value` — an interface hierarchy ([D1 — resolved: interfaces, not an `any`-box])

`Value` is an **interface implemented by one concrete Go type per kind** — type-safe, idiomatic,
extensible, and it shares method dispatch with the AST (polymorphic compare/coerce). Explicitly
*not* an `any`-boxed tagged struct — that would cripple the model from the first line.

```go
// Value is a parsed/computed BSON value. The common interface stays MINIMAL — Type() for the
// canonical cross-type ordering, plus only the hooks every kind must answer. Kind-specific access is
// a type switch on the concrete kinds; cross-kind ops (Compare, coercion) are functions over the
// interface, kept out of the interface to avoid a fat contract.
type Value interface {
    Type() Type   // BSON type tag in canonical sort order (MinKey < … < MaxKey)
    // the few methods every kind must implement are settled as the model is built — kept lean
}

// One Go type per kind:
type Missing  struct{}      // distinct from Null (mongo value.h:120: default Value is Missing) — the
                            // "absent" state, load-bearing across $ifNull / $eq[missing,null] /
                            // {f:null} / $$REMOVE / the stage tombstone.
type Null     struct{}
type Int32    int32
type Int64    int64
type Double   float64
type Str      string
type Bool     bool
type Array    []Value
type ObjectID [12]byte
type Datetime time.Time
// … the full BSON kind set; *Document (§2.4) is a Value kind too.
```

`Missing` ≠ `Null` is load-bearing across the whole engine. As a **concrete kind** it is explicit at
every site — you handle the `Missing` case in the type switch, or the compiler/coverage shows you
didn't. (The interface boxes, yes — type-safely; for a correctness-first mock that's the right trade,
and the user's call: don't pre-optimise the core into an `any` soup.)

### 2.3 `Document` — ordered fields with tombstones

```go
// Document is an ORDERED field list; a field may map to a Missing Value (a "tombstone": present in
// the order, omitted on BSON serialization). This is what bson.Raw structurally cannot represent and
// what the pipeline needs — a $set-to-missing then re-add keeps the reserved position
// (agg-missing-field-tombstone, the real #3). mongo passes Documents (not BSON) between stages.
type Document struct { /* ordered (key, Value) with insertion/spec semantics */ }
```

`Document` is the **inter-stage and computed representation**. It converts to/from `bson.Raw` only at
the edges (`FromRaw`, `ToRaw` — `ToRaw` drops tombstones). The pipeline streams `Document`s; the
final cursor batch encodes them.

### 2.4 Comparison, ordering, codec

- **Re-derive** the canonical total order on `Value` in the new model, verified by the differential
  ([D6] — the POC is not a spec to port from). But the *corners the POC found* — BinData-subtype-2
  length, Symbol≡String by content, Undefined≡`[]`, the within-type orderings (Timestamp, Regex,
  DBPointer-by-pointer, CodeWScope), precise integer cross-type compare — are a **checklist of cases
  to test**, because those are mongo's behaviour we already paid to discover. Port behaviour-as-tests,
  not code.
- A BSON `Value`↔bytes codec lives here (decode-on-demand, encode-at-edge), byte-faithful for the
  encodings mongo emits.

---

## 3. The AST (problem 2) — parse once; validation *is* parsing

The POC was switch-based tree-walkers over `bson.Raw`, a **second** parallel walker for validation,
and registries bolted on as the missing single-source-of-truth. The idiomatic-Go move that dissolves
all of it:

**Make a malformed operator unrepresentable. Parse once into typed nodes; if it parses, it's
structurally legal.**

### 3.1 The three operations a node owns

One concrete Go type per operator, owning its whole lifecycle (mongo's `Expression::parse` /
`optimize` / `evaluate`, but idiomatic Go — not its class hierarchy, not a generic framework):

```go
// Expr is a parsed aggregation-expression node. Parsing it (the per-operator ParseFn) performs
// mongo's PARSE-TIME validation — unknown op (168), arity (16020…), shape (15983/16410), undefined
// var (17276) are PARSE ERRORS. There is no separate "validate" walk: a value of type Expr is, by
// construction, structurally valid.
type Expr interface {
    Eval(*EvalCtx) (Value, error)   // run it (called per-node: projection, $expr, stages)
    Optimize() (Expr, error)        // fold this node (default: fold iff all children const); nodes override
    isExpr()                        // seals the interface to package expr (cf. value.Value.isValue())
}

// Eval and Optimize are per-node METHODS (mongo's virtual evaluate/optimize): each operator owns its
// evaluation and its rewrites (And/Or short-circuit, Cond branch-fold, $$REMOVE→Missing). The default
// Optimize (on the shared base) folds iff all children are constant, surfacing constant type errors at
// "parse" time — the POC's expr.Validate behaviour, now intrinsic to the node, not a second walk.
// Optimize is single-pass: the caller optimizes the root and takes the result. (Promote it to a free-
// function driver only if it ever earns one — a fixpoint loop or config; a pure proxy is just
// ceremony.) Constant-ness is a *Constant type assertion (mongo's dynamic_cast<ExpressionConstant*>),
// so isConst() is not on the interface.
```

`Parse → Optimize` *is* full parse-time validation; `Eval` reuses the parsed tree. **The eval/validate
duplication that prompted the "ExprMap.Optimize?" question disappears structurally** — arity lives in
exactly one place (the node's ParseFn), used by parse, and the same node evals.

### 3.2 Registries → parser dispatch tables

The closed operator set becomes the **parser's dispatch table** (`name → ParseFn`), which is its
natural form: an unknown operator is simply a name absent from the table → loud parse error. The
catalogue / scope meta-test reads this table (the registries' real job, minus the bolted-on feel).

### 3.3 Three sub-ASTs over one `Value`

- **expr AST** — aggregation expressions (`$eq`, `$map`, `$let`, …). `Parse/Optimize/Eval`. Full
  shape-sketch grounded in mongo source: [`expr.md`](expr.md).
- **query AST** — filters (`$gt`, `$elemMatch`, `$and`, `$expr`→expr AST). `Parse/Match`. Parsing
  validates (the `query.Validate` behaviour, intrinsic). `$expr` holds an expr-AST node.
- **pipeline AST** — stages (`$match`→query AST, `$group`, `$project`→expr+projection, …).
  `Parse/Optimize/Execute` over a `Document` stream.

All three produce/consume `Value`/`Document`. Dependency: `value ← expr ← query ← pipeline`.

### 3.4 Abstraction yes, generality no ([D4])

The trap is **generality, not abstraction.** A repo-scoped mini-framework that serves *moncko's*
operators — e.g. a "declare an operator once → drives parser + generator + catalogue" facility
(§5.3) — is **sanctioned**: build it as far as it needs, extensible where it helps *in this repo's
context*. What we don't build is a general-purpose expression engine meant to serve anyone. Concrete
idiomatic Go types per operator remain the substrate; the mini-framework rides on top to kill
duplication, not to abstract for its own sake.

---

## 4. Layering & package graph

The engine is **all under `internal/`** (Go's import boundary); the only public package is the
top-level `moncko` (the `Server`/`Client` surface a consumer imports).

```
moncko (public: Server, Client, options)  ← the only exported package
   │
internal/wire (OP_MSG framing, transport) ← re-derived; POC is a pitfall-log, not code to port ([D6])
   │
internal/command (find/aggregate/update…) ← translates wire ⇆ engine; owns command-level shape/codes
   │
internal/pipeline ─ internal/query ─ internal/expr   ← the ASTs (parse / optimize / execute)
   │                                      │
   └──────── internal/value (Value, Document, Type, compare, codec) ───────┘
internal/store    (in-memory dbs/colls, raw-BSON docs, single write path, indexes)
internal/mongoerr (the ONE error-code catalogue — codes named once, §6)
internal/fault    (deterministic fault injection — moncko-specific)
internal/bsoncompare (hermetic compare oracle: closed compare Spec + DocsEqual/SeqEqual; imports only bson + stdlib)
internal/mongotest (differential harness + typed differential core + rapid generators, §5) — test-only; imports bsoncompare
```

Acyclic, same spirit as the POC's clean graph but with the value model and AST as real layers
instead of switch-walkers. `command` is the only place that knows wire shapes; the engine is pure
`Value`/`Document`.

---

## 5. Testing architecture (problem 3) — co-designed, property-first

The POC's harness was scaffolding: hand-rolled `rand` generators per surface, ad-hoc helpers. The
redesign treats testing as a first-class part of the architecture, built *with* it.

### 5.1 The differential is the primitive

One well-built core — **seed both backends, run an operation, compare** — parameterized by operation
and compare-mode (`byteExact` | `logicalOrdered`/`logicalSet` | `boundedDoubleApprox` | `errorCode` |
`oracleOKMonckoUnsupported`). Everything composes it; no per-test re-implementation.
moncko-vs-`mongo:8.0.23` is the oracle for *all* parity claims.

### 5.2 Property-based with `pgregory.net/rapid`

(`pgregory.net/rapid` is the import path for flyingmutant/rapid.) The win over hand-rolled `rand`
isn't less code — it's **shrinking**: a failure yields a *minimal* repro, not a 4-stage random
pipeline. That changes the speed of finding *and* fixing divergences. It replaces the POC's
`stress_*` generators wholesale.

### 5.3 Generators co-designed with the AST

Each operator's **parser definition** can drive **both** the parser **and** the rapid generator (and
the catalogue): a generator per node type produces well-typed expressions/filters/pipelines spanning
exactly the supported surface, plus *targeted* invalid inputs for the loud-fail paths. Generator and
parser then can't drift — same source. **[D4]:** the repo-scoped operator declaration that drives
parser + generator (+ catalogue) is sanctioned — build it as far as it needs, extensible in-context.
The only line is *generality*: scoped-and-useful, not a general framework (§3.4).

### 5.4 Model-based / stateful differential

rapid supports state machines: drive *sequences* of insert/update/find/aggregate against both
backends as a model, comparing after each step. This is how we earn trust over the **stateful**
surfaces — cursors, multi-op writes, write-result counts — that single-shot differentials miss.

### 5.5 Live vs recorded, and the build-tag gate ([D3 — resolved])

**Live property runs are the source of truth** — moncko vs real `mongo:8.0.23` (a dedicated job).
**Plus** a recorded regression corpus keyed to the *image digest* (regenerated when the pin bumps)
for the fast inner loop / CI. Trust from live; speed from the corpus.

**Every testcontainer / live-differential test is behind a build tag** (e.g. `//go:build
conformance`). `go test ./...` runs the fast unit + property + recorded-corpus suite with **no
Docker, no skips**; the tag turns on the live oracle. This replaces the POC's "loudly skip if Docker
is absent" hack — the gate is explicit and the default suite is hermetic.

---

## 6. Scope ledger & loud-fail discipline

- **One scope ledger** (the catalogue's real job): every command/operator/type/option is
  verified-parity | opted-partial | unimplemented, each row citing its differential test or its
  loud-fail. A meta-test binds the ledger to the parser dispatch tables (no drift) and to the tests
  (every parity row has a test). Its ownership model — the ledger as a first-class **definition spine**
  (`internal/catalogue`), with implementation (`Exec`) and test evidence as *attachments* — is designed
  in [`surface.md`](surface.md).
- **One error catalogue** (`mongoerr`): mongo's codes named once (the `named-error-codes` debt, paid
  by construction this time), context-aware where mongo is (the `regex-error-code-parity` lesson —
  the codec returns a typed compile failure, callers map it to 51091/51111/2). No bare literals
  scattered across packages.
- **Full parity is the default and the target.** We follow the source, so verified-parity is the
  goal for the whole source-defined surface; opted-partial and unimplemented are *named, loud*
  exceptions, never an arbitrary cap. `unimplemented-loud` is a temporary state en route to parity;
  `opted-partial` is reserved for behaviour needing an external engine we deliberately don't embed.
  Decimal128 is verified-parity (built), not opted out.
- **The oracle config bounds the surface.** Our oracle is `mongo:8.0.23` as a **standalone, no `--auth`**.
  Behaviour that config does not exhibit (replica sets, multi-document transactions, change streams,
  sharding, authentication) is out *because the oracle is — the differential would fail to set it up*
  — not because we capped it; a different oracle config (replica set / `--auth`) is a different
  contract, added then. **Define the whole surface up front; implement incrementally** — never narrow
  the *definition* to a subset (that foreclosure is how we miss things). Subsetting is allowed only
  in *implementation order*, against a complete definition.
- **Opted-partials, explicit & loud** — behaviour requiring an external engine we don't embed: the
  **JavaScript runtime** (`$where`, `$function`, `$accumulator`, `$_internalJsEmit`/mapReduce) and
  **Atlas `$search`** (an external Lucene service). Each loud-fails on contact.
- **Regex: RE2 (resolved).** `$regex`/`$regexFind*` use Go's stdlib `regexp` (RE2) — no PCRE2 engine
  embedded (the embedding options aren't good enough to justify the dependency). The RE2-vs-PCRE2
  behavioural difference is an **accepted opted-partial**: PCRE-only constructs — **backreferences,
  lookaround, and the `x`/extended flag** — are unsupported and loud-fail (a pattern RE2 cannot
  compile errors; never a wrong match). The RE2-expressible subset is verified-parity.

---

## 7. Build order & cutover

**Design holistically (this doc), build incrementally behind the differential**, in the *new* repo
(no parallel-suite limbo in the old one):

1. `value` (Value, Document, Type, compare, codec) + its differential (ordering/round-trip vs mongo).
2. `wire` + `command` + `store` minimal — the vertical slice that lets the differential harness drive
   moncko at all (insert + find-passthrough).
3. `expr` AST (parse/optimize/eval) + differential — the deep core; the POC proved this is where the
   subtlety lives.
4. `query` AST + differential.
5. `pipeline` AST (incl. the `Document` tombstone semantics — closes agg-missing-field-tombstone) +
   differential.
6. `command` breadth (aggregate/update/delete/cursors), `fault`, the scope ledger + meta-test.

**Cutover:** when the scoped surface is verified-parity, **delete the old repo, rename
`moncko-ng` → `moncko`** ([D5] confirmed — the new repo already uses module path
`github.com/greatliontech/moncko`, so the rename is a directory swap, no import churn). Fresh
history; the POC's value was the knowledge, now re-earned through differential tests.

**[D6] — the POC anchors nothing.** It is a record of *what went wrong* and the corners we found, not
a spec and not a code source. Port **as little as possible**: nothing carries verbatim by default —
not even `wire` or the comparator. We re-derive each layer from mongo (`r8.0.23`) + the differential,
and consult the POC only as a pitfall-log (e.g. legacy-`hello`/`moreToCome` for `wire`, the §2.4
ordering corners as a test checklist). If a piece turns out identical, fine — but we arrive there by
re-deriving, not by importing.

---

## 8. Decisions (resolved)

- **[D1] ✅ interface hierarchy** — `Value` is an interface with one concrete type per kind, not an
  `any`-box. Don't cripple the core up front. §2.2.
- **[D2] ✅ one model** — the matcher runs on `Value` too; no second raw-bytes path. §2.1.
- **[D3] ✅ live = truth, corpus = speed, build-tag gate** — testcontainer tests behind `//go:build
  conformance`; default `go test ./...` is hermetic (no Docker). §5.5.
- **[D4] ✅ scoped mini-framework allowed** — abstraction yes, generality no; build the operator-
  declaration facility as far as the repo needs. §3.4 / §5.3.
- **[D5] ✅ module path `github.com/greatliontech/moncko`** in the new repo. §7.
- **[D6] ✅ POC anchors nothing** — re-derive everything; the POC is a pitfall-log, not a spec or a
  code source. §7.
