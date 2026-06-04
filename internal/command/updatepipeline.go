package command

import (
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/update"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// allowedUpdatePipelineStages are the aggregation stages valid inside a pipeline-style update: the
// SingleDocumentTransformation stages (mongo's isAllowedWithinUpdatePipeline,
// document_source_single_document_transformation.cpp). Every other stage is rejected with
// InvalidOptions (pipeline_executor.cpp's validation loop).
var allowedUpdatePipelineStages = map[string]bool{
	"$addFields": true, "$set": true, "$project": true, "$unset": true,
	"$replaceRoot": true, "$replaceWith": true,
}

// buildUpdatePipeline compiles the array form of an update (`u`) into an update.PipelineApplier
// (injected into update.Parse). It mirrors mongod's pipeline-update parse order exactly: the whole
// pipeline is FULLY parsed first via the shared aggregate parser — so any stage's own content error
// (an unrecognized name → UnknownStage; a $set path conflict → 40176; a bad stage spec) surfaces in
// stage order, just as mongod's Pipeline::parse runs before the allow-check — and only then is the
// allow-check applied (mongod's PipelineExecutor validation loop): every stage must be one of the six
// SingleDocumentTransformation stages, else the first violation is InvalidOptions (72) "<stage> is not
// allowed to be used within an update". An empty pipeline compiles to the identity (a noop update).
//
// (Unrecognized stage names are also caught earlier, at command parse, by liteParseUpdatePipeline,
// which fails the whole command — mongod's LiteParsedPipeline. By the time this runs per statement the
// names are all known, so parsePipeline's own unknown-name path is not reached for the update command.)
func (d *Dispatcher) buildUpdatePipeline(db string, spec bson.RawValue) (update.PipelineApplier, error) {
	pc := &pipeCtx{store: d.store, db: db}
	return buildUpdatePipelineInScope(pc, spec, nil)
}

func buildUpdatePipelineInScope(pc *pipeCtx, spec bson.RawValue, vars *expr.Vars) (update.PipelineApplier, error) {
	spc := *pc
	spc.vars = vars
	// parsePipeline is the canonical validator: it runs the full mongod parse (lite-parse stage names →
	// UnknownStage, full content parse in stage order, position checks) so every content error and its
	// ORDERING is faithful and outranks the allow-check below (mongod's Pipeline::parse runs before the
	// PipelineExecutor allow-check). Its compiled stageFns are not used — the update pipeline re-binds the
	// allowed stages as Document-level executors (chainUpdateStage) so stages pass value.Documents, not
	// BSON, between them, preserving the tombstone slots mongod's agg Document keeps (a field removed by
	// one stage and re-added by a later one stays in its original position — a BSON round-trip would drop
	// the slot and re-append it, reordering the document and falsely counting it as modified).
	if _, err := parsePipeline(&spc, spec); err != nil {
		return nil, err
	}
	arr, _ := spec.ArrayOK() // spec is an array (Parse dispatches here only for one) and parsed cleanly above
	elems, _ := bson.Raw(arr).Elements()
	stages := make([]docStage, 0, len(elems))
	for _, e := range elems {
		sd, _ := e.Value().DocumentOK()
		fields, _ := bson.Raw(sd).Elements() // exactly one field — parsePipeline enforced StageOneField
		name := fields[0].Key()
		if !allowedUpdatePipelineStages[name] {
			return nil, mongoerr.Newf(mongoerr.CodeInvalidOptions, "%s is not allowed to be used within an update", name)
		}
		st, err := chainUpdateStage(&spc, name, fields[0].Value()) // re-parse cannot fail: parsePipeline validated it
		if err != nil {
			return nil, err
		}
		stages = append(stages, st)
	}
	return &updatePipelineApplier{stages: stages}, nil
}

// docStage is the Document-level transform of an allowed update-pipeline stage. Both projExec
// ($addFields/$set/$project/$unset) and replaceRootStage ($replaceRoot/$replaceWith) implement it.
type docStage interface {
	apply(*value.Document) (*value.Document, error)
}

// chainUpdateStage binds one allowed stage to its Document-level executor. The name is already known to
// be one of the six allowed stages (the caller's allow-check), and the spec already parsed cleanly under
// parsePipeline, so this dispatch mirrors parseStage's reshape arms and cannot introduce a new error.
func chainUpdateStage(pc *pipeCtx, name string, spec bson.RawValue) (docStage, error) {
	switch name {
	case "$addFields", "$set":
		return parseAddFields(subDocOf(spec), pc.vars)
	case "$project":
		return parseProject(subDocOf(spec), false, pc.vars)
	case "$unset":
		return parseUnset(spec)
	default: // "$replaceRoot", "$replaceWith"
		return parseReplaceRoot(name, spec, pc.vars)
	}
}

// liteParseUpdatePipeline recognizes the stage names of a pipeline-style update at COMMAND-parse time,
// mirroring mongod's LiteParsedPipeline: an unrecognized stage name fails the whole command with
// UnknownStage (40324) before any write statement executes — distinct from the allow-check (a
// known-but-disallowed stage), which is a per-statement writeError raised later by buildUpdatePipeline.
// rv that is not an array is not a pipeline update (no-op). Only well-formed single-field stage objects
// are name-checked here; a structurally malformed stage is deferred to the per-statement parse (it is
// not part of the command-vs-write channel the lite parse pins).
func liteParseUpdatePipeline(rv bson.RawValue) error {
	if rv.Type != bson.TypeArray {
		return nil
	}
	arr, _ := rv.ArrayOK()
	elems, err := bson.Raw(arr).Elements()
	if err != nil {
		return nil // a malformed array is surfaced by the per-statement parse
	}
	for _, e := range elems {
		stageObj, ok := e.Value().DocumentOK()
		if !ok {
			continue
		}
		fields, ferr := bson.Raw(stageObj).Elements()
		if ferr != nil || len(fields) != 1 {
			continue
		}
		name := fields[0].Key()
		if !implementedStages[name] && !knownStages[name] {
			return mongoerr.Newf(mongoerr.CodeUnknownStage, "Unrecognized pipeline stage name: '%s'", name)
		}
	}
	return nil
}

// updatePipelineApplier runs the compiled transformation stages over a single document. The six allowed
// stages are 1-to-1 (SingleDocumentTransformation), so the stream stays a single document end to end,
// chained as a value.Document — never re-serialized between stages — so a field a stage removes and a
// later stage re-adds keeps its original slot (mongod passes Documents, not BSON, between stages).
type updatePipelineApplier struct{ stages []docStage }

func (a *updatePipelineApplier) ApplyPipeline(doc *value.Document) (*value.Document, error) {
	var err error
	for _, st := range a.stages {
		if doc, err = st.apply(doc); err != nil {
			return nil, err
		}
	}
	return doc, nil
}
