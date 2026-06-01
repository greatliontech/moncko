# expr — aggregation-expression AST (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §3. This is
> architectural discovery grounded in the **mongo v8.0 source** (`~/repos/github.com/mongodb/mongo`,
> branch `v8.0`) and cross-checked against the POC pitfall-log — **not** a port of either. Every
> behavioural claim cites a source location (`file:line`); the differential is the final authority.
> Open design questions are marked **OPEN** and resolved when `expr` is built, not here.

## 1. What this layer is

The aggregation-expression AST: `$add`, `$map`, `$let`, `$cond`, field paths, literals — the value
language used inside `$project`/`$group`/`$addFields`/`$expr`. mongo's home is
`src/mongo/db/pipeline/expression.{h,cpp}`.

Dependency (architecture §3.3): `value ← expr`. `expr` depends only on `internal/value` (it
produces/consumes `value.Value` / `value.Document`). It is later consumed by `query` (the `$expr`
match operator bridges into an `expr` node) and `pipeline` (the transform stages).

## 2. The node lifecycle — confirmed faithful to §3.1

mongo's base `Expression` (`expression.h:207`) defines three load-bearing operations, each a node's
own responsibility:

- **parse** — a static per-type `parse(expCtx, BSONElement, VariablesParseState)`, registered in a
  dispatch table (§4). **Parsing IS validation** (§3): arity, shape, unknown-operator, undefined-
  variable, and field-path syntax are all rejected here, before any document is seen.
- **`optimize()`** (`expression.h:244`, default = identity) — returns a possibly-rewritten node;
  constant subtrees fold to a `Constant`, surfacing constant *errors* at this point (§6).
- **`evaluate(const Document& root, Variables*)`** (`expression.h:270`) — produces a `value.Value`.

`Parse → Optimize` is full parse-time validation; `Eval` reuses the parsed tree. The POC's two-walker
design (its `internal/expr/expr.go` eval-walker **plus** a separate `validate.go`) collapses: the
ParseFn is the validator. The POC's own `docs/issues/parse-time-query-validation.md` records this as
the deepest expr lesson — it validated *lazily, per-document*, so a malformed expression over an
empty/zero-match collection wrongly returned empty instead of erroring; it then had to retrofit
`expr.Validate` as a second pass. Our design makes that retrofit structurally impossible.

## 3. Node taxonomy

`parseOperand` (`expression.cpp:337`) dispatches a BSON argument into one of these node kinds:

| kind | trigger | notes |
|---|---|---|
| **FieldPath** | a string starting with `$` (`expression.cpp:342`) | `"$a.b"` / `"$$VAR.path"`; see corner §3.1 |
| **Constant** | any non-`$` literal scalar/value (`expression.cpp:350`) | `$const`/`$literal` are registered aliases to it (`expression.cpp:1327`) |
| **Object** | a BSON object whose first field is **not** `$`-prefixed (`expression.cpp:216`) | `{a:<expr>,b:<expr>}` computed-field literal; duplicate field → `2436` |
| **Array** | a BSON array (`expression.cpp:347`) | `[<expr>,…]` |
| **Operator** | a single-`$`-field object (`expression.cpp:211`) | one Go type per operator, looked up in the dispatch table |

`parseObject` (`expression.cpp:204`) decides operator-vs-object-literal purely by **whether the first
field name starts with `$`**. An empty `{}` is the constant empty document. *(Corner to pin
differentially: mixed objects like `{a:1, $x:2}` — first field non-`$` → treated as an object
literal, then the `$x` field is validated by `ExpressionObject`.)*

### 3.1 FieldPath array-traversal corner

`ExpressionFieldPath::evaluate` (`expression.cpp:2662`) with `evaluatePath`/`evaluatePathArray`
(`expression.cpp:2640`, `:2623`): descending a dotted path through an **array** maps over its
elements, recurses into the **object** elements only, and **skips non-objects, dropping missing
results**. So `$a.b` over `a = [{b:1},{b:2},{c:9},5]` → `[1,2]`. This differs from the matcher's
array traversal (`query` layer) and is invisible to any value-layer-only test — it needs an
expression-level differential.

## 4. Dispatch table = §3.2, confirmed

The "registry" is literally `StringMap<ParserRegistration> parserMap` (`expression.cpp:274`),
populated at startup by macros — `REGISTER_STABLE_EXPRESSION(add, ExpressionAdd::parse)`
(`expression.cpp:360`+). Each registration carries metadata (`expression.cpp:220`):
`allowedWithApiStrict`, `allowedWithClientType`, `featureFlag`. This metadata is the natural hook for
**our scope ledger** (§9) and the **rapid generator** (architecture §5.3). There is **no IDL** for
the operator set — the `.idl` in this dir is FLE-only.

The Go form: a package-level `map[string]parseFn`. An unknown `$op` is simply a name absent from the
map → loud parse error. The scope meta-test reads this one table.

### Parse-time error codes (verified, → `mongoerr`)

| code | symbol / meaning | site |
|---|---|---|
| `15983` | expression object must have exactly one field | `expression.cpp:295` |
| `168` | `InvalidPipelineOperator` — unrecognized `$op` | `expression.cpp:305` |
| `16020` | fixed-arity mismatch (`takes exactly N arguments`) | `expression.h:647` (via `:569`) |
| `17276` | use of undefined variable | `variables.cpp:499` |
| `16872` | empty field-path / bad `$`-name | `expression.cpp:2531` |
| `2436` | duplicate field in object literal | `expression.cpp:2436` |
| `17064` | duplicate operator registration (startup massert) | `expression.cpp:283` |

## 5. Variables & EvalCtx

`Variables::Id = int64` (`variables.h:67`); **negative Ids are system variables**
(`variables.h:109`): `$$ROOT=-1`, `$$REMOVE=-2`, `$$SEARCH_META=-3`, `$$NOW=-4`, `$$CLUSTER_TIME=-5`,
… ; non-negative Ids are user variables.

Resolution is split parse-time / eval-time:
- **parse:** `VariablesParseState` (`variables.h:304`) maps `name → Id`. `defineVariable`
  (`variables.cpp:470`) allocates a *fresh* Id per definition (so re-using a name shadows correctly);
  `getVariable` (`variables.h:331`) uasserts `17276` on an unknown name. `$let`/`$map`/`$filter`/
  `$reduce` parse their body under a child scope (`expression.cpp:3030`, `:3136`, `:2831`, `:4710`).
- **eval:** `Variables` is an `Id → Value` scratch map seeded with system vars + bound user vars.

Go shape: `EvalCtx ≈ { root *value.Document; vars *Variables }`, mirroring
`evaluate(const Document& root, Variables*)`. `$$REMOVE` evaluates to `value.Missing`.

## 6. Constant folding (`optimize`) and its boundary

`ExpressionNary::optimize()` (`expression.cpp:4192`): optimizes each child; **if all children are
constant, it calls `evaluate()` and replaces the node with the resulting `Constant`** — so
`{$add:[1,"x"]}` raises its type error *during optimize*, identical to what eval would raise. It also
flattens associative same-operator nests (`$add(a,$add(b,c))` → `$add(a,b,c)`) and folds runs of
consecutive constants per associativity/commutativity. Per-operator overrides add `$and`/`$or`
short-circuit + dead-branch elimination, `$cond`/`$switch` live-branch folding, and
`ExpressionFieldPath::optimize` folding `$$REMOVE` → constant Missing (`expression.cpp:2580`).

**Folding boundary** (POC `parse-time-query-validation.md` #2 + source): fold through constants and
*query-constant* system variables (`$$NOW`), **never** through a field path or a non-constant
variable. mongo additionally *suppresses* the system-var fold when the SBE plan cache is on
(`expression.cpp:2585`) — **moncko has no plan cache, so this suppression does not apply**; we fold
query-constants freely (same observed value within a query).

## 7. Cross-operator sharing — **OPEN** (the §3.4 mini-framework call)

mongo shares behaviour via a template-class hierarchy: `ExpressionNary` (`expression.h:520`) →
`ExpressionVariadic` (`:581`) / `ExpressionRangedArity` (`:621`) / `ExpressionFixedArity<Sub,N>`
(`:639`) → `ExpressionSingleNumericArg` (`:854`) / `ExpressionTwoNumericArgs` (`:884`) — sharing
argument parsing (`parseArguments`, `expression.cpp:322`), the `16020` arity check, nary folding, the
single-array-argument unwrap (`expression.h:674`), and associativity/commutativity flags.

We need the idiomatic-Go equivalent **without porting the hierarchy** (architecture §3.4: abstraction
yes, generality no). Candidate shapes:
- **(a) generic base types** — `fixedArity[N]`, `variadic`, embedded by each operator struct; closest
  to mongo, shares the most, but leans on a small type lattice.
- **(b) helper functions** — the ParseFn calls `parseFixed(el, 2)` / `foldConstants(children)`
  directly; most explicit, least magic, some repetition per operator.
- **(c) declarative spec struct** — a per-operator descriptor (name, arity, operand kinds, eval fn)
  the framework interprets; drives parser + generator + ledger from one declaration (architecture
  §5.3), but is the most "framework".

Trade-off axis is explicit-and-verbose ↔ declarative-and-compact. **Resolved (deferred-with-principle):**
one operator-declaration facility shared by `expr`+`query`, exposing per-operator arity/operand-shape
(+ `query`'s traversal mode, query.md §5) so the parser, the rapid generator, and the scope ledger
read one source. **Start concrete** — per-operator structs + a few shared bases/helpers, i.e. (a)/(b)
— and **extract the declarative spec (c) only once several real operators prove the duplication**
("promote only when earned", as with the `Optimize` driver §8). Pre-committing to (c) before the
shape is known would be building the framework first; the concrete base/helper shape is a build-time
detail decided with code in front of us.

## 8. The node interface — **RESOLVED** (amended into architecture.md §3.1)

§3.1's original sketch was `{ Eval; isConst() }` + a *free* `Optimize(Expr)` function. Two changes:

1. **`Optimize` is a per-node method, not a free function.** It is per-node overridable (And/Or
   short-circuit, Cond branch-fold, FieldPath `$$REMOVE`→Missing); a free function would re-centralize
   that in a type switch, defeating "the node owns its lifecycle."
2. **Both `Eval` and `Optimize` are exported methods; the interface is sealed by an unexported
   `isExpr()` marker** (cf. `value.Value.isValue()`). An earlier draft hid the hooks (`optimize()`
   unexported) behind exported free-function proxies — but a pure proxy is ceremony: sealing needs one
   unexported method *either way*, so spend it on the established marker idiom and expose behaviour as
   plain methods. Promote `Optimize` to a free-function driver only if it ever stops being a pure
   pass-through (a fixpoint loop, an optimization config, error-context wrapping); mongo's expression
   optimize is single-pass per node today, so there is nothing to orchestrate.

```go
type Expr interface {
    Eval(*EvalCtx) (value.Value, error) // per-node: called by projection, $expr, stages
    Optimize() (Expr, error)            // per-node fold; default (shared base) folds iff all children const
    isExpr()                            // seals the interface to package expr
}
```

Constant-ness is "is the node a `*Constant`?" — a type assertion mirroring mongo's
`dynamic_cast<ExpressionConstant*>` (`expression.cpp:4197`) — so `isConst()` is gone. The shared base
(§7) naturally provides `isExpr()` + the default `Optimize`, so an operator implements only `Eval`
(and overrides `Optimize` when it has special rewrites). A `serialize` method may join later (mongo
requires it for query-shape/explain); not needed for the first eval-path slice.

## 9. Scope — full parity is the default

Per architecture §0/§6 (corrected): the **default is verified-parity for the entire source-defined
expression operator set** — arithmetic, array, set, string, date, type, conditional, comparison,
object, trigonometric, bitwise, and accumulator-as-expression (the non-JS ones: `$sum`, `$avg`,
`$min`, `$max`, `$push`, …). The scope ledger is a **status map of the full surface**, not a curated
subset; `unimplemented-loud` is a temporary state on the road to parity.

**The only `expr`-level deferrals:**
- **JS-backed** (opted-partial until a JS runtime is embedded, if ever): `$function`, `$accumulator`,
  `$_internalJsEmit` (`src/mongo/db/pipeline/expression_function.*`, `expression_js_emit.*`).
- **regex family** — `$regexFind`/`$regexFindAll`/`$regexMatch` — use Go-stdlib **RE2** (resolved,
  architecture.md §6); PCRE-only constructs (backreferences, lookaround, the `x` flag) are an accepted
  opted-partial and loud-fail. (Not a deferral — the RE2-expressible subset is verified-parity.)

`CodeWScope` is **stored and ordered at parity already** (value model); only *executing* it needs JS,
so its evaluation is the JS deferral, not its representation.

## 10. §3 thesis verdict

Survives contact with the source, with one refinement: dispatch table ✅, one-Go-type-per-operator
✅, parse = validation ✅, optimize folds-and-surfaces-errors ✅ — but `optimize` must be a per-node
**method** (§8), and `isConst` becomes a `*Constant` type-assert. The registration metadata is the
ledger + generator hook (§4).

## 11. Open questions (resolve at expr build start)

1. First verified-parity operator slice to build behind the differential (which families first).

*(Resolved: regex = RE2, PCRE-only constructs opted-partial-loud — architecture.md §6.)*

*(Resolved: §7 sharing mechanism — deferred-with-principle, start concrete / extract when earned;
§8 interface — exported `Eval`/`Optimize` methods + `isExpr()` seal.)*

## References (mongo v8.0)

- `src/mongo/db/pipeline/expression.h` — base class, registration macros, arity templates.
- `src/mongo/db/pipeline/expression.cpp` — dispatch, parse-time validation, optimize, field paths.
- `src/mongo/db/pipeline/variables.{h,cpp}` — `Variables`, `VariablesParseState`, system var Ids.
- POC pitfall-log: `docs/issues/parse-time-query-validation.md`, `named-error-codes.md` (old repo).
