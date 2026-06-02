package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// validateHint enforces the one observable effect of an index `hint` that a scan-based engine must
// reproduce: a hint that resolves to no existing index is BadValue (matching mongod). A hint otherwise
// only selects a query plan — it never changes which documents match — so moncko (which has no query
// planner) validates it and then IGNORES it; the result is identical to running without the hint. An
// absent hint (a zero RawValue, e.g. from Lookup of a missing field) is a no-op. find / count /
// aggregate / findAndModify pass it as a command-level error; update / delete carry a per-statement
// hint, so the returned *CommandError becomes a per-statement write error there.
func (d *Dispatcher) validateHint(ns string, hint bson.RawValue) *mongoerr.CommandError {
	if hint.Type == 0 { // absent
		return nil
	}
	if d.store.HintMatchesIndex(ns, hint) {
		return nil
	}
	return mongoerr.New(mongoerr.CodeBadValue, "hint provided does not correspond to an existing index")
}
