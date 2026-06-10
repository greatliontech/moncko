# Tailable and awaitData cursors

Lands: when tailable / awaitData cursor semantics are implemented

## Why this exists

MongoDB 8.0 allows `getMore.maxTimeMS` only for awaitData cursors. moncko currently
loud-fails `find.tailable` and `find.awaitData`, so no reachable cursor can legally accept
`getMore.maxTimeMS`.

Until moncko models tailable / awaitData cursors, `getMore.maxTimeMS` must fail loudly instead of being
accepted as a no-op. The full implementation needs the cursor state and blocking `getMore` behavior for
awaitData, including timeout handling and the collection semantics tailable cursors require.

## Close Criteria

- `find.tailable` / `find.awaitData` parse and produce faithful cursor state where MongoDB standalone
  supports them.
- `getMore.maxTimeMS` is accepted only for awaitData cursors and rejected for non-awaitData cursors.
- Differential tests cover non-awaitData rejection, awaitData timeout behavior, and inserted-data wakeup
  behavior.
