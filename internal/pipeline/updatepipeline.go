package pipeline

import (
	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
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

// UpdateApplier runs a compiled pipeline-style update against one document.
type UpdateApplier interface {
	ApplyPipeline(doc *value.Document) (*value.Document, error)
}

// ParseUpdate compiles the array form of an update (`u`) into an UpdateApplier (injected into
// update.Parse by the command layer). It mirrors mongod's pipeline-update parse order exactly: the
// whole pipeline is FULLY parsed first via the shared aggregate parser — so any stage's own content
// error (an unrecognized name → UnknownStage; a $set path conflict → 40176; a bad stage spec) surfaces
// in stage order, just as mongod's Pipeline::parse runs before the allow-check — and only then is the
// allow-check applied (mongod's PipelineExecutor validation loop): every stage must be one of the six
// SingleDocumentTransformation stages, else the first violation is InvalidOptions (72) "<stage> is not
// allowed to be used within an update". The update executor reuses the aggregate parser's compiled
// docStage payloads rather than reparsing allowed stages. An empty pipeline compiles to the identity.
//
// (Unrecognized stage names are also caught earlier, at command parse, by LiteParseUpdate,
// which fails the whole command — mongod's LiteParsedPipeline. By the time this runs per statement the
// names are all known, so parsePipeline's own unknown-name path is not reached for the update command.)
func ParseUpdate(ctx Context, spec bson.RawValue, vars *expr.Vars) (UpdateApplier, error) {
	return buildUpdatePipelineInScope(ctx.pipeCtx(), spec, vars)
}

func buildUpdatePipelineInScope(pc *pipeCtx, spec bson.RawValue, vars *expr.Vars) (UpdateApplier, error) {
	spc := *pc
	spc.vars = vars
	// parsePipelineStages is the canonical validator and binder: it runs the full mongod parse (lite-parse
	// stage names → UnknownStage, full content parse in stage order, position checks) so every content
	// error and its ORDERING is faithful and outranks the allow-check below. For the six update-allowed
	// stages it also carries the exact Document-level executor aggregate would run, preserving tombstone
	// slots between stages.
	parsed, err := parsePipelineStages(&spc, spec)
	if err != nil {
		return nil, err
	}
	pipe := &Pipeline{stages: parsed}
	if err := pipe.Optimize(); err != nil {
		return nil, err
	}
	stages := make([]docStage, 0, len(pipe.stages))
	for _, st := range pipe.stages {
		if !allowedUpdatePipelineStages[st.name] {
			return nil, mongoerr.Newf(mongoerr.CodeInvalidOptions, "%s is not allowed to be used within an update", st.name)
		}
		if st.docStage == nil {
			return nil, mongoerr.Internal("update pipeline stage missing document executor: " + st.name)
		}
		stages = append(stages, st.docStage)
	}
	return &updatePipelineApplier{stages: stages}, nil
}

// docStage is the Document-level transform of an allowed update-pipeline stage. Both projExec
// ($addFields/$set/$project/$unset) and replaceRootStage ($replaceRoot/$replaceWith) implement it.
type docStage interface {
	apply(*value.Document) (*value.Document, error)
}

// LiteParseUpdate recognizes the stage names of a pipeline-style update at COMMAND-parse time,
// mirroring mongod's LiteParsedPipeline: an unrecognized stage name fails the whole command with
// UnknownStage (40324) before any write statement executes — distinct from the allow-check (a
// known-but-disallowed stage), which is a per-statement writeError raised later by buildUpdatePipeline.
// rv that is not an array is not a pipeline update (no-op). Only well-formed single-field stage objects
// are name-checked here; a structurally malformed stage is deferred to the per-statement parse (it is
// not part of the command-vs-write channel the lite parse pins).
func LiteParseUpdate(rv bson.RawValue) error {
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
