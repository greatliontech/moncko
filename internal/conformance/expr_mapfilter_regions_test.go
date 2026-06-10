package conformance

// mapFilterExprOps are the array-loop operators driven by the per-outcome regions (array / null / non-array
// error). The "mapFilter" family reuses the array sources (genArrayV/genStrNullishV/genNonArrayV) and the
// genArrayOpOperand coverage generator; the conformance corpus + spec are in expr_mapfilter_regions_diff_test.go.
var mapFilterExprOps = []string{"$map", "$filter"}
