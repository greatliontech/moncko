// Package mongoerr is moncko's single catalogue of MongoDB error codes and the command-error reply
// shape (architecture §6). The full set of named codes mirrors mongo's error_codes.yml in codes.go;
// callers never write a bare integer literal. Constructors are added here as commands need them.
package mongoerr

import (
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Code is a MongoDB error code — the numeric `code` field of a failed command reply. The complete
// named set is in codes.go (generated from error_codes.yml).
type Code int32

// Name returns the mongod codeName for c (the `codeName` field of an error reply), or "" if unknown.
func (c Code) Name() string { return codeNames[c] }

// CommandError is a coded command failure. Handlers return it on failure; the dispatcher renders it
// to the {ok:0, errmsg, code, codeName} reply mongod sends. codeName is derived from Code, so the
// two can never drift.
type CommandError struct {
	Code    Code
	Message string
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("%s (%d): %s", e.Code.Name(), int32(e.Code), e.Message)
}

// Reply renders the error as the command reply document mongod returns for a failed command. `ok` is
// the double 0.0 mongod emits.
func (e *CommandError) Reply() bson.D {
	return bson.D{
		{Key: "ok", Value: float64(0)},
		{Key: "errmsg", Value: e.Message},
		{Key: "code", Value: int32(e.Code)},
		{Key: "codeName", Value: e.Code.Name()},
	}
}

// New builds a coded command error.
func New(code Code, msg string) *CommandError { return &CommandError{Code: code, Message: msg} }

// Newf builds a coded command error with a formatted message.
func Newf(code Code, format string, a ...any) *CommandError {
	return &CommandError{Code: code, Message: fmt.Sprintf(format, a...)}
}

// CommandNotFound is the loud error for a command absent from the dispatch table (the trichotomy's
// unimplemented-loud — never a silent {ok:1}).
func CommandNotFound(name string) *CommandError {
	return Newf(CodeCommandNotFound, "no such command: '%s'", name)
}

// CommandNotSupported is the loud error for a command moncko recognizes (a real MongoDB command)
// but does not implement — distinct from CommandNotFound, which is for commands that do not exist.
// It is never a wrong result and is never shipped as parity; it marks the unimplemented-loud state.
func CommandNotSupported(name string) *CommandError {
	return Newf(CodeCommandNotSupported, "moncko: command '%s' is recognized but not yet implemented", name)
}

// Unimplemented is the loud error for a recognized feature/option moncko does not yet handle (e.g.
// a query filter before the matcher lands) — the unimplemented-loud state, never a wrong result.
func Unimplemented(feature string) *CommandError {
	return Newf(CodeCommandNotSupported, "moncko: %s is not yet implemented", feature)
}

// DuplicateKey is the E11000 error for inserting a document whose _id already exists in the
// collection (the message text is non-contractual; the code is what parity pins).
func DuplicateKey(ns string) *CommandError {
	return Newf(CodeDuplicateKey, "E11000 duplicate key error collection: %s index: _id_", ns)
}

// CursorNotFound is returned by getMore for a cursor id that is unknown or already exhausted.
func CursorNotFound(id int64) *CommandError {
	return Newf(CodeCursorNotFound, "cursor id %d not found", id)
}

// Internal wraps an unexpected failure (e.g. a reply that fails to marshal).
func Internal(msg string) *CommandError { return New(CodeInternalError, msg) }
