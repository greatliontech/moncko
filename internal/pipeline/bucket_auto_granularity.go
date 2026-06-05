package pipeline

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"

	"github.com/greatliontech/moncko/internal/mongoerr"
	"github.com/greatliontech/moncko/internal/value"
	"go.mongodb.org/mongo-driver/v2/bson"
)

type bucketAutoRounder interface {
	roundUp(value.Value) value.Value
	roundDown(value.Value) value.Value
}

type bucketAutoPreferredRounder struct{ series []float64 }

type bucketAutoPowersOfTwoRounder struct{}

var bucketAutoGranularities = map[string]bucketAutoRounder{
	"R5":        bucketAutoPreferredRounder{[]float64{10, 16, 25, 40, 63}},
	"R10":       bucketAutoPreferredRounder{[]float64{100, 125, 160, 200, 250, 315, 400, 500, 630, 800}},
	"R20":       bucketAutoPreferredRounder{[]float64{100, 112, 125, 140, 160, 180, 200, 224, 250, 280, 315, 355, 400, 450, 500, 560, 630, 710, 800, 900}},
	"R40":       bucketAutoPreferredRounder{[]float64{100, 106, 112, 118, 125, 132, 140, 150, 160, 170, 180, 190, 200, 212, 224, 236, 250, 265, 280, 300, 315, 355, 375, 400, 425, 450, 475, 500, 530, 560, 600, 630, 670, 710, 750, 800, 850, 900, 950}},
	"R80":       bucketAutoPreferredRounder{[]float64{103, 109, 115, 122, 128, 136, 145, 155, 165, 175, 185, 195, 206, 218, 230, 243, 258, 272, 290, 307, 325, 345, 365, 387, 412, 437, 462, 487, 515, 545, 575, 615, 650, 690, 730, 775, 825, 875, 925, 975}},
	"1-2-5":     bucketAutoPreferredRounder{[]float64{10, 20, 50}},
	"E6":        bucketAutoPreferredRounder{[]float64{10, 15, 22, 33, 47, 68}},
	"E12":       bucketAutoPreferredRounder{[]float64{10, 12, 15, 18, 22, 27, 33, 39, 47, 56, 68, 82}},
	"E24":       bucketAutoPreferredRounder{[]float64{10, 11, 12, 13, 15, 16, 18, 20, 22, 24, 27, 30, 33, 36, 39, 43, 47, 51, 56, 62, 68, 75, 82, 91}},
	"E48":       bucketAutoPreferredRounder{[]float64{100, 105, 110, 115, 121, 127, 133, 140, 147, 154, 162, 169, 178, 187, 196, 205, 215, 226, 237, 249, 261, 274, 287, 301, 316, 332, 348, 365, 383, 402, 422, 442, 464, 487, 511, 536, 562, 590, 619, 649, 681, 715, 750, 787, 825, 866, 909, 953}},
	"E96":       bucketAutoPreferredRounder{[]float64{100, 102, 105, 107, 110, 113, 115, 118, 121, 124, 127, 130, 133, 137, 140, 143, 147, 150, 154, 158, 162, 165, 169, 174, 178, 182, 187, 191, 196, 200, 205, 210, 215, 221, 226, 232, 237, 243, 249, 255, 261, 267, 274, 280, 287, 294, 301, 309, 316, 324, 332, 340, 348, 357, 365, 374, 383, 392, 402, 412, 422, 432, 442, 453, 464, 475, 487, 499, 511, 523, 536, 549, 562, 576, 590, 604, 619, 634, 649, 665, 681, 698, 715, 732, 750, 768, 787, 806, 825, 845, 866, 887, 909, 931, 953, 976}},
	"E192":      bucketAutoPreferredRounder{[]float64{100, 101, 102, 104, 105, 106, 107, 109, 110, 111, 113, 114, 115, 117, 118, 120, 121, 123, 124, 126, 127, 129, 130, 132, 133, 135, 137, 138, 140, 142, 143, 145, 147, 149, 150, 152, 154, 156, 158, 160, 162, 164, 165, 167, 169, 172, 174, 176, 178, 180, 182, 184, 187, 189, 191, 193, 196, 198, 200, 203, 205, 208, 210, 213, 215, 218, 221, 223, 226, 229, 232, 234, 237, 240, 243, 246, 249, 252, 255, 258, 261, 264, 267, 271, 274, 277, 280, 284, 287, 291, 294, 298, 301, 305, 309, 312, 316, 320, 324, 328, 332, 336, 340, 344, 348, 352, 357, 361, 365, 370, 374, 379, 383, 388, 392, 397, 402, 407, 412, 417, 422, 427, 432, 437, 442, 448, 453, 459, 464, 470, 475, 481, 487, 493, 499, 505, 511, 517, 523, 530, 536, 542, 549, 556, 562, 569, 576, 583, 590, 597, 604, 612, 619, 626, 634, 642, 649, 657, 665, 673, 681, 690, 698, 706, 715, 723, 732, 741, 750, 759, 768, 777, 787, 796, 806, 816, 825, 835, 845, 856, 866, 876, 887, 898, 909, 920, 931, 942, 953, 965, 976, 988}},
	"POWERSOF2": bucketAutoPowersOfTwoRounder{},
}

func parseBucketAutoGranularity(v value.Value) (bucketAutoRounder, error) {
	s, ok := v.(value.Str)
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeBucketAutoGranularityType, "The $bucketAuto 'granularity' field must be a string, but found type: %s", bucketAutoTypeName(v))
	}
	r, ok := bucketAutoGranularities[string(s)]
	if !ok {
		return nil, mongoerr.Newf(mongoerr.CodeBucketAutoBadGranularity, "Unknown rounding granularity '%s'", string(s))
	}
	return r, nil
}

func validateBucketAutoGranularityKey(v value.Value) error {
	if !value.IsNumeric(v) {
		return mongoerr.Newf(mongoerr.CodeBucketAutoGranNonNumeric, "$bucketAuto can specify a 'granularity' with numeric boundaries only, but found a value with type: %s", bucketAutoTypeName(v))
	}
	d := value.CoerceToDouble(v)
	if math.IsNaN(d) {
		return mongoerr.New(mongoerr.CodeBucketAutoGranNaN, "$bucketAuto can specify a 'granularity' with numeric boundaries only, but found a NaN")
	}
	if d < 0 {
		return mongoerr.New(mongoerr.CodeBucketAutoGranNegative, "$bucketAuto can specify a 'granularity' with non-negative numbers only, but found a negative number")
	}
	return nil
}

func bucketAutoTypeName(v value.Value) string {
	if value.IsMissing(v) {
		return "missing"
	}
	return v.Type().Name()
}

func (r bucketAutoPreferredRounder) roundUp(v value.Value) value.Value {
	d := value.CoerceToDouble(v)
	if d == 0 || math.IsInf(d, 0) {
		return v
	}
	if dec, ok := v.(value.Decimal); ok {
		return r.roundUpDecimal(dec)
	}
	multiplier := 1.0
	for d >= r.series[len(r.series)-1]*multiplier {
		multiplier *= 10
	}
	previousMin := 0.0
	for d < r.series[0]*multiplier {
		previousMin = r.series[0] * multiplier
		multiplier /= 10
		if d >= r.series[len(r.series)-1]*multiplier {
			return value.Double(previousMin)
		}
	}
	for _, n := range r.series {
		candidate := n * multiplier
		if d < candidate {
			return value.Double(candidate)
		}
	}
	panic("command: preferred granularity roundUp invariant failed")
}

func (r bucketAutoPreferredRounder) roundDown(v value.Value) value.Value {
	d := value.CoerceToDouble(v)
	if d == 0 || math.IsInf(d, 0) {
		return v
	}
	if dec, ok := v.(value.Decimal); ok {
		return r.roundDownDecimal(dec)
	}
	multiplier := 1.0
	for d <= r.series[0]*multiplier {
		multiplier /= 10
	}
	if multiplier == 0 {
		return value.Double(0)
	}
	previousMax := 0.0
	for d > r.series[len(r.series)-1]*multiplier {
		previousMax = r.series[len(r.series)-1] * multiplier
		multiplier *= 10
		if d <= r.series[0]*multiplier {
			return value.Double(previousMax)
		}
	}
	for i, n := range r.series {
		if n*multiplier >= d {
			return value.Double(r.series[i-1] * multiplier)
		}
	}
	panic("command: preferred granularity roundDown invariant failed")
}

func (r bucketAutoPreferredRounder) roundUpDecimal(number value.Decimal) value.Value {
	multiplier := value.DecimalFromInt64(1)
	for value.Compare(number, r.decimalAt(len(r.series)-1, multiplier)) >= 0 {
		multiplier = value.DecimalMul(multiplier, value.DecimalFromInt64(10))
	}
	var previousMin value.Decimal
	for value.Compare(number, r.decimalAt(0, multiplier)) < 0 {
		previousMin = r.decimalAt(0, multiplier)
		multiplier = value.DecimalDivInt(multiplier, 10)
		if value.Compare(number, r.decimalAt(len(r.series)-1, multiplier)) >= 0 {
			return previousMin
		}
	}
	for i := range r.series {
		candidate := r.decimalAt(i, multiplier)
		if value.Compare(number, candidate) < 0 {
			return candidate
		}
	}
	panic("command: preferred decimal granularity roundUp invariant failed")
}

func (r bucketAutoPreferredRounder) roundDownDecimal(number value.Decimal) value.Value {
	multiplier := value.DecimalFromInt64(1)
	for value.Compare(number, r.decimalAt(0, multiplier)) <= 0 {
		multiplier = value.DecimalDivInt(multiplier, 10)
	}
	var previousMax value.Decimal
	for value.Compare(number, r.decimalAt(len(r.series)-1, multiplier)) > 0 {
		previousMax = r.decimalAt(len(r.series)-1, multiplier)
		multiplier = value.DecimalMul(multiplier, value.DecimalFromInt64(10))
		if value.Compare(number, r.decimalAt(0, multiplier)) <= 0 {
			return previousMax
		}
	}
	for i := range r.series {
		if value.Compare(r.decimalAt(i, multiplier), number) >= 0 {
			return r.decimalAt(i-1, multiplier)
		}
	}
	panic("command: preferred decimal granularity roundDown invariant failed")
}

func (r bucketAutoPreferredRounder) decimalAt(i int, multiplier value.Decimal) value.Decimal {
	return value.DecimalMul(bucketAutoDecimalFromSeriesDouble(r.series[i]), multiplier)
}

func bucketAutoDecimalFromSeriesDouble(n float64) value.Decimal {
	// MongoDB stores preferred-number series as doubles and converts them with Decimal128(double),
	// whose default kRoundTo15Digits quantization preserves trailing zeros in boundary cohorts.
	s := strconv.FormatInt(int64(n), 10)
	if len(s) < 15 {
		s += "." + strings.Repeat("0", 15-len(s))
	}
	return bucketAutoDecimalFromString(s)
}

func (bucketAutoPowersOfTwoRounder) roundUp(v value.Value) value.Value {
	d := value.CoerceToDouble(v)
	if d == 0 {
		return v
	}
	if dec, ok := v.(value.Decimal); ok {
		if dec.InfSign() != 0 {
			return v
		}
		return roundDecimalPowerOfTwoUp(dec)
	}
	if math.IsInf(d, 0) {
		return v
	}
	switch n := v.(type) {
	case value.Int32:
		return bucketAutoPow2(bits.Len64(uint64(int32(n))))
	case value.Int64:
		return bucketAutoPow2(bits.Len64(uint64(int64(n))))
	default:
		return bucketAutoPow2(int(math.Floor(math.Log2(d)) + 1))
	}
}

func (bucketAutoPowersOfTwoRounder) roundDown(v value.Value) value.Value {
	d := value.CoerceToDouble(v)
	if d == 0 {
		return v
	}
	if dec, ok := v.(value.Decimal); ok {
		if dec.InfSign() != 0 {
			return v
		}
		return roundDecimalPowerOfTwoDown(dec)
	}
	if math.IsInf(d, 0) {
		return v
	}
	switch n := v.(type) {
	case value.Int32:
		return bucketAutoPow2(powerOfTwoRoundDownExp(uint64(int32(n))))
	case value.Int64:
		return bucketAutoPow2(powerOfTwoRoundDownExp(uint64(int64(n))))
	default:
		return bucketAutoPow2(int(math.Ceil(math.Log2(d)) - 1))
	}
}

func powerOfTwoRoundDownExp(n uint64) int {
	if n&(n-1) == 0 {
		return bits.Len64(n) - 2
	}
	return bits.Len64(n) - 1
}

func bucketAutoPow2(exp int) value.Value {
	if exp < 0 || exp > 62 {
		return value.Double(math.Ldexp(1, exp))
	}
	return value.IntOrLong(int64(1) << exp)
}

func roundDecimalPowerOfTwoUp(number value.Decimal) value.Value {
	return decimalPow2(decimalPowerOfTwoExp(number, true))
}

func roundDecimalPowerOfTwoDown(number value.Decimal) value.Value {
	return decimalPow2(decimalPowerOfTwoExp(number, false))
}

func decimalPowerOfTwoExp(number value.Decimal, up bool) int {
	sig, exp10, err := bson.NewDecimal128(number.H, number.L).BigInt()
	if err != nil {
		panic("command: non-finite Decimal128 reached POWERSOF2 exponent")
	}
	if sig.Sign() < 0 {
		sig = new(big.Int).Neg(sig)
	}
	num := new(big.Int).Set(sig)
	den := big.NewInt(1)
	if exp10 >= 0 {
		num.Mul(num, pow10Big(exp10))
	} else {
		den = pow10Big(-exp10)
	}
	floor := floorLog2Rat(num, den)
	cmpFloor := comparePow2ToRat(floor, num, den)
	if up {
		upper := floor + 1
		if cmpFloor != 0 && decimalLogRoundsToIntegerFromBelow(num, den, upper) {
			return upper + 1
		}
		return upper
	}
	if cmpFloor == 0 || decimalLogRoundsToIntegerFromAbove(num, den, floor) {
		return floor - 1
	}
	return floor
}

func decimalLogRoundsToIntegerFromAbove(num, den *big.Int, exp int) bool {
	threshold := logIntegerHalfULPThreshold(exp, 1)
	if threshold.Sign() == 0 {
		return false
	}
	return relativeAbovePower(num, den, exp).Cmp(threshold) <= 0
}

func decimalLogRoundsToIntegerFromBelow(num, den *big.Int, exp int) bool {
	threshold := logIntegerHalfULPThreshold(exp, -1)
	if threshold.Sign() == 0 {
		return false
	}
	return relativeBelowPower(num, den, exp).Cmp(threshold) <= 0
}

func logIntegerHalfULPThreshold(exp, direction int) *big.Rat {
	f := float64(exp)
	neighbor := math.Nextafter(f, math.Inf(direction))
	halfULP := math.Abs(neighbor-f) / 2
	if halfULP == 0 {
		return new(big.Rat)
	}
	return new(big.Rat).SetFloat64(math.Ln2 * halfULP)
}

func relativeAbovePower(num, den *big.Int, exp int) *big.Rat {
	pNum, pDen := pow2Parts(exp)
	r := new(big.Rat).SetFrac(new(big.Int).Mul(num, pDen), new(big.Int).Mul(den, pNum))
	return r.Sub(r, big.NewRat(1, 1))
}

func relativeBelowPower(num, den *big.Int, exp int) *big.Rat {
	pNum, pDen := pow2Parts(exp)
	r := new(big.Rat).SetFrac(new(big.Int).Mul(num, pDen), new(big.Int).Mul(den, pNum))
	return r.Sub(big.NewRat(1, 1), r)
}

func pow2Parts(exp int) (*big.Int, *big.Int) {
	if exp >= 0 {
		return new(big.Int).Lsh(big.NewInt(1), uint(exp)), big.NewInt(1)
	}
	return big.NewInt(1), new(big.Int).Lsh(big.NewInt(1), uint(-exp))
}

func floorLog2Rat(num, den *big.Int) int {
	k := num.BitLen() - den.BitLen()
	for comparePow2ToRat(k, num, den) > 0 {
		k--
	}
	for comparePow2ToRat(k+1, num, den) <= 0 {
		k++
	}
	return k
}

func comparePow2ToRat(exp int, num, den *big.Int) int {
	if exp >= 0 {
		left := new(big.Int).Lsh(new(big.Int).Set(den), uint(exp))
		return left.Cmp(num)
	}
	right := new(big.Int).Lsh(new(big.Int).Set(num), uint(-exp))
	return den.Cmp(right)
}

func pow10Big(exp int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exp)), nil)
}

func decimalPow2(exp int) value.Decimal {
	if exp >= 0 {
		return bucketAutoDecimalFromCoeffScale(new(big.Int).Lsh(big.NewInt(1), uint(exp)).String(), 0)
	}
	scale := -exp
	return bucketAutoDecimalFromCoeffScale(new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(scale)), nil).String(), scale)
}

func bucketAutoDecimalFromCoeffScale(coeff string, scale int) value.Decimal {
	originalLen := len(coeff)
	exp10 := -scale + originalLen - 34
	if originalLen < 34 {
		coeff += strings.Repeat("0", 34-originalLen)
		return bucketAutoDecimalFromString(coeff + "E" + strconv.Itoa(exp10))
	}
	if originalLen > 34 {
		keep, rest := coeff[:34], coeff[34:]
		if shouldRoundDecimalCoefficient(keep, rest) {
			n, ok := new(big.Int).SetString(keep, 10)
			if !ok {
				panic("command: bad Decimal128 coefficient " + keep)
			}
			n.Add(n, big.NewInt(1))
			keep = n.String()
			if len(keep) > 34 {
				keep = "1" + strings.Repeat("0", 33)
				exp10++
			}
		}
		coeff = keep
	}
	if exp10 > 6111 {
		return value.DecimalInf(1)
	}
	if exp10 < -6176 {
		return value.DecimalZero()
	}
	return bucketAutoDecimalFromString(coeff + "E" + strconv.Itoa(exp10))
}

func shouldRoundDecimalCoefficient(keep, rest string) bool {
	if rest[0] < '5' {
		return false
	}
	if rest[0] > '5' {
		return true
	}
	for _, c := range rest[1:] {
		if c != '0' {
			return true
		}
	}
	return (keep[len(keep)-1]-'0')%2 == 1
}

func bucketAutoDecimalFromString(s string) value.Decimal {
	d, err := bson.ParseDecimal128(s)
	if err != nil {
		panic("command: bad bucketAuto decimal constant " + s)
	}
	h, l := d.GetBytes()
	return value.Decimal{H: h, L: l}
}
