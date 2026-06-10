# $jsonSchema query operator not implemented (deferred — large subsystem)

Lands: when the JSON Schema match subsystem is undertaken (deferred — pure-logic but a whole validation
subsystem, ~31 keywords; no hard blocker)

## The gap

`internal/catalogue/query.go:122` declares `$jsonSchema` as `failLoud` ("schema query"): the oracle ACCEPTS
`{$jsonSchema: {…}}` in a find filter (validating each document against the schema) while moncko loud-fails `115`.

## mongod semantics (evidence)

`src/mongo/db/matcher/schema/json_schema_parser.cpp` (~2000 lines) parses JSON Schema (Draft 4 + MongoDB
extensions: `bsonType`, `encrypt`) into a tree of `$_internalSchema*` match nodes. The keyword surface is large —
~31 keywords: `type`/`bsonType`, `properties`/`required`/`additionalProperties`/`patternProperties`,
`enum`, `allOf`/`anyOf`/`oneOf`/`not`, `pattern`/`minLength`/`maxLength`, `minItems`/`maxItems`/`uniqueItems`/
`items`, `minProperties`/`maxProperties`, `minimum`/`maximum`/`multipleOf`, … The `$_internalSchema*` operators
moncko currently loud-fails alongside `$jsonSchema` (`internal/catalogue/query.go`, the `$_internalSchema*` rows)
are exactly the building blocks `$jsonSchema` desugars to.

## Why DEFERRED (not hard-blocked)

There is NO external-engine blocker (unlike geo/fts/js) — it is pure logic. It is deferred because it is a whole
subsystem: a faithful JSON Schema parser plus ~12 `$_internalSchema*` match nodes, each with its own type/array/
object semantics and error codes. It is a major project, not a low-hanging parity win.

## On resolution

Implement the JSON Schema parser → the `$_internalSchema*` match nodes (binding those internal operators as the
building blocks), then bind `$jsonSchema`; differential against the oracle across the keyword surface; remove the
relevant `failLoud` rows in `internal/catalogue/query.go` and delete this doc.
