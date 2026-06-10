# expr — aggregation-expression AST (shape-sketch)

> **Status: sketch, for discussion.** Companion to [`architecture.md`](architecture.md) §3. This is
> architectural discovery grounded in the observable behavior of **MongoDB 8.0**. Every
> behavioural claim is anchored to MongoDB 8.0; the differential is the final authority.
> Open design questions are marked **OPEN** and resolved when `expr` is built, not here.

## 1. What this layer is

The aggregation-expression AST: `$add`, `$map`, `$let`, `$cond`, field paths, literals — the value
language used inside `$project`/`$group`/`$addFields`/`$expr`. This is the aggregation-expression
subsystem of **MongoDB 8.0**.

Dependency (architecture §3.3): `value ← expr`. `expr` depends only on `internal/value` (it
produces/consumes `value.Value` / `value.Document`). It is later consumed by `query` (the `$expr`
match operator bridges into an `expr` node) and `pipeline` (the transform stages).

## 2. The node lifecycle — confirmed faithful to §3.1

MongoDB 8.0's base expression node defines three load-bearing operations, each a node's
own responsibility:

- **parse** — a static per-type `parse(expCtx, BSONElement, VariablesParseState)`, registered in a
  dispatch table (§4). **Parsing IS validation** (§3): arity, shape, unknown-operator, undefined-
  variable, and field-path syntax are all rejected here, before any document is seen.
- **`optimize()`** (default = identity) — returns a possibly-rewritten node;
  constant subtrees fold to a `Constant`, surfacing constant *errors* at this point (§6).
- **`evaluate(const Document& root, Variables*)`** — produces a `value.Value`.

`Parse → Optimize` is full parse-time validation; `Eval` reuses the parsed tree. The ParseFn is the
validator: malformed expressions are rejected before any document is seen, including over an empty or
zero-match collection. There is no separate validation pass to drift from evaluation.

## 3. Node taxonomy

MongoDB 8.0 dispatches a BSON argument into one of these node kinds:

| kind | trigger | notes |
|---|---|---|
| **FieldPath** | a string starting with `$` | `"$a.b"` / `"$$VAR.path"`; see corner §3.1 |
| **Constant** | any non-`$` literal scalar/value | `$const`/`$literal` are registered aliases to it |
| **Object** | a BSON object whose first field is **not** `$`-prefixed | `{a:<expr>,b:<expr>}` computed-field literal; duplicate field → `2436` |
| **Array** | a BSON array | `[<expr>,…]` |
| **Operator** | a single-`$`-field object | one Go type per operator, looked up in the dispatch table |

MongoDB 8.0 decides operator-vs-object-literal purely by **whether the first
field name starts with `$`**. An empty `{}` is the constant empty document. *(Corner to pin
differentially: mixed objects like `{a:1, $x:2}` — first field non-`$` → treated as an object
literal, then the `$x` field is validated by `ExpressionObject`.)*

### 3.1 FieldPath array-traversal corner

MongoDB 8.0 field-path evaluation: descending a dotted path through an **array** maps over its
elements, recurses into the **object** elements only, and **skips non-objects, dropping missing
results**. So `$a.b` over `a = [{b:1},{b:2},{c:9},5]` → `[1,2]`. This differs from the matcher's
array traversal (`query` layer) and is invisible to any value-layer-only test — it needs an
expression-level differential.

## 4. Dispatch table = §3.2, confirmed

In MongoDB 8.0 the "registry" is literally a string-keyed map from operator name to a parser
registration, populated at startup by registration macros — one `parse` function registered per
operator name (`add`, etc.). Each registration carries metadata:
`allowedWithApiStrict`, `allowedWithClientType`, `featureFlag`. This metadata is the natural hook for
**our scope ledger** (§9) and the **rapid generator** (architecture §5.3). There is **no schema/IDL** for
the operator set in MongoDB 8.0 — the operator surface is defined entirely by these registrations.

The Go form: a package-level `map[string]parseFn`. An unknown `$op` is simply a name absent from the
map → loud parse error. The scope meta-test reads this one table.

### Parse-time error codes (verified, → `mongoerr`)

| code | symbol / meaning | raised when |
|---|---|---|
| `15983` | expression object must have exactly one field | parsing an operator object with ≠1 field |
| `168` | `InvalidPipelineOperator` — unrecognized `$op` | parsing an unknown `$op` name |
| `16020` | fixed-arity mismatch (`takes exactly N arguments`) | a fixed-arity operator gets the wrong argument count |
| `17276` | use of undefined variable | resolving an unknown variable name at parse time |
| `16872` | empty field-path / bad `$`-name | parsing an empty field-path / bad `$`-name |
| `2436` | duplicate field in object literal | parsing an object literal with a duplicate field |
| `17064` | duplicate operator registration (startup massert) | a duplicate operator is registered at startup |

## 5. Variables & EvalCtx

In MongoDB 8.0 a variable `Id` is an `int64`; **negative Ids are system variables**:
`$$ROOT=-1`, `$$REMOVE=-2`, `$$SEARCH_META=-3`, `$$NOW=-4`, `$$CLUSTER_TIME=-5`,
… ; non-negative Ids are user variables.

Resolution is split parse-time / eval-time:
- **parse:** a parse-state maps `name → Id`. `defineVariable`
  allocates a *fresh* Id per definition (so re-using a name shadows correctly);
  `getVariable` uasserts `17276` on an unknown name. `$let`/`$map`/`$filter`/
  `$reduce` parse their body under a child scope.
- **eval:** `Variables` is an `Id → Value` scratch map seeded with system vars + bound user vars.

Go shape: `EvalCtx ≈ { root *value.Document; vars *Variables }`, mirroring
`evaluate(const Document& root, Variables*)`. `$$REMOVE` evaluates to `value.Missing`.

## 6. Constant folding (`optimize`) and its boundary

MongoDB 8.0's n-ary `optimize()` optimizes each child; **if all children are
constant, it calls `evaluate()` and replaces the node with the resulting `Constant`** — so
`{$add:[1,"x"]}` raises its type error *during optimize*, identical to what eval would raise. It also
flattens associative same-operator nests (`$add(a,$add(b,c))` → `$add(a,b,c)`) and folds runs of
consecutive constants per associativity/commutativity. Per-operator overrides add `$and`/`$or`
short-circuit + dead-branch elimination, `$cond`/`$switch` live-branch folding, and
field-path optimize folding `$$REMOVE` → constant Missing.

**Folding boundary:** fold through constants and
*query-constant* system variables (`$$NOW`), **never** through a field path or a non-constant
variable. MongoDB 8.0 additionally *suppresses* the system-var fold when the SBE plan cache is on
— **moncko has no plan cache, so this suppression does not apply**; we fold
query-constants freely (same observed value within a query).

## 7. Cross-operator sharing — **OPEN** (the §3.4 mini-framework call)

MongoDB 8.0 shares behaviour via a template-class hierarchy: `ExpressionNary` →
`ExpressionVariadic` / `ExpressionRangedArity` / `ExpressionFixedArity<Sub,N>` →
`ExpressionSingleNumericArg` / `ExpressionTwoNumericArgs` — sharing
argument parsing, the `16020` arity check, nary folding, the
single-array-argument unwrap, and associativity/commutativity flags.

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
   `isExpr()` marker** (cf. `value.Value.isValue()`). Sealing needs one unexported method, and the
   established marker idiom lets behaviour remain plain methods. Promote `Optimize` to a free-function
   driver only if it ever stops being a pure pass-through (a fixpoint loop, an optimization config,
   error-context wrapping); mongo's expression
   optimize is single-pass per node today, so there is nothing to orchestrate.

```go
type Expr interface {
    Eval(*EvalCtx) (value.Value, error) // per-node: called by projection, $expr, stages
    Optimize() (Expr, error)            // per-node fold; default (shared base) folds iff all children const
    isExpr()                            // seals the interface to package expr
}
```

Constant-ness is "is the node a `*Constant`?" — a type assertion mirroring MongoDB 8.0's
`dynamic_cast` to its constant-expression type — so `isConst()` is gone. The shared base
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
  `$_internalJsEmit` (the MongoDB 8.0 server-side-JavaScript expressions).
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

## References (MongoDB 8.0)

- Aggregation-expression base node — registration, arity templates, dispatch, parse-time validation,
  optimize, field paths.
- Variables — `Variables`, `VariablesParseState`, system var Ids.
