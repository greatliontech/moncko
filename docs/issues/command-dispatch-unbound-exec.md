# command dispatch must route unbound atoms through Registry.Dispatch, not Entry().Exec

Lands: when the command family migrates to `surface.Bind` (docs/design/surface.md §11.3)

## Context

`surface.Registry.Entry(name)` returns `(Entry[T], true)` for any **declared** atom, including a
declared-but-**unbound** one (the spine model: a recognized atom with no implementation, which
`Dispatch` routes to a loud `Unimplemented`; docs/design/surface.md §3, §6). For an unbound atom the
returned `Entry.Exec` is the zero value of the family's `Exec` type — for `command` that is a nil
`handlerFunc`.

`command.Dispatcher.dispatch` (`internal/command/command.go`) resolves the handler via `Entry()` and
calls it directly:

```go
entry, ok := commandRegistry.Entry(strings.ToLower(req.Command))
if !ok {
    return nil, mongoerr.CommandNotFound(req.Command)
}
return entry.Exec(d, req)
```

Today `commandRegistry` is built by `surface.NewRegistry`, where **every declared atom is bound**, so
`entry.Exec` is always non-nil and this is safe. It is the **only** `Entry().Exec` caller in the tree
(other families dispatch through `Registry.Dispatch`).

## The fault (reachable only after the command Bind migration)

When `command` migrates to `surface.Bind` (surface.md §11.3) and declares **unbound** commands
(recognized-but-unimplemented), dispatching such a command makes `Entry()` return `ok=true` with a nil
`handlerFunc`; `entry.Exec(d, req)` is then a **nil-func call → panic**, bypassing the §6 three-way
routing that should return a loud `Unimplemented` (115). The recognized-but-unbuilt branch would leak as
a hard panic instead of a loud error — a trust violation (architecture §0).

## Fix (at the command Bind migration)

Route `command.dispatch` through `Registry.Dispatch` (the three-way path), not `Entry().Exec`:

- `Dispatch(loweredName)` returns the bound handler, or the family's `unimplemented` error for a
  declared-unbound command, or the `unknown` error for an unrecognized one.
- Preserve the two existing command semantics: the **case-insensitive match** (dispatch on the
  lower-cased command name) and the **original-case** `CommandNotFound(req.Command)` message. The
  registry's `unknown`/`unimplemented` funcs receive the *lower-cased* name passed to `Dispatch`, so the
  message case must be reconciled (keep the original-case not-found at the call site, or carry the
  original token into the routing funcs).
- Add regression tests: an **unbound declared command** dispatches to `Unimplemented` (115), not a nil
  panic; an **unknown command** still returns `CommandNotFound`; a **bound command** is unchanged.

## Note

`Registry.Entry()` stays a metadata accessor; execution must go through `Registry.Dispatch`. If a second
`Entry().Exec` caller appears before this lands it inherits the same hazard — grep `\.Entry(` at
migration.
