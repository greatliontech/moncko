# Date arithmetic in $add / $subtract

Lands: when $add/$subtract date semantics are implemented

## Context

`internal/expr/arith.go` implements $add/$subtract over the numeric (int/long/double)
types. mongod additionally gives $add and $subtract **date** semantics
(`expression.cpp`):

- `$add` allows **at most one** Date operand; the numeric operands sum as milliseconds and
  the result is a Date (a second Date operand errors, 16612).
- `$subtract` supports `Date - Date` (→ a long count of milliseconds), `Date - number`
  (→ a Date), and errors `can't $subtract <T> from Date` / `... from <T>` otherwise; date
  overflow is an Overflow error.

These are not implemented. ($multiply/$divide/$mod never accept dates — a date operand
there is a plain TypeMismatch, which moncko already produces.)

## Current behavior (loud, never silently wrong)

- `$add`/`$subtract` return a loud `Unimplemented` (CommandNotSupported) when a Date
  operand is encountered on the date path — never a silent wrong result.
- The arithmetic differential generator (`TestDiffArithmeticRapid`) excludes Date operands,
  so the differential stays on the implemented numeric surface.

## When resolved

- Implement the date arms of $add/$subtract (millisecond integer math + the one-date /
  overflow rules), drop the Date guards in `internal/expr/arith.go`, and include Date
  operands in the arithmetic generator.
- Promote this rationale into `expr.md` and delete this file.

## References

- `internal/expr/arith.go` (the $add/$subtract Date guards).
- mongo v8.0 `src/mongo/db/pipeline/expression.cpp` (AddState::addToDateValue, ExpressionSubtract::apply).
