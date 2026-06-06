package pipeline

import (
	"sync"

	"github.com/greatliontech/moncko/internal/catalogue"
	"github.com/greatliontech/moncko/internal/surface"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type stageParser func(*pipeCtx, bson.RawValue, bool) (pipelineStage, error)

var (
	stageRegistryOnce sync.Once
	stageRegistry     surface.Registry[stageParser]
)

// stagesRegistry binds the implemented stage parsers against the catalogue's stage spine. A declared
// stage with no bound parser dispatches to the catalogue's loud unimplemented error
// (docs/design/surface.md §6); surface.Bind panics if an implemented name is not declared
// (binding ⊆ definition, §5).
func stagesRegistry() surface.Registry[stageParser] {
	stageRegistryOnce.Do(func() {
		stageRegistry = surface.Bind(catalogue.Stages(), implementedStageParsers())
	})
	return stageRegistry
}

// implementedStageNames are the stages this package implements; each binds parseImplementedStage. Every
// other catalogue-declared stage is recognized-but-unimplemented (loud Unimplemented on dispatch). The
// names must be a subset of the catalogue's declared stages — surface.Bind enforces it.
var implementedStageNames = []string{
	"$match", "$sort", "$limit", "$skip", "$count",
	"$addFields", "$set", "$project", "$unset",
	"$group", "$unwind", "$replaceRoot", "$replaceWith", "$unionWith",
	"$facet", "$lookup", "$graphLookup", "$bucket", "$bucketAuto",
	"$sortByCount", "$sample", "$redact", "$documents", "$out", "$merge",
	"$setWindowFields", "$fill", "$densify",
}

func implementedStageParsers() map[string]stageParser {
	parsers := make(map[string]stageParser, len(implementedStageNames))
	for _, name := range implementedStageNames {
		parsers[name] = parseImplementedStage(name)
	}
	return parsers
}

// stageMetas is the per-stage constraint metadata read for placement/validation. A non-stage name maps
// to the zero StageMeta (all false), matching the pre-spine flag-map lookups.
var stageMetas = catalogue.StageMetas()

func parseImplementedStage(name string) stageParser {
	return func(pc *pipeCtx, spec bson.RawValue, sbeMatch bool) (pipelineStage, error) {
		if st, ok, err := parseDocStreamStage(pc, name, spec, sbeMatch); ok || err != nil {
			return st, err
		}
		raw, err := parseRawStageByName(pc, name, spec)
		if err != nil {
			return pipelineStage{}, err
		}
		return pipelineStage{name: name, op: rawStageOp(raw), rawBoundary: true}, nil
	}
}

// SurfaceGuarantees returns the pipeline-stage guarantee rows declared on the spine. Fixture evidence is
// attached by mongotest to these rows.
func SurfaceGuarantees() []surface.Guarantee { return stagesRegistry().Guarantees() }
