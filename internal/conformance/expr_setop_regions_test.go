package conformance

// The set expressions, two null-handling groups (the $concat/$strLen asymmetry with isArray): the
// null-PROPAGATING $setUnion/$setIntersection/$setDifference (array→result / nullish→null / non-array→error,
// the shared arrayOpPartition) and the null-ERRORING $setEquals/$setIsSubset (array→bool / any non-array incl
// nullish→error). They reuse the array sources (genArrayV/genStrNullishV/genNonArrayV/genNonArrayInclNullishV).
var setOpExprOps = []string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}
var setOpNullPropExprOps = []string{"$setUnion", "$setIntersection", "$setDifference"}
var setOpStrictExprOps = []string{"$setEquals", "$setIsSubset"}
