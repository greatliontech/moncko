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

// densifyDecrement returns v − one step (DensifyValue::decrement): numeric ExpressionSubtract, else a
// dateAdd of −step units to the Date v (UTC).
func (ex *densifyExec) densifyDecrement(v value.Value) (value.Value, error) {
	if ex.unit == "" {
		return value.SubtractNumeric(v, ex.step), nil
	}
	dt, ok := v.(value.Datetime)
	if !ok {
		return nil, mongoerr.Internal("densify: non-date grid value in date mode")
	}
	stepLong, _ := value.Integral64(ex.step)
	ms, err := expr.DateAddMillis(int64(dt), ex.unit, -stepLong)
	if err != nil {
		return nil, err
	}
	return value.Datetime(ms), nil
}

// densifyPart is one partition's running state: its key value (for equality lookup), the key document for
// generated-doc includeFields (nil = non-partitioned, no extra fields), and the last stored DensifyValue.
type densifyPart struct {
	key    value.Value
	keyDoc *value.Document
	val    value.Value
}

// stage runs $densify as a faithful materialized port of mongod's $_internalDensify streaming state
// machine (document_source_densify.cpp doGetNext): it sorts the input by the desugar's sort pattern, then
// walks it maintaining a per-partition "last value" table, emitting each input document plus the grid
// documents generated to fill the gaps before it (checkFirstDocAgainstRangeStart / handleNeedGen), and
// finally generates each partition's remaining grid (handleSourceExhausted). The table-advancement — not
// an explicit coincidence dedup — is what suppresses a generated point at an on-step real doc, which is why
// this reproduces mongod's quirks (e.g. the partitioned-'full' duplicate) exactly. The grid increments via
// densifyIncrement (numeric AddNumeric / date dateAdd), byte-identical to mongod's DensifyValue::increment.
func (ex *densifyExec) stage(docs []bson.Raw) ([]bson.Raw, error) {
	sorted := append([]bson.Raw(nil), docs...)
	sort.SliceStable(sorted, func(i, j int) bool { return ex.sortLess(sorted[i], sorted[j]) })

	out := make([]bson.Raw, 0, len(docs))
	var parts []*densifyPart
	generated := 0

	findPart := func(key value.Value) *densifyPart {
		for _, p := range parts {
			if value.Compare(p.key, key) == 0 {
				return p
			}
		}
		return nil
	}
	setPart := func(key value.Value, keyDoc *value.Document, val value.Value) {
		if p := findPart(key); p != nil {
			p.val = val
			return
		}
		parts = append(parts, &densifyPart{key: key, keyDoc: keyDoc, val: val})
	}
	emitGen := func(keyDoc *value.Document, v value.Value) error {
		if generated++; generated > densifyMaxDocs {
			return mongoerr.Newf(mongoerr.CodeDensifyTooManyDocs,
				"Generated %d documents in $densify, which is over the limit of %d.", generated, densifyMaxDocs)
		}
		gd := value.NewDocument()
		if keyDoc != nil {
			gd = keyDoc.Clone()
		}
		densifySetNested(gd, ex.field, v)
		raw, err := gd.ToRaw()
		if err != nil {
			return mongoerr.Internal("encode densify doc: " + err.Error())
		}
		out = append(out, raw)
		return nil
	}
	// genRange emits the grid from `from` while < to (or ≤ to if maxInclusive), returning the last emitted
	// value (DocGenerator over [from, to)).
	genRange := func(keyDoc *value.Document, from, to value.Value, maxInclusive bool) (value.Value, bool, error) {
		var last value.Value
		haveLast := false
		for cur := from; ; {
			cmp := value.Compare(cur, to)
			if cmp > 0 || (cmp == 0 && !maxInclusive) {
				break
			}
			if err := emitGen(keyDoc, cur); err != nil {
				return nil, false, err
			}
			last, haveLast = cur, true
			next, err := ex.densifyIncrement(cur)
			if err != nil {
				return nil, false, err
			}
			cur = next
		}
		return last, haveLast, nil
	}

	// initializeState: explicit carries [rangeStart, rangeEnd]; non-partitioned explicit seeds the implicit
	// partition at decrement(rangeStart) so the collection itself is densified.
	isFull := ex.boundsKind == densifyFull
	var rangeStart, rangeEnd value.Value
	if ex.boundsKind == densifyExplicit {
		rangeStart, rangeEnd = ex.lo, ex.hi
		if ex.partExpr == nil {
			ds, err := ex.densifyDecrement(rangeStart)
			if err != nil {
				return nil, err
			}
			setPart(value.Bool(true), nil, ds)
		}
	}
	var gMin, gMax value.Value // full mode: global min/max (first/last non-nullish in the field-sorted stream)

	// handleNeedGen: generate the grid from lastSeen+step up to densifyVal (or rangeEnd) exclusive, then emit
	// the current document; advance the partition's stored value past the generated grid (and onto densifyVal
	// if it is itself on-step).
	handleNeedGen := func(keyDoc *value.Document, key, lastSeen, densifyVal value.Value, raw bson.Raw) error {
		nextGen, err := ex.densifyIncrement(lastSeen)
		if err != nil {
			return err
		}
		if value.Compare(densifyVal, nextGen) <= 0 || (rangeEnd != nil && value.Compare(nextGen, rangeEnd) >= 0) {
			if value.Compare(densifyVal, nextGen) == 0 {
				setPart(key, keyDoc, densifyVal)
			}
			out = append(out, raw)
			return nil
		}
		maxRange := densifyVal
		if rangeEnd != nil && value.Compare(rangeEnd, densifyVal) <= 0 {
			maxRange = rangeEnd
		}
		setPart(key, keyDoc, nextGen)
		last, haveLast, err := genRange(keyDoc, nextGen, maxRange, false)
		if err != nil {
			return err
		}
		if haveLast {
			setPart(key, keyDoc, last)
			ng, err := ex.densifyIncrement(last)
			if err != nil {
				return err
			}
			if value.Compare(densifyVal, ng) == 0 {
				setPart(key, keyDoc, densifyVal)
			}
		}
		out = append(out, raw)
		return nil
	}

	// checkFirst: a partition's first relevant document — densify from rangeStart (explicit) or the global
	// min (full) if this document is above it, else just record and pass through.
	checkFirst := func(keyDoc *value.Document, key, densifyVal value.Value, raw bson.Raw) error {
		if rangeStart != nil && value.Compare(densifyVal, rangeStart) > 0 {
			setPart(key, keyDoc, rangeStart)
			ds, err := ex.densifyDecrement(rangeStart)
			if err != nil {
				return err
			}
			return handleNeedGen(keyDoc, key, ds, densifyVal, raw)
		}
		if isFull {
			ngMin, err := ex.densifyIncrement(gMin)
			if err != nil {
				return err
			}
			if value.Compare(densifyVal, gMin) > 0 && value.Compare(densifyVal, ngMin) > 0 {
				dgm, err := ex.densifyDecrement(gMin)
				if err != nil {
					return err
				}
				return handleNeedGen(keyDoc, key, dgm, densifyVal, raw)
			} else if value.Compare(densifyVal, gMin) > 0 {
				dgm, err := ex.densifyDecrement(gMin)
				if err != nil {
					return err
				}
				setPart(key, keyDoc, dgm)
				out = append(out, raw)
				return nil
			}
		}
		setPart(key, keyDoc, densifyVal)
		out = append(out, raw)
		return nil
	}

	consumedFirst := false
	for _, raw := range sorted {
		d, derr := value.FromRaw(raw)
		if derr != nil {
			return nil, mongoerr.Internal("decode densify input: " + derr.Error())
		}
		fv := densifyGetField(d, ex.field)
		if densifyNullish(fv) {
			out = append(out, raw) // nullish densify field → pass through, not densified
			consumedFirst = true
			continue
		}
		// getFromValue (5733201): numeric or date; assertDensifyType (6053600): the type must match the step's
		// unit-mode (numeric ⇔ no unit, date ⇔ unit).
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
		if ex.boundsKind != densifyExplicit && densifyDecimal(fv) {
			// partition/full anchor the grid at a real value; a decimal anchor diverges by a ULP (decimal-math-ops.md).
			return nil, mongoerr.Unimplemented("$densify 'partition'/'full' bounds with a decimal densify value")
		}
		key := value.Value(value.Bool(true))
		var keyDoc *value.Document
		if ex.partExpr != nil {
			kv, kerr := ex.partExpr.Eval(&expr.EvalCtx{Root: d})
			if kerr != nil {
				return nil, kerr
			}
			key = kv
			keyDoc, _ = kv.(*value.Document)
		}
		if isFull {
			gMax = fv
			if gMin == nil {
				gMin = fv
			}
		}
		switch {
		case !consumedFirst:
			consumedFirst = true
			if err := checkFirst(keyDoc, key, fv, raw); err != nil {
				return nil, err
			}
		case findPart(key) != nil:
			p := findPart(key)
			lastPartitionVal := p.val
			if rangeEnd != nil && value.Compare(lastPartitionVal, rangeEnd) >= 0 {
				out = append(out, raw) // partition already densified to the end of the range
				continue
			}
			if rangeStart != nil && value.Compare(rangeStart, lastPartitionVal) > 0 {
				ds, err := ex.densifyDecrement(rangeStart)
				if err != nil {
					return nil, err
				}
				lastPartitionVal = ds
			}
			if value.Compare(lastPartitionVal, fv) > 0 {
				out = append(out, raw) // document is below the densification range
				continue
			}
			if err := handleNeedGen(keyDoc, key, lastPartitionVal, fv, raw); err != nil {
				return nil, err
			}
		default:
			if err := checkFirst(keyDoc, key, fv, raw); err != nil {
				return nil, err
			}
		}
	}

	// handleSourceExhausted: finish each partition's grid up to the relevant max (full: global max, inclusive;
	// explicit: rangeEnd, exclusive; partition: nothing). minOverride forces the chain to start at the bound
	// when the partition was never advanced into the range.
	var finishMax, minOverride value.Value
	finishInclusive := false
	switch {
	case isFull:
		finishMax, minOverride, finishInclusive = gMax, gMin, true
	case rangeEnd != nil:
		finishMax, minOverride = rangeEnd, rangeStart
	}
	if finishMax != nil {
		for _, p := range parts {
			valToGenerate, err := ex.densifyIncrement(p.val)
			if err != nil {
				return nil, err
			}
			if minOverride != nil && value.Compare(minOverride, p.val) > 0 {
				valToGenerate = minOverride
			}
			cmp := value.Compare(valToGenerate, finishMax)
			if cmp > 0 || (cmp == 0 && !finishInclusive) {
				continue // partition is done
			}
			if _, _, err := genRange(p.keyDoc, valToGenerate, finishMax, finishInclusive); err != nil {
				return nil, err
			}
		}
	}

	return out, nil
}

// densifyDecimal reports whether v is a NumberDecimal (whose increment would be a ULP off mongod's
// Intel-BID arithmetic via ericlagergren — decimal-math-ops.md).
func densifyDecimal(v value.Value) bool { return v.Type() == value.TypeDecimal128 }

// densifyNonInteger reports whether v is double- or decimal-TYPED — the deferred explicit/'full' grid-anchor
// types whose decrement/increment first value is path-dependent for non-integers (integers make
// incr(decr(x)) == x).
func densifyNonInteger(v value.Value) bool {
	t := v.Type()
	return t == value.TypeDouble || t == value.TypeDecimal128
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
