package mongotest

// The set expressions ($setUnion/$setIntersection/$setDifference/$setEquals/$setIsSubset) on the shared
// byteExact "array" region. (The family's coverage generator is the shared genNumericKindsOperand; its
// corpus/spec are in the conformance file.)
var setOpExprOps = []string{"$setUnion", "$setIntersection", "$setDifference", "$setEquals", "$setIsSubset"}
