package command

import (
	"sort"

	"github.com/greatliontech/moncko/internal/expr"
	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/x/bsonx/bsoncore"
)

// densifyMaxDocs is the default of internalQueryMaxAllowedDensifyDocs (query_knobs.idl): $densify
// loud-fails (5897900) once it would generate more than this many documents.
const densifyMaxDocs = 500000

type densifyBoundsKind int

const (
	densifyExplicit  densifyBoundsKind = iota // bounds: [lo, hi]
	densifyFull                               // bounds: "full"
	densifyPartition                          // bounds: "partition"
)

// densifyExec is a compiled $densify stage (document_source_densify.cpp). $densify is sugar that mongod
// desugars to [$sort(partitionFields…, field), $_internalDensify]; $_internalDensify is a generative
// streaming stage that fills gaps in the numeric/date `field` on a step grid, per partition, over full /
// partition / explicit [lo,hi) bounds. moncko materializes the stream, so the faithful collapse is: per
// partition, emit realDocs ∪ {grid chain within bounds, suppressing any grid point that coincides
// (ValueComparator) with a real doc}, then sort by the desugar's sort pattern. The grid is produced by a
// chain of ExpressionAdd increments, replayed byte-exactly with value.AddNumeric.
//
// Implemented so far: explicit INTEGER bounds (int32/int64) — the grid is lo, lo+step, … < hi (integers
// make the gap-front vs minOverride first-grid-value paths coincide, incr(decr(lo)) == lo, so it is
// byte-exact); and 'partition' bounds for any non-decimal type — each partition's grid runs from its real
// min to its real max (exclusive), anchored at min with NO rangeStart decrement, so there is no path
// subtlety and double values are byte-exact too; NON-partitioned 'full' bounds for integers (the sole
// partition's min IS the global min, anchored at the global [min, max] with the upper bound INCLUSIVE); and
// DATE densification with FIXED-duration units (ms…week) across all three working modes (the grid
// increments by dateAdd; fixed units are pure ms arithmetic → invertible anchor → byte-exact), plus
// CALENDAR units (month/quarter/year) in 'partition' mode (anchored at the real min, no decrement, so the
// non-invertible dateAdd never bites). Still deferred (loud-fail 115, docs/issues/densify-modes.md):
// PARTITIONED 'full' (a streaming duplicate quirk), CALENDAR-unit explicit/full bounds, and double/decimal
// explicit/full bounds — all of which need a faithful streaming state-machine simulation (the materialized
// grid model cannot express their data-dependent anchor chain); and decimal partition values.
type densifyExec struct {
	field      []string  // densify field path components
	partitions []string  // partitionByFields (dotted strings); empty = non-partitioned
	partExpr   expr.Expr // partition-key expression ({a:"$a", x:{y:"$x.y"}}); nil if non-partitioned
	step       value.Value
	unit       string // time unit (empty = numeric densification); the grid increments by dateAdd
	boundsKind densifyBoundsKind
	lo, hi     value.Value // explicit bounds only
	sortLess   func(a, b bson.Raw) bool
}

// densifyIncrement returns v + one step: numeric ExpressionAdd (AddNumeric) when ex.unit is empty, else a
// calendar/fixed dateAdd of `step` units to the Date v (UTC, mongod's DensifyValue::increment).
func (ex *densifyExec) densifyIncrement(v value.Value) (value.Value, error) {
	if ex.unit == "" {
		return value.AddNumeric([]value.Value{v, ex.step}), nil
	}
	dt, ok := v.(value.Datetime)
	if !ok {
		return nil, mongoerr.Internal("densify: non-date grid value in date mode")
	}
	stepLong, _ := value.Integral64(ex.step) // step is validated integral64Bit for date mode
	ms, err := expr.DateAddMillis(int64(dt), ex.unit, stepLong)
	if err != nil {
		return nil, err
	}
	return value.Datetime(ms), nil
}

// parseDensify compiles a $densify stage. It fully validates DensifySpec/RangeSpec (every Location and IDL
// error code) regardless of mode, then either builds the explicit-numeric executor or loud-fails the
// not-yet-implemented modes.
func parseDensify(pc *pipeCtx, spec bson.RawValue) (stageFn, error) {
	doc, ok := spec.DocumentOK()
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeFailedToParse,
			"The $densify stage specification must be an object, found %s", spec.Type.String())
	}

	// DensifySpec (strict IDL): field (string, required), partitionByFields (array<string>), range (object,
	// required). Wrong type → 14, unknown field → 40415, first encountered in BSON order.
	var fieldStr string
	var rangeRV bson.RawValue
	var partitionByFields []string
	var haveField, haveRange bool
	elems, _ := bson.Raw(doc).Elements()
	for _, e := range elems {
		switch e.Key() {
		case "field":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$densify.field' is the wrong type '%s', expected type 'string'", e.Value().Type.String())
			}
			fieldStr, haveField = s, true
		case "partitionByFields":
			arr, ok := e.Value().ArrayOK()
			if !ok {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$densify.partitionByFields' is the wrong type '%s', expected type 'array'", e.Value().Type.String())
			}
			aes, _ := bson.Raw(arr).Elements()
			for _, ae := range aes {
				s, ok := ae.Value().StringValueOK()
				if !ok {
					return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$densify.partitionByFields.%s' is the wrong type '%s', expected type 'string'", ae.Key(), ae.Value().Type.String())
				}
				partitionByFields = append(partitionByFields, s)
			}
		case "range":
			if e.Value().Type != bson.TypeEmbeddedDocument {
				return nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$densify.range' is the wrong type '%s', expected type 'object'", e.Value().Type.String())
			}
			rangeRV, haveRange = e.Value(), true
		default:
			return nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$densify.%s' is an unknown field.", e.Key())
		}
	}
	if !haveField {
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'DensifySpec.field' is missing but a required field")
	}
	if !haveRange {
		return nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'DensifySpec.range' is missing but a required field")
	}

	step, unit, haveUnit, bk, lo, hi, err := parseDensifyRange(rangeRV)
	if err != nil {
		return nil, err
	}

	// partitionByFields cannot include the densified field (8993000), checked before the field path is built.
	for _, p := range partitionByFields {
		if p == fieldStr {
			return nil, mongoerr.New(mongoerr.CodeDensifyFieldInPartition, "partitionByFields cannot include field that is being densified")
		}
	}
	fieldPath, err := fieldPathComponents(fieldStr)
	if err != nil {
		return nil, err
	}
	// 'partition' bounds require a non-empty partitionByFields (5733408).
	if bk == densifyPartition && len(partitionByFields) == 0 {
		return nil, mongoerr.New(mongoerr.CodeDensifyPartitionBounds,
			"One cannot specify the bounds as 'partition' without specifying a non-empty array of partitionByFields. You may have meant to specify 'full' bounds.")
	}

	// --- mode dispatch. Calendar units (month/quarter/year) have a non-invertible dateAdd, so the
	// explicit/full anchor chain (incr(decr(anchor))) diverges from `anchor` — deferred for those modes
	// (docs/issues/densify-modes.md). Partition mode anchors at the real min with no decrement, so calendar
	// units are byte-exact there. Fixed-duration units (ms…week) are pure ms arithmetic → invertible → the
	// same byte-exact regime as integers, in every mode.
	switch bk {
	case densifyFull:
		// PARTITIONED full mode has a streaming quirk the materialized grid model cannot reproduce: a
		// partition first seen after the global min is established is tracked at globalMin-step, so the
		// finish pass regenerates the WHOLE global grid for it — duplicating that partition's own on-grid
		// real docs (real + generated at the same value). Reproducing it needs a faithful per-partition
		// state-machine simulation; deferred (docs/issues/densify-modes.md). Non-partitioned full has no such
		// quirk (its sole partition's min IS the global min).
		if len(partitionByFields) > 0 {
			return nil, mongoerr.Unimplemented("$densify partitioned 'full' bounds")
		}
		// Full anchors the grid at the global min via globalMin.decrement (gap-front) / globalMin exact
		// (finish) — the same path-dependence as explicit bounds — so for NUMERIC mode a non-integer step
		// (and, at runtime, a non-integer global min) is deferred; integers and fixed-unit dates are
		// byte-exact (their anchor is invertible).
		if !haveUnit && densifyNonInteger(step) {
			return nil, mongoerr.Unimplemented("$densify 'full' bounds with a non-integer (double/decimal) step")
		}
		if haveUnit && densifyCalendarUnit(unit) { // non-invertible anchor chain — deferred
			return nil, mongoerr.Unimplemented("$densify 'full' bounds with a calendar unit (month/quarter/year)")
		}
	case densifyExplicit:
		// Explicit double/decimal numeric bounds: the first grid value is path-dependent (incr(decr(lo)) for
		// the gap-front path vs lo for the empty/all-below path); integers make these coincide. Deferred.
		// (Fixed-unit date bounds are invertible, so they proceed.)
		if !haveUnit && densifyNonInteger(lo) {
			return nil, mongoerr.Unimplemented("$densify explicit bounds over non-integer (double/decimal) values")
		}
		if haveUnit && densifyCalendarUnit(unit) { // non-invertible anchor chain — deferred
			return nil, mongoerr.Unimplemented("$densify explicit bounds with a calendar unit (month/quarter/year)")
		}
	case densifyPartition:
		// Partition mode anchors the grid at the partition's real min and increments — no rangeStart
		// decrement, so it is byte-exact for any non-decimal type. A decimal step (or, at runtime, a decimal
		// min) would diverge by a ULP (ericlagergren — decimal-math-ops.md), so loud-fail decimal here.
		if !haveUnit && densifyDecimal(step) {
			return nil, mongoerr.Unimplemented("$densify 'partition' bounds with a decimal step")
		}
	}

	ex := &densifyExec{field: fieldPath, partitions: partitionByFields, step: step, unit: unit, boundsKind: bk, lo: lo, hi: hi}
	if len(partitionByFields) > 0 {
		pe, perr := expr.Parse(bson.RawValue{Type: bson.TypeEmbeddedDocument, Value: fillPartitionByFieldsObj(partitionByFields)})
		if perr != nil {
			return nil, perr
		}
		ex.partExpr = pe
	}
	// The desugar's sort pattern: partition fields then the densify field — EXCEPT 'full' bounds, which
	// drop the partition fields (full reorders across partitions; getSortPatternForDensify).
	idx, sb := bsoncore.AppendDocumentStart(nil)
	if bk != densifyFull {
		for _, p := range partitionByFields {
			sb = bsoncore.AppendInt32Element(sb, p, 1)
		}
	}
	sb = bsoncore.AppendInt32Element(sb, fieldStr, 1)
	sb, _ = bsoncore.AppendDocumentEnd(sb, idx)
	less, _, lerr := sortLess(bson.Raw(sb))
	if lerr != nil {
		return nil, lerr
	}
	ex.sortLess = less
	return ex.stage, nil
}

// parseDensifyRange parses and validates RangeSpec (step/unit/bounds) per RangeStatement::parse.
func parseDensifyRange(rangeRV bson.RawValue) (step value.Value, unit string, haveUnit bool, bk densifyBoundsKind, lo, hi value.Value, err error) {
	var stepRV, boundsRV bson.RawValue
	var haveStep, haveBounds bool
	relems, _ := bson.Raw(rangeRV.Document()).Elements()
	for _, e := range relems {
		switch e.Key() {
		case "step":
			stepRV, haveStep = e.Value(), true
		case "unit":
			s, ok := e.Value().StringValueOK()
			if !ok {
				return nil, "", false, 0, nil, nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field '$densify.unit' is the wrong type '%s', expected type 'string'", e.Value().Type.String())
			}
			unit, haveUnit = s, true
		case "bounds":
			boundsRV, haveBounds = e.Value(), true
		default:
			return nil, "", false, 0, nil, nil, mongoerr.Newf(mongoerr.CodeIDLUnknownField, "BSON field '$densify.%s' is an unknown field.", e.Key())
		}
	}
	if !haveStep {
		return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'RangeSpec.step' is missing but a required field")
	}
	if !haveBounds {
		return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeIDLFailedToParse, "BSON field 'RangeSpec.bounds' is missing but a required field")
	}
	step, _ = value.Decode(stepRV)
	if !value.IsNumeric(step) { // RangeSpec.step is IDL type 'numeric'
		return nil, "", false, 0, nil, nil, mongoerr.Newf(mongoerr.CodeTypeMismatch, "BSON field 'RangeSpec.step' is the wrong type '%s', expected type 'numeric'", stepRV.Type.String())
	}
	// 5733401: step must be strictly positive.
	if !(value.CoerceToDouble(step) > 0) {
		return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyStepPositive, "The step parameter in a range statement must be a strictly positive numeric value")
	}
	if haveUnit {
		if _, ok := value.Integral64(step); !ok { // 6586400 (Value::integral64Bit)
			return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyStepDateWhole, "The step parameter in a range statement must be a whole number when densifying a date range")
		}
		if !expr.IsTimeUnit(unit) { // parseTimeUnit
			return nil, "", false, 0, nil, nil, mongoerr.Newf(mongoerr.CodeFailedToParse, "unknown time unit value: %s", unit)
		}
	}

	switch boundsRV.Type {
	case bson.TypeArray:
		arr, _ := boundsRV.ArrayOK()
		bes, _ := bson.Raw(arr).Elements()
		if len(bes) != 2 {
			return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsTwoElems, "A bounding array in a range statement must have exactly two elements")
		}
		lo, _ = value.Decode(bes[0].Value())
		hi, _ = value.Decode(bes[1].Value())
		if value.Compare(lo, hi) > 0 { // 5733402
			return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsAscending, "A bounding array must be an ascending array of either two dates or two numbers")
		}
		switch {
		case value.IsNumeric(lo):
			if haveUnit {
				return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyNumericNoUnit, "Numeric bounds may not have unit parameter")
			}
			if !value.IsNumeric(hi) {
				return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsBothNum, "A bounding array must contain either both dates or both numeric types")
			}
			if lo.Type() != hi.Type() || lo.Type() != step.Type() { // 5876900
				return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifySameType, "Upper bound, lower bound, and step must all have the same type")
			}
			bk = densifyExplicit
		case lo.Type() == value.TypeDate:
			if hi.Type() != value.TypeDate {
				return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsBothDate, "A bounding array must contain either both dates or both numeric types")
			}
			if !haveUnit {
				return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyDateNeedsUnit, "A bounding array of dates must specify a unit")
			}
			bk = densifyExplicit
		default:
			return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsType, "Explicit bounds must be numeric or dates")
		}
	case bson.TypeString:
		switch boundsRV.StringValue() {
		case "full":
			bk = densifyFull
		case "partition":
			bk = densifyPartition
		default:
			return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsString, "Bounds string must either be 'full' or 'partition'")
		}
	default:
		return nil, "", false, 0, nil, nil, mongoerr.New(mongoerr.CodeDensifyBoundsShape,
			"The bounds in a range statement must be the string 'full', 'partition', or an ascending array of two numbers or two dates")
	}
	return step, unit, haveUnit, bk, lo, hi, nil
}

// densifyCalendarUnit reports whether unit is a variable-length (calendar) time unit, whose dateAdd is not
// invertible — so the explicit/full anchor chain incr(decr(anchor)) diverges from `anchor`. The
// fixed-duration units (week and smaller) are pure millisecond arithmetic and thus invertible.
func densifyCalendarUnit(unit string) bool {
	switch unit {
	case "year", "quarter", "month":
		return true
	}
	return false
}

// densifyGetField reads the densify field's value from a decoded document along the path, WITHOUT array
// traversal (Document::getNestedField): an intermediate that is missing or not a sub-document yields
// Missing.
func densifyGetField(doc *value.Document, path []string) value.Value {
	cur := doc
	for i, comp := range path {
		v, ok := cur.Get(comp)
		if !ok {
			return value.Missing{}
		}
		if i == len(path)-1 {
			return v
		}
		sub, isDoc := v.(*value.Document)
		if !isDoc {
			return value.Missing{}
		}
		cur = sub
	}
	return value.Missing{}
}

// densifySetNested sets val at the (possibly dotted) path in doc, creating intermediate sub-documents.
func densifySetNested(doc *value.Document, path []string, val value.Value) {
	if len(path) == 1 {
		doc.Set(path[0], val)
		return
	}
	var sub *value.Document
	if cur, ok := doc.Get(path[0]); ok {
		if d, isDoc := cur.(*value.Document); isDoc {
			sub = d.Clone()
		}
	}
	if sub == nil {
		sub = value.NewDocument()
	}
	densifySetNested(sub, path[1:], val)
	doc.Set(path[0], sub)
}

// densifyPartGroup is one partition: its key value, the densify values of its real docs (for coincidence
// dedup), and a representative key document (for generated-doc includeFields).
type densifyPartGroup struct {
	key     value.Value
	keyDoc  *value.Document // partition key as a document (nil for the non-partitioned single partition)
	realVal []value.Value
}

// stage runs the explicit-numeric densification: every real doc passes through unchanged; per partition,
// the grid lo, lo+step, … < hi is generated, suppressing any grid point coincident with a real doc.
func (ex *densifyExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	out := make([]bson.Raw, 0, len(docs))
	var groups []*densifyPartGroup // discovered partitions (non-partitioned: a single implicit group)
	getGroup := func(key value.Value, keyDoc *value.Document) *densifyPartGroup {
		for _, g := range groups {
			if value.Compare(g.key, key) == 0 {
				return g
			}
		}
		g := &densifyPartGroup{key: key, keyDoc: keyDoc}
		groups = append(groups, g)
		return g
	}
	if ex.partExpr == nil {
		groups = append(groups, &densifyPartGroup{key: value.Bool(true)}) // implicit single partition
	}

	for _, raw := range docs {
		out = append(out, raw) // every input document passes through unchanged
		d, derr := value.FromRaw(raw)
		if derr != nil {
			return nil, mongoerr.Internal("decode densify input: " + derr.Error())
		}
		fv := densifyGetField(d, ex.field)
		if densifyNullish(fv) {
			continue // nullish densify field → pass through, not densified
		}
		// getFromValue (5733201): must be numeric or a date; assertDensifyType (6053600): the type must match
		// the step's unit-mode (numeric ⇔ no unit, date ⇔ unit).
		if ex.unit == "" {
			if !value.IsNumeric(fv) {
				if fv.Type() == value.TypeDate {
					return nil, mongoerr.New(mongoerr.CodeDensifyUnitMismatch, "Encountered date densify value in collection when step does not have a date unit.")
				}
				return nil, mongoerr.New(mongoerr.CodeDensifyFieldType, "Densify field type must be numeric or a date")
			}
		} else {
			if fv.Type() != value.TypeDate {
				if value.IsNumeric(fv) {
					return nil, mongoerr.New(mongoerr.CodeDensifyUnitMismatch, "Encountered numeric densify value in collection when step has a date unit.")
				}
				return nil, mongoerr.New(mongoerr.CodeDensifyFieldType, "Densify field type must be numeric or a date")
			}
		}
		var g *densifyPartGroup
		if ex.partExpr == nil {
			g = groups[0]
		} else {
			key, kerr := ex.partExpr.Eval(&expr.EvalCtx{Root: d})
			if kerr != nil {
				return nil, kerr
			}
			keyDoc, _ := key.(*value.Document)
			g = getGroup(key, keyDoc)
		}
		g.realVal = append(g.realVal, fv)
	}

	// Full mode anchors EVERY partition's grid at the global [min, max] (max inclusive); the global min/max
	// are the smallest/largest real densify values across all partitions (the first/last in the field-sorted
	// stream). Computed once here.
	var gMin, gMax value.Value
	if ex.boundsKind == densifyFull {
		for _, g := range groups {
			for _, v := range g.realVal {
				if gMin == nil || value.Compare(v, gMin) < 0 {
					gMin = v
				}
				if gMax == nil || value.Compare(v, gMax) > 0 {
					gMax = v
				}
			}
		}
		if gMin != nil && densifyNonInteger(gMin) { // see the parse-time deferral
			return nil, mongoerr.Unimplemented("$densify 'full' bounds over a non-integer (double/decimal) global min")
		}
	}

	generated := 0
	for _, g := range groups {
		// Per-mode grid bounds: explicit uses the fixed [lo, hi); partition uses the partition's own
		// [min, max) — min/max by ValueComparator over its real values (min is always a real doc, so the grid
		// point at min is suppressed by the coincidence dedup, matching mongod generating from min+step);
		// full uses the global [min, max] for every partition, with the upper bound INCLUSIVE.
		var glo, ghi value.Value
		maxInclusive := false
		switch ex.boundsKind {
		case densifyExplicit:
			glo, ghi = ex.lo, ex.hi
		case densifyPartition:
			if len(g.realVal) == 0 {
				continue // a partition is discovered only from real values; none → nothing to densify
			}
			glo, ghi = g.realVal[0], g.realVal[0]
			for _, v := range g.realVal[1:] {
				if value.Compare(v, glo) < 0 {
					glo = v
				}
				if value.Compare(v, ghi) > 0 {
					ghi = v
				}
			}
			if densifyDecimal(glo) { // a decimal grid anchor would diverge by a ULP (decimal-math-ops.md)
				return nil, mongoerr.Unimplemented("$densify 'partition' bounds with a decimal densify value")
			}
		case densifyFull:
			if gMin == nil {
				continue // empty input → no global bounds → nothing to generate
			}
			glo, ghi, maxInclusive = gMin, gMax, true
		}
		// Grid glo, glo+step, … up to ghi (exclusive, or inclusive for full), by repeated increment (numeric
		// AddNumeric or calendar/fixed dateAdd — densifyIncrement).
		for cur := glo; ; {
			cmp := value.Compare(cur, ghi)
			if cmp > 0 || (cmp == 0 && !maxInclusive) {
				break
			}
			if !densifyHasReal(g.realVal, cur) {
				if generated++; generated > densifyMaxDocs {
					return nil, mongoerr.Newf(mongoerr.CodeDensifyTooManyDocs,
						"Generated %d documents in $densify, which is over the limit of %d.", generated, densifyMaxDocs)
				}
				genDoc := value.NewDocument()
				if g.keyDoc != nil {
					genDoc = g.keyDoc.Clone()
				}
				densifySetNested(genDoc, ex.field, cur)
				gr, gerr := genDoc.ToRaw()
				if gerr != nil {
					return nil, mongoerr.Internal("encode densify doc: " + gerr.Error())
				}
				out = append(out, gr)
			}
			next, ierr := ex.densifyIncrement(cur)
			if ierr != nil {
				return nil, ierr
			}
			cur = next
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return ex.sortLess(out[i], out[j]) })
	return out, nil
}

// densifyDecimal reports whether v is a NumberDecimal (whose increment would be a ULP off mongod's
// Intel-BID arithmetic via ericlagergren — decimal-math-ops.md).
func densifyDecimal(v value.Value) bool { return v.Type() == value.TypeDecimal128 }

// densifyNonInteger reports whether v is double- or decimal-TYPED — the deferred grid-anchor types for the
// explicit and 'full' modes (whose anchor goes through a decrement/increment whose first value is
// path-dependent for non-integers); integer types make incr(decr(x)) == x.
func densifyNonInteger(v value.Value) bool {
	t := v.Type()
	return t == value.TypeDouble || t == value.TypeDecimal128
}

// densifyHasReal reports whether any real densify value coincides with grid value g (ValueComparator).
func densifyHasReal(reals []value.Value, g value.Value) bool {
	for _, r := range reals {
		if value.Compare(r, g) == 0 {
			return true
		}
	}
	return false
}

// densifyNullish reports whether v is missing, null, or undefined (Value::nullish — the densify
// pass-through predicate; distinct from this package's match-key isNullish, which excludes missing and
// includes array).
func densifyNullish(v value.Value) bool {
	switch v.(type) {
	case value.Missing, value.Null, value.Undefined:
		return true
	}
	return false
}
