package expr

import (
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// hashedkey.go — $toHashedIndexKey (ExpressionToHashedIndexKey, expression.cpp): the BSONElementHasher
// hash64 of the argument's value with the default seed, the value mongod stores for a hashed index /
// hashed shard key. Unlike the fixed-arity single-argument operators, its parse is parseOperand on the
// raw argument (NOT parseArguments), so an array argument is a single array value to hash — never an
// argument list — and there is no arity check.

// parseToHashedIndexKey builds the node for {$toHashedIndexKey: <expression>}.
func parseToHashedIndexKey(rv bson.RawValue, pc *parseCtx) (Expr, error) {
	arg, err := parseOperand(rv, pc)
	if err != nil {
		return nil, err
	}
	return &singleArgExpr{op: "$toHashedIndexKey", fn: toHashedIndexKeyOf, args: []Expr{arg}}, nil
}

// toHashedIndexKeyOf is the evaluation: hash64 of the (missing→null) value as a NumberLong. mongod
// returns Value(long long), i.e. always a NumberLong, regardless of the hash's magnitude.
func toHashedIndexKeyOf(v value.Value) (value.Value, error) {
	return value.Int64(value.HashIndexKey(v)), nil
}
