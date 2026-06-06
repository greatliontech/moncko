package command

import (
	"math"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/wire"
	"go.mongodb.org/mongo-driver/v2/bson"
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

var commandSafeInt64MaxTimeMS = newFieldSet("aggregate", "count", "find", "getmore")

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
		if key == req.Command || fields[key] {
			continue
		}
		if genericArgs[key] {
			if err := validateGenericArg(req.Command, req.Body, key); err != nil {
				return err
			}
			continue
		}
		return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", req.Command, key)
	}
	return nil
}

func validateNestedFields(doc bson.Raw, path string, fields fieldSet) error {
	elems, err := doc.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed "+path+" document")
	}
	for _, e := range elems {
		if !fields[e.Key()] {
			return mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '%s.%s' is an unknown field.", path, e.Key())
		}
	}
	return nil
}

func rejectUnsupportedOptions(body bson.Raw, command string, options ...string) error {
	for _, opt := range options {
		if present(body, opt) {
			return mongoerr.Unimplemented(command + " option " + opt)
		}
	}
	return nil
}

// unsupportedCommandOptions maps each command (lower-cased wire name) to the top-level options it
// loud-fails — both opted-partial and unimplemented-backlog, since both reject on presence — derived once
// from the command spine (docs/design/surface.md §13.3). It is the single source the loud-fail validation
// reads; there is no hand-maintained second copy.
var unsupportedCommandOptions = deriveUnsupportedCommandOptions()

func deriveUnsupportedCommandOptions() map[string][]string {
	out := make(map[string][]string, len(commandMetas))
	for wire, meta := range commandMetas {
		if u := meta.Unsupported(); len(u) > 0 {
			out[wire] = u
		}
	}
	return out
}

// rejectUnsupportedCommandOptions loud-fails the first present unsupported option of command. command is
// the DISPLAY name (e.g. "findAndModify") used in the error message; the unsupported set is looked up by
// its lower-cased wire name (the spine key).
func rejectUnsupportedCommandOptions(body bson.Raw, command string) error {
	return rejectUnsupportedOptions(body, command, unsupportedCommandOptions[strings.ToLower(command)]...)
}

func validateLenientGenericArgs(body bson.Raw) error {
	elems, err := body.Elements()
	if err != nil {
		return mongoerr.New(mongoerr.CodeBadValue, "malformed command document")
	}
	for _, e := range elems {
		if !genericArgs[e.Key()] {
			continue
		}
		if err := validateGenericArg("", body, e.Key()); err != nil {
			return err
		}
	}
	return nil
}

func validateGenericArg(command string, body bson.Raw, key string) error {
	switch key {
	case "maxTimeMS":
		if commandSafeInt64MaxTimeMS[strings.ToLower(command)] {
			_, _, err := nonNegativeSafeInt64Arg(body, key)
			return err
		}
		return validateMaxTimeMS(body, key, math.MaxInt32)
	case "maxTimeMSOpOnly":
		return validateMaxTimeMS(body, key, int64(math.MaxInt32)+100)
	default:
		return nil
	}
}

func validateMaxTimeMS(body bson.Raw, key string, max int64) error {
	rv, err := body.LookupErr(key)
	if err != nil {
		return nil
	}
	if !rv.IsNumber() {
		return mongoerr.Newf(mongoerr.CodeBadValue, "%s must be a number", key)
	}
	n := safeNumberLong(rv)
	if n < 0 || n > max {
		return mongoerr.Newf(mongoerr.CodeBadValue, "%d value for %s is out of range [0, %d]", n, key, max)
	}
	if rv.Type == bson.TypeDouble {
		d := rv.Double()
		if math.Floor(d) != d {
			return mongoerr.Newf(mongoerr.CodeBadValue, "%s has non-integral value", key)
		}
	}
	return nil
}
