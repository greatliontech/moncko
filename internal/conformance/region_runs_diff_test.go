//go:build conformance

package conformance

import (
	"testing"

	"github.com/greatliontech/moncko/internal/bsoncompare"
	"github.com/greatliontech/moncko/internal/surface"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"pgregory.net/rapid"
)

// regionFieldDoc builds a kind region run's corpus doc {_id, field: source(t), ...} — every operand field
// DERIVED from the SAME per-region operand source the generator⊆Domain honesty meta-test asserts (kindRegionRuns,
// expr_regions_honesty_test.go). The doc therefore cannot emit an operand the source does not: the run's
// generator and the region's Domain claim read one source, not two that can drift (docs/design/domain-algebra.md
// §5). A Missing draw is dropped by ToRaw, so that field path resolves missing (nullish) — the field-absent form
// of a nullish operand.
func regionFieldDoc(t *rapid.T, id int, source func(*rapid.T) value.Value, fields ...string) bson.Raw {
	d := value.NewDocument()
	d.Set("_id", value.Int32(int32(id)))
	for _, f := range fields {
		d.Set(f, source(t))
	}
	return mustRawDoc(d)
}

// regionRunGen is the conformance half of a region-run: the corpus generators that drive the live differential
// for the run identified by (family, label) in regionFamilies. genDoc builds one corpus doc; genSpec builds the
// $project applying the region's operators; ndocs caps the per-check corpus size (default 8 when zero). emptyOK
// lets the corpus size include 0 (an empty collection — e.g. regex exercises a constant pattern's parse-time
// precompile over no documents); the default corpus is [1, ndocs].
type regionRunGen struct {
	family  string
	label   string
	ndocs   int
	emptyOK bool
	genDoc  func(*rapid.T, int) bson.Raw
	genSpec func(*rapid.T) bson.D
	// trial, when set, supersedes the independent genDoc/genSpec lowering: a coupled or multi-arm family
	// (differential-core.md §6 class ii) whose corpus and probes are drawn together is a bespoke Trial built
	// from the spine's spec. The driver runs g.trial(spec) when present, else projectTrial(genDoc, genSpec).
	trial func(spec bsoncompare.Spec) Trial
}

// regionRunGens attaches each region-run's corpus generators, joined to regionFamilies by (family, label) and
// pinned 1:1 by TestRegionRunGenBijection. It GROWS with regionFamilies as families migrate.
func regionRunGens() []regionRunGen {
	return []regionRunGen{
		{family: "math", label: "exact int-long-double", ndocs: 8, genDoc: genMathNumericDoc, genSpec: genMathSpecExact},
		{family: "math", label: "exact decimal", ndocs: 8, genDoc: genDecMathDoc, genSpec: genDecMathSpec},
		{family: "math", label: "transcendental int-long-double", ndocs: 8, genDoc: genMathNumericDoc, genSpec: genMathSpecTranscendental},
		{family: "math", label: "trig int-long-double", ndocs: 8, genDoc: genTrigNumericDoc, genSpec: genTrigSpec},
		{family: "math", label: "null", ndocs: 6, genDoc: genMathNullDoc, genSpec: genMathSpecAny},
		{family: "math", label: "non-numeric error", ndocs: 6, genDoc: genMathErrorDoc, genSpec: genMathSpecAny},
		{family: "arith", label: "strict numeric", ndocs: 8, genDoc: genArithStrictNumDoc, genSpec: genArithStrictSpec},
		{family: "arith", label: "strict null", ndocs: 6, genDoc: genArithStrictNullDoc, genSpec: genArithStrictSpec},
		{family: "arith", label: "strict error", ndocs: 6, genDoc: genArithStrictErrDoc, genSpec: genArithStrictSpec},
		{family: "arith", label: "date numeric-or-date", ndocs: 8, genDoc: genArithDateSuccDoc, genSpec: genArithDateSpec},
		{family: "arith", label: "date null", ndocs: 6, genDoc: genArithDateNullDoc, genSpec: genArithDateSpec},
		{family: "arith", label: "date error", ndocs: 6, genDoc: genArithDateErrDoc, genSpec: genArithDateSpec},
		{family: "typeOp", label: "any type", ndocs: 6, genDoc: genTypeOpDoc, genSpec: genTypeOpSpec},
		{family: "binarySize", label: "binary-sizeable", ndocs: 6, genDoc: genBinarySizeSuccessDoc, genSpec: genBinarySizeRegionSpec},
		{family: "binarySize", label: "binary null", ndocs: 6, genDoc: genBinarySizeNullDoc, genSpec: genBinarySizeRegionSpec},
		{family: "binarySize", label: "binary error", ndocs: 6, genDoc: genBinarySizeErrorDoc, genSpec: genBinarySizeRegionSpec},
		{family: "bsonSize", label: "bson-sizeable", ndocs: 6, genDoc: genBsonSizeSuccessDoc, genSpec: genBsonSizeRegionSpec},
		{family: "bsonSize", label: "bson null", ndocs: 6, genDoc: genBsonSizeNullDoc, genSpec: genBsonSizeRegionSpec},
		{family: "bsonSize", label: "bson error", ndocs: 6, genDoc: genBsonSizeErrorDoc, genSpec: genBsonSizeRegionSpec},
		{family: "bitwise", label: "int/long", ndocs: 6, genDoc: genBitwiseSuccessDoc, genSpec: genBitwiseSuccessSpec},
		{family: "bitwise", label: "null", ndocs: 6, genDoc: genBitwiseNullDoc, genSpec: genBitwiseNullSpec},
		{family: "bitwise", label: "non-integer error", ndocs: 6, genDoc: genBitwiseErrorDoc, genSpec: genBitwiseErrorSpec},
		{family: "arrayOp", label: "array success", ndocs: 6, genDoc: genArrayOpSuccessDoc, genSpec: genArrayOpRegionSpec},
		{family: "arrayOp", label: "array null", ndocs: 6, genDoc: genArrayOpNullDoc, genSpec: genArrayOpRegionSpec},
		{family: "arrayOp", label: "array error", ndocs: 6, genDoc: genArrayOpErrorDoc, genSpec: genArrayOpRegionSpec},
		{family: "reduce", label: "array success", ndocs: 6, genDoc: genReduceSuccessDoc, genSpec: genReduceRegionSpec},
		{family: "reduce", label: "array null", ndocs: 6, genDoc: genReduceNullDoc, genSpec: genReduceRegionSpec},
		{family: "reduce", label: "array error", ndocs: 6, genDoc: genReduceErrorDoc, genSpec: genReduceRegionSpec},
		{family: "mapFilter", label: "mf array", ndocs: 6, genDoc: genMfArrayDoc, genSpec: genMapFilterRegionSpec},
		{family: "mapFilter", label: "mf null", ndocs: 6, genDoc: genMfNullDoc, genSpec: genMapFilterRegionSpec},
		{family: "mapFilter", label: "mf error", ndocs: 6, genDoc: genMfErrDoc, genSpec: genMapFilterRegionSpec},
		{family: "stringConcat", label: "concat string", ndocs: 6, genDoc: genConcatStringDoc, genSpec: genConcatStringSpec},
		{family: "stringConcat", label: "concat null", ndocs: 6, genDoc: genConcatNullDoc, genSpec: genConcatSingleSpec},
		{family: "stringConcat", label: "concat error", ndocs: 6, genDoc: genConcatErrorDoc, genSpec: genConcatSingleSpec},
		{family: "stringConcat", label: "strLen string", ndocs: 6, genDoc: genStrLenStringDoc, genSpec: genStrLenSpec},
		{family: "stringConcat", label: "strLen error", ndocs: 6, genDoc: genStrLenErrorDoc, genSpec: genStrLenSpec},
		{family: "stringCase", label: "string-coercible", ndocs: 6, genDoc: genStringCaseSuccessDoc, genSpec: genStringCaseRegionSpec},
		{family: "stringCase", label: "non-coercible error", ndocs: 6, genDoc: genStringCaseErrorDoc, genSpec: genStringCaseRegionSpec},
		{family: "dateExtract", label: "date success", ndocs: 6, genDoc: genDateExtractSuccessDoc, genSpec: genDateExtractRegionSpec},
		{family: "dateExtract", label: "date null", ndocs: 6, genDoc: genDateExtractNullDoc, genSpec: genDateExtractRegionSpec},
		{family: "dateExtract", label: "date error", ndocs: 6, genDoc: genDateExtractErrorDoc, genSpec: genDateExtractRegionSpec},
		{family: "range", label: "valid", ndocs: 4, genDoc: genRangeIDDoc, genSpec: genRangeValidSpec},
		{family: "range", label: "invalid", ndocs: 4, genDoc: genRangeIDDoc, genSpec: genRangeInvalidSpec},
		{family: "roundTrunc", label: "int/long/decimal", ndocs: 8, genDoc: genRoundExactDoc, genSpec: genRoundValueSpec},
		{family: "roundTrunc", label: "double", ndocs: 8, genDoc: genRoundDoubleDoc, genSpec: genRoundValueSpec},
		{family: "roundTrunc", label: "null", ndocs: 6, genDoc: genRoundNullDoc, genSpec: genRoundValueSpec},
		{family: "roundTrunc", label: "non-numeric error", ndocs: 6, genDoc: genRoundErrorDoc, genSpec: genRoundValueSpec},
		{family: "setOp", label: "set array", ndocs: 6, genDoc: genSetArrSuccessDoc, genSpec: genSetNullPropSpec},
		{family: "setOp", label: "set null", ndocs: 6, genDoc: genSetArrNullDoc, genSpec: genSetNullPropSpec},
		{family: "setOp", label: "set error", ndocs: 6, genDoc: genSetArrErrDoc, genSpec: genSetNullPropSpec},
		{family: "setOp", label: "set strict array", ndocs: 6, genDoc: genSetArrSuccessDoc, genSpec: genSetStrictSpec},
		{family: "setOp", label: "set strict error", ndocs: 6, genDoc: genSetArrStrictErrDoc, genSpec: genSetStrictSpec},
		{family: "regex", label: "regex success", ndocs: 8, genDoc: genRegexSuccessDoc, genSpec: genRegexRegionSpec},
		{family: "regex", label: "regex error", ndocs: 6, genDoc: genRegexErrorDoc, genSpec: genRegexRegionSpec},
		{family: "object", label: "merge obj-or-nullish", ndocs: 6, genDoc: genMergeObjSuccessDoc, genSpec: genMergeObjRegionSpec},
		{family: "object", label: "merge error", ndocs: 6, genDoc: genMergeObjErrorDoc, genSpec: genMergeObjRegionSpec},
		{family: "object", label: "o2a object", ndocs: 6, genDoc: genObjToArrSuccessDoc, genSpec: genObjToArrRegionSpec},
		{family: "object", label: "o2a null", ndocs: 6, genDoc: genObjToArrNullDoc, genSpec: genObjToArrRegionSpec},
		{family: "object", label: "o2a error", ndocs: 6, genDoc: genObjToArrErrorDoc, genSpec: genObjToArrRegionSpec},
		{family: "arrayToObject", label: "valid pairs", ndocs: 6, genDoc: genArrToObjSuccessDoc, genSpec: genArrToObjRegionSpec},
		{family: "arrayToObject", label: "a2o null", ndocs: 6, genDoc: genArrToObjNullDoc, genSpec: genArrToObjRegionSpec},
		{family: "arrayToObject", label: "a2o error", ndocs: 6, genDoc: genArrToObjErrorDoc, genSpec: genArrToObjRegionSpec},
		{family: "getSetField", label: "getField any type", ndocs: 6, genDoc: genGetFieldDoc, genSpec: genGetFieldRegionSpec},
		{family: "getSetField", label: "setField object", ndocs: 6, genDoc: genSetFieldSuccessDoc, genSpec: genSetFieldRegionSpec},
		{family: "getSetField", label: "setField null", ndocs: 6, genDoc: genSetFieldNullDoc, genSpec: genSetFieldRegionSpec},
		{family: "getSetField", label: "setField error", ndocs: 6, genDoc: genSetFieldErrorDoc, genSpec: genSetFieldRegionSpec},
		{family: "string", label: "string-coercible", ndocs: 6, genDoc: genSubstrSuccessDoc, genSpec: genSubstrRegionSpec},
		{family: "string", label: "non-coercible error", ndocs: 6, genDoc: genSubstrErrorDoc, genSpec: genSubstrRegionSpec},
		{family: "stringStrict", label: "strict string", ndocs: 6, genDoc: genStrictStringDoc, genSpec: genStrictStringSpec},
		{family: "stringStrict", label: "strict null", ndocs: 6, genDoc: genStrictNullDoc, genSpec: genStrictStringSpec},
		{family: "stringStrict", label: "strict error", ndocs: 6, genDoc: genStrictErrorDoc, genSpec: genStrictStringSpec},
		{family: "arrayLogical", label: "arrLog array", ndocs: 6, genDoc: genArrLogArrayDoc, genSpec: genArrLogNullPropSpec},
		{family: "arrayLogical", label: "arrLog null", ndocs: 6, genDoc: genArrLogNullDoc, genSpec: genArrLogNullPropSpec},
		{family: "arrayLogical", label: "arrLog error", ndocs: 6, genDoc: genArrLogErrDoc, genSpec: genArrLogNullPropSpec},
		{family: "arrayLogical", label: "arrLog strict array", ndocs: 6, genDoc: genArrLogArrayDoc, genSpec: genArrLogStrictSpec},
		{family: "arrayLogical", label: "arrLog strict error", ndocs: 6, genDoc: genArrLogStrictErrDoc, genSpec: genArrLogStrictSpec},
		{family: "sortArray", label: "array success", ndocs: 6, genDoc: genSortArraySuccessDoc, genSpec: genSortArrayRegionSpec},
		{family: "sortArray", label: "array null", ndocs: 6, genDoc: genSortArrayNullDoc, genSpec: genSortArrayRegionSpec},
		{family: "sortArray", label: "array error", ndocs: 6, genDoc: genSortArrayErrorDoc, genSpec: genSortArrayRegionSpec},
		{family: "zip", label: "array success", ndocs: 6, genDoc: genZipSuccessDoc, genSpec: genZipRegionSpec},
		{family: "zip", label: "array null", ndocs: 6, genDoc: genZipNullDoc, genSpec: genZipRegionSpec},
		{family: "zip", label: "array error", ndocs: 6, genDoc: genZipErrorDoc, genSpec: genZipRegionSpec},
		{family: "ts", label: "timestamp", ndocs: 6, genDoc: genTsSuccessDoc, genSpec: genTsRegionSpec},
		{family: "ts", label: "null", ndocs: 6, genDoc: genTsNullDoc, genSpec: genTsRegionSpec},
		{family: "ts", label: "non-timestamp error", ndocs: 6, genDoc: genTsErrorDoc, genSpec: genTsRegionSpec},
		{family: "comparisonBoolean", label: "comparison", ndocs: 8, genDoc: genComparisonDoc, genSpec: genComparisonSpec},
		{family: "comparisonBoolean", label: "boolean", ndocs: 8, genDoc: genBooleanDoc, genSpec: genBooleanSpec},
		{family: "dateValue", label: "date success", ndocs: 6, genDoc: genDateValueSuccessDoc, genSpec: genDateValueRegionSpec},
		{family: "dateValue", label: "date null", ndocs: 6, genDoc: genDateValueNullDoc, genSpec: genDateValueRegionSpec},
		{family: "dateValue", label: "date error", ndocs: 6, genDoc: genDateValueErrorDoc, genSpec: genDateValueRegionSpec},
		{family: "dateFromParts", label: "date success", ndocs: 6, genDoc: genDateFromPartsSuccessDoc, genSpec: genDateFromPartsRegionSpec},
		{family: "dateFromParts", label: "date null", ndocs: 6, genDoc: genDateFromPartsNullDoc, genSpec: genDateFromPartsRegionSpec},
		{family: "dateFromParts", label: "date error", ndocs: 6, genDoc: genDateFromPartsErrorDoc, genSpec: genDateFromPartsRegionSpec},
		{family: "dateToString", label: "date success", ndocs: 6, genDoc: genDateToStringSuccessDoc, genSpec: genDateToStringRegionSpec},
		{family: "dateToString", label: "date null", ndocs: 6, genDoc: genDateToStringNullDoc, genSpec: genDateToStringRegionSpec},
		{family: "dateToString", label: "date error", ndocs: 6, genDoc: genDateToStringErrorDoc, genSpec: genDateToStringRegionSpec},
		// Coupled / multi-arm families (differential-core.md §6 class ii): a bespoke Trial, not genDoc/genSpec.
		{family: "convert", label: "convertible", trial: convertTrial},
		{family: "convertUUID", label: "convertible", trial: convertBinTrial},
		{family: "hashed", label: "any type", trial: hashedTrial},
		{family: "accumExpr", label: "any value", ndocs: 6, genDoc: genAccumDoc, genSpec: genAccumSpec},
		{family: "accumNExpr", label: "array", ndocs: 6, genDoc: genAccumNArrayDoc, genSpec: genAccumNRegionSpec},
		{family: "accumNExpr", label: "non-array error", ndocs: 6, genDoc: genAccumNNonArrayDoc, genSpec: genAccumNRegionSpec},
	}
}

// regionByName returns the named region of a partition.
func regionByName(p surface.Partition, name string) (surface.Region, bool) {
	for _, r := range p.Regions {
		if r.Name == name {
			return r, true
		}
	}
	return surface.Region{}, false
}

// compareSpecForRegion derives the differential compare from the region's spine compare strength. The three
// strengths every declared region uses; an unhandled one is a spine/driver mismatch and fails loudly.
func compareSpecForRegion(t *testing.T, r surface.Region) bsoncompare.Spec {
	t.Helper()
	switch r.Compare {
	case surface.CompareLogicalOrdered:
		return bsoncompare.Logical()
	case surface.CompareByteExact:
		return bsoncompare.ByteExact()
	case surface.CompareBoundedDoubleApprox:
		return bsoncompare.BoundedDouble("r")
	default:
		t.Fatalf("region %q: unsupported compare %q", r.Name, r.Compare)
		return bsoncompare.Spec{}
	}
}

// TestDiffRegions is the single §11.5 run-them-all parity differential: for every region-run in regionFamilies
// it reads the declared region from the spine, runs that run's bound corpus generators over both backends, and
// applies the compare the spine declares — the one driver that collapses the ~36 per-family TestDiffXRegions
// (docs/design/surface.md §11 step 5, §12.3). A leading $sort fixes the stream so a content-dependent error
// code is deterministic.
func TestDiffRegions(t *testing.T) {
	b := dialBackends(t)
	coll := freshColl()
	defer dropColl(b, coll)
	gens := map[[2]string]regionRunGen{}
	for _, g := range regionRunGens() {
		gens[[2]string{g.family, g.label}] = g
	}
	for _, fam := range regionFamilies() {
		t.Run(fam.name, func(t *testing.T) {
			for _, run := range fam.runs {
				g, ok := gens[[2]string{fam.name, run.label}]
				if !ok {
					t.Fatalf("no generator for region run %s/%s", fam.name, run.label)
				}
				region, ok := regionByName(fam.parts[run.atom], run.region)
				if !ok {
					t.Fatalf("%s/%s: region %q not declared in %s partition", fam.name, run.label, run.region, run.atom)
				}
				// Build the Trial once per run, then property-test it. The per-outcome ERROR region (its runner
				// is exprEvalError) lowers through projectErrorTrial — both backends must REJECT the projection
				// with the same eval code, so it asserts failure parity, not a document compare (and skips
				// compareSpecForRegion, which has no spec for an errorCode region). An independent family (class
				// i) lowers genDoc/genSpec through projectTrial — reproducing this driver's prior inline body
				// byte-for-byte. A coupled/multi-arm family (class ii) supplies its own Trial (g.trial), corpus
				// and probes drawn together (differential-core.md §6).
				ndocs := g.ndocs
				if ndocs == 0 {
					ndocs = 8
				}
				var trial Trial
				switch {
				case region.Runner == surface.EvidenceExprEvalError:
					trial = projectErrorTrial(ndocs, g.genDoc, g.genSpec)
				case g.trial != nil:
					trial = g.trial(compareSpecForRegion(t, region))
				default:
					trial = projectTrial(ndocs, g.emptyOK, g.genDoc, g.genSpec, compareSpecForRegion(t, region))
				}
				t.Run(run.label, func(t *testing.T) {
					rapid.Check(t, func(t *rapid.T) {
						runTrial(t, b, coll, trial)
					})
				})
			}
		})
	}
}

// TestRegionRunGenBijection pins that every region-run in regionFamilies has exactly one conformance generator
// in regionRunGens and vice versa — the per-run deletion signal the collapse would otherwise lose (the §11.4d
// RunnerDef↔runner bijection analog).
func TestRegionRunGenBijection(t *testing.T) {
	metas := map[[2]string]bool{}
	for r := range regionRuns() {
		k := [2]string{r.family, r.run.label}
		if metas[k] {
			t.Errorf("duplicate region-run meta %v", k)
		}
		metas[k] = true
	}
	gens := map[[2]string]bool{}
	for _, g := range regionRunGens() {
		k := [2]string{g.family, g.label}
		if gens[k] {
			t.Errorf("duplicate region-run gen %v", k)
		}
		gens[k] = true
	}
	for k := range metas {
		if !gens[k] {
			t.Errorf("region-run %v has a meta but no generator", k)
		}
	}
	for k := range gens {
		if !metas[k] {
			t.Errorf("region-run %v has a generator but no meta", k)
		}
	}
}
