package conformance

// accumExprOps are the accumulators mongod also exposes as aggregation expressions (ExpressionFromAccumulator):
// $sum/$avg/$min/$max/$stdDevPop/$stdDevSamp. They share a single byteExact "any value" region — the kernel
// skips non-numeric/nullish input and returns a number or null, never an error (catalogue.AccumExprPartitions).
// The multi-argument / arg-shape space is a regions-⊥-agreement run (TestDiffAccumExprAgreement). The coverage
// generator is genAnyTypeOperand (the region's Domain is every operand kind).
var accumExprOps = []string{"$sum", "$avg", "$min", "$max", "$stdDevPop", "$stdDevSamp"}
