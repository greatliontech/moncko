package command

import (
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
)

// fieldSet is a set of accepted field names.
type fieldSet map[string]bool

func newFieldSet(names ...string) fieldSet {
	s := make(fieldSet, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

// genericArgs are the command arguments every command tolerates (mongo idl/generic_argument.idl,
// strict:false): never an unknown-field error on any command.
var genericArgs = newFieldSet(
	"apiVersion", "apiStrict", "apiDeprecationErrors", "$db", "maxTimeMS", "readConcern",
	"writeConcern", "lsid", "clientOperationKey", "txnNumber", "autocommit", "startTransaction",
	"stmtId", "comment", "$readPreference", "$clusterTime", "$audit", "$client", "$configServerState",
	"allowImplicitCollectionCreation", "$oplogQueryData", "$queryOptions", "$replData",
	"databaseVersion", "help", "shardVersion", "tracking_info", "coordinator", "maxTimeMSOpOnly",
	"usesDefaultMaxTimeMS", "$configTime", "$topologyTime", "txnRetryCounter", "mayBypassWriteBlocking",
	"expectPrefix", "requestGossipRoutingCache", "startOrContinueTransaction",
)

// validateFields enforces mongod's strict per-command field parsing: a top-level field that is not the
// command-name field, a generic command argument, or one of the command's own fields is rejected as
// an unknown field (IDLUnknownField, 40415). Strict command wrappers call this before parsing detailed
// argument semantics, so a command cannot be executable through one table while validated through another.
func validateFields(req *wire.Request, fields fieldSet) error {
	elems, err := req.Body.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed command document")
	}
	for _, e := range elems {
		key := e.Key()
		if key == req.Command || genericArgs[key] || fields[key] {
			continue
		}
		return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", req.Command, key)
	}
	return nil
}
