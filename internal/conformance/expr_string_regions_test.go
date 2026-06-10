package conformance

// stringNullPropExprOps are the null-PROPAGATING string-strict operators ($split/$trim*/$replace*/$indexOf*) —
// the eight atoms the "stringStrict" region family drives through one honest three-region cover
// (stringNullPropPartition): a string INPUT → byteExact success, nullish → null, non-string → eval error. Each
// op's success result differs (an array / a string / an int) yet all are byteExact; the operand-Domain claim is
// shared. The other arguments are held at valid constants in the region runs; their positional / arg-shape error
// space is the agreement run TestDiffStringClusterAgreement (regions ⊥ agreement, domain-algebra.md §6).
var stringNullPropExprOps = []string{
	"$split", "$trim", "$ltrim", "$rtrim",
	"$indexOfBytes", "$indexOfCP", "$replaceOne", "$replaceAll",
}
