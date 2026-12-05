// Package precision provides fixed-point decimal arithmetic (scaled by 1e8),
// exact rational coupon accounting via math/big.Rat, and Neumaier/Kahan
// compensated summation to prevent catastrophic cancellation in PV discounting.
package precision

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

const (
	// ScaleDecimals is the number of fractional digits in Decimal.
	ScaleDecimals = 8
	// Scale is 10^8, giving sub-nano precision per unit of currency.
	Scale int64 = 100_000_000
)

var (
	ErrOverflow        = errors.New("precision: fixed-point arithmetic overflow")
	ErrDivisionByZero  = errors.New("precision: division by zero")
	ErrNonFiniteFloat  = errors.New("precision: non-finite float64 (NaN or Inf)")
	ErrInvalidDecimal  = errors.New("precision: invalid decimal string")
	ErrInvalidDecimals = errors.New("precision: invalid rounding decimal places")

	scaleBigInt = big.NewInt(Scale)
)

// RoundingMode controls how fractional remainders beyond target precision are rounded.
type RoundingMode uint8

const (
	// RoundHalfEven implements IEEE/Banker's round-half-to-even.
	RoundHalfEven RoundingMode = iota
	// RoundHalfUp rounds ties away from zero.
	RoundHalfUp
	// RoundTruncate truncates toward zero.
	RoundTruncate
)

// Decimal is a fixed-point number scaled by 10^8.
type Decimal struct {
	raw int64
}

// Zero returns the zero Decimal.
func Zero() Decimal { return Decimal{raw: 0} }

// FromRaw constructs a Decimal from an already-scaled int64 value.
func FromRaw(raw int64) Decimal { return Decimal{raw: raw} }

// Raw returns the underlying int64 scaled by 10^8.
func (d Decimal) Raw() int64 { return d.raw }

// IsZero reports whether d == 0.
func (d Decimal) IsZero() bool { return d.raw == 0 }

// Neg returns -d with overflow checking for math.MinInt64.
func (d Decimal) Neg() (Decimal, error) {
	if d.raw == math.MinInt64 {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: -d.raw}, nil
}

// Abs returns |d| with overflow checking for math.MinInt64.
func (d Decimal) Abs() (Decimal, error) {
	if d.raw < 0 {
		return d.Neg()
	}
	return d, nil
}

// Cmp returns -1 if d < other, 0 if d == other, +1 if d > other.
func (d Decimal) Cmp(other Decimal) int {
	if d.raw < other.raw {
		return -1
	}
	if d.raw > other.raw {
		return 1
	}
	return 0
}

// FromFloat64 converts a finite float64 to Decimal using the requested rounding mode.
func FromFloat64(v float64, mode RoundingMode) (Decimal, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return Decimal{}, ErrNonFiniteFloat
	}
	scaled := v * float64(Scale)
	var rounded float64
	switch mode {
	case RoundHalfEven:
		rounded = math.RoundToEven(scaled)
	case RoundHalfUp:
		rounded = math.Round(scaled)
	case RoundTruncate:
		rounded = math.Trunc(scaled)
	default:
		rounded = math.RoundToEven(scaled)
	}
	if rounded > float64(math.MaxInt64-512) || rounded < float64(math.MinInt64+512) {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: int64(rounded)}, nil
}

// FromString parses an exact base-10 string into a Decimal without float64 intermediate error.
// Excess fractional digits beyond 8 are rounded with RoundHalfEven.
func FromString(s string) (Decimal, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Decimal{}, ErrInvalidDecimal
	}
	neg := false
	switch s[0] {
	case '-':
		neg = true
		s = s[1:]
	case '+':
		s = s[1:]
	}
	if s == "" {
		return Decimal{}, ErrInvalidDecimal
	}
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return Decimal{}, ErrInvalidDecimal
	}
	intPartStr := parts[0]
	fracPartStr := ""
	if len(parts) == 2 {
		fracPartStr = parts[1]
	}
	if intPartStr == "" && fracPartStr == "" {
		return Decimal{}, ErrInvalidDecimal
	}

	var intPart int64
	if intPartStr != "" {
		val, err := strconv.ParseInt(intPartStr, 10, 64)
		if err != nil || val < 0 {
			return Decimal{}, ErrInvalidDecimal
		}
		intPart = val
	}
	if intPart > math.MaxInt64/Scale {
		return Decimal{}, ErrOverflow
	}
	base := intPart * Scale

	var fracScaled int64
	if fracPartStr != "" {
		for i := 0; i < len(fracPartStr); i++ {
			if fracPartStr[i] < '0' || fracPartStr[i] > '9' {
				return Decimal{}, ErrInvalidDecimal
			}
		}
		if len(fracPartStr) <= ScaleDecimals {
			padded := fracPartStr + strings.Repeat("0", ScaleDecimals-len(fracPartStr))
			v, err := strconv.ParseInt(padded, 10, 64)
			if err != nil {
				return Decimal{}, ErrInvalidDecimal
			}
			fracScaled = v
		} else {
			mainStr := fracPartStr[:ScaleDecimals]
			remStr := fracPartStr[ScaleDecimals:]
			v, err := strconv.ParseInt(mainStr, 10, 64)
			if err != nil {
				return Decimal{}, ErrInvalidDecimal
			}
			fracScaled = v
			// Half-even rounding on trailing digits.
			firstRem := remStr[0]
			hasMoreNonZero := false
			for i := 1; i < len(remStr); i++ {
				if remStr[i] != '0' {
					hasMoreNonZero = true
					break
				}
			}
			roundUp := false
			if firstRem > '5' {
				roundUp = true
			} else if firstRem == '5' {
				if hasMoreNonZero || (fracScaled%2 != 0) {
					roundUp = true
				}
			}
			if roundUp {
				fracScaled++
			}
		}
	}

	if base > math.MaxInt64-fracScaled {
		return Decimal{}, ErrOverflow
	}
	total := base + fracScaled
	if neg {
		total = -total
	}
	return Decimal{raw: total}, nil
}

// ToFloat64 returns the float64 representation of d.
func (d Decimal) ToFloat64() float64 {
	return float64(d.raw) / float64(Scale)
}

// Rat returns the exact rational representation of d.
func (d Decimal) Rat() *big.Rat {
	return big.NewRat(d.raw, Scale)
}

// String formats d with trimmed trailing fractional zeroes (minimum 2 decimals if non-integer or exact).
func (d Decimal) String() string {
	neg := d.raw < 0
	abs := d.raw
	if neg {
		if abs == math.MinInt64 {
			// Fallback via big.Int for MinInt64
			r := d.Rat()
			return r.FloatString(ScaleDecimals)
		}
		abs = -abs
	}
	whole := abs / Scale
	frac := abs % Scale
	if frac == 0 {
		if neg {
			return fmt.Sprintf("-%d", whole)
		}
		return fmt.Sprintf("%d", whole)
	}
	fracStr := fmt.Sprintf("%08d", frac)
	fracStr = strings.TrimRight(fracStr, "0")
	if neg {
		return fmt.Sprintf("-%d.%s", whole, fracStr)
	}
	return fmt.Sprintf("%d.%s", whole, fracStr)
}

// Add returns d + other with overflow checking.
func (d Decimal) Add(other Decimal) (Decimal, error) {
	if (other.raw > 0 && d.raw > math.MaxInt64-other.raw) ||
		(other.raw < 0 && d.raw < math.MinInt64-other.raw) {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: d.raw + other.raw}, nil
}

// Sub returns d - other with overflow checking.
func (d Decimal) Sub(other Decimal) (Decimal, error) {
	if (other.raw < 0 && d.raw > math.MaxInt64+other.raw) ||
		(other.raw > 0 && d.raw < math.MinInt64+other.raw) {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: d.raw - other.raw}, nil
}

// MulRatio multiplies d by num/den using 128-bit safe big.Int division with rounding.
func (d Decimal) MulRatio(num, den int64, mode RoundingMode) (Decimal, error) {
	if den == 0 {
		return Decimal{}, ErrDivisionByZero
	}
	if d.raw == 0 || num == 0 {
		return Zero(), nil
	}
	r := new(big.Rat).SetFrac(big.NewInt(num), big.NewInt(den))
	return d.MulRat(r, mode)
}

// MulDecimal multiplies d by other (both scaled by 10^8) with exact rounding.
func (d Decimal) MulDecimal(other Decimal, mode RoundingMode) (Decimal, error) {
	if d.raw == 0 || other.raw == 0 {
		return Zero(), nil
	}
	// Product raw = (d.raw * other.raw) / Scale
	num := new(big.Int).Mul(big.NewInt(d.raw), big.NewInt(other.raw))
	return divRoundBigInt(num, scaleBigInt, mode)
}

// MulRat multiplies d by an exact *big.Rat and rounds back to 10^-8 precision.
func (d Decimal) MulRat(r *big.Rat, mode RoundingMode) (Decimal, error) {
	if r == nil {
		return Decimal{}, ErrDivisionByZero
	}
	if d.raw == 0 || r.Sign() == 0 {
		return Zero(), nil
	}
	num := new(big.Int).Mul(big.NewInt(d.raw), r.Num())
	return divRoundBigInt(num, r.Denom(), mode)
}

// Round rounds d to `places` decimal places (0 <= places <= 8).
func (d Decimal) Round(places int, mode RoundingMode) (Decimal, error) {
	if places < 0 || places > ScaleDecimals {
		return Decimal{}, ErrInvalidDecimals
	}
	if places == ScaleDecimals || d.raw == 0 {
		return d, nil
	}
	step := int64(1)
	for i := 0; i < ScaleDecimals-places; i++ {
		step *= 10
	}
	rounded, err := divRoundBigInt(big.NewInt(d.raw), big.NewInt(step), mode)
	if err != nil {
		return Decimal{}, err
	}
	if rounded.raw > math.MaxInt64/step || rounded.raw < math.MinInt64/step {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: rounded.raw * step}, nil
}

// ExactCoupon computes exact periodic coupon = principal * annualRate * yearFraction
// using rational arithmetic before rounding to 10^-8 precision.
func ExactCoupon(principal Decimal, annualRate float64, dcfNum, dcfDen int64, mode RoundingMode) (Decimal, error) {
	if dcfDen == 0 {
		return Decimal{}, ErrDivisionByZero
	}
	if math.IsNaN(annualRate) || math.IsInf(annualRate, 0) {
		return Decimal{}, ErrNonFiniteFloat
	}
	rateRat := new(big.Rat).SetFloat64(annualRate)
	if rateRat == nil {
		return Decimal{}, ErrNonFiniteFloat
	}
	dcfRat := big.NewRat(dcfNum, dcfDen)
	factor := new(big.Rat).Mul(rateRat, dcfRat)
	return principal.MulRat(factor, mode)
}

func divRoundBigInt(num, den *big.Int, mode RoundingMode) (Decimal, error) {
	if den.Sign() == 0 {
		return Decimal{}, ErrDivisionByZero
	}
	// Normalize denominator positive.
	n := new(big.Int).Set(num)
	d := new(big.Int).Set(den)
	if d.Sign() < 0 {
		n.Neg(n)
		d.Neg(d)
	}
	neg := n.Sign() < 0
	absN := new(big.Int).Abs(n)

	q, rem := new(big.Int).QuoRem(absN, d, new(big.Int))
	if rem.Sign() != 0 && mode != RoundTruncate {
		twiceRem := new(big.Int).Lsh(rem, 1)
		cmp := twiceRem.Cmp(d)
		increment := false
		switch mode {
		case RoundHalfUp:
			increment = cmp >= 0
		case RoundHalfEven:
			if cmp > 0 {
				increment = true
			} else if cmp == 0 {
				// Increment if q is odd.
				increment = q.Bit(0) == 1
			}
		}
		if increment {
			q.Add(q, big.NewInt(1))
		}
	}
	if neg {
		q.Neg(q)
	}
	if !q.IsInt64() {
		return Decimal{}, ErrOverflow
	}
	return Decimal{raw: q.Int64()}, nil
}

// KahanSum implements Neumaier's improved Kahan-Babuška compensated summation.
// Zero-value is ready to use and stack-allocatable.
type KahanSum struct {
	sum float64
	c   float64
}

// Add incorporates x into the compensated running sum.
func (k *KahanSum) Add(x float64) {
	t := k.sum + x
	if math.Abs(k.sum) >= math.Abs(x) {
		k.c += (k.sum - t) + x
	} else {
		k.c += (x - t) + k.sum
	}
	k.sum = t
}

// Sum returns the compensated total.
func (k KahanSum) Sum() float64 {
	return k.sum + k.c
}

// Reset clears the accumulator for reuse.
func (k *KahanSum) Reset() {
	k.sum = 0
	k.c = 0
}

// KahanSumSlice returns the Neumaier-compensated sum of xs.
func KahanSumSlice(xs []float64) float64 {
	var k KahanSum
	for _, x := range xs {
		k.Add(x)
	}
	return k.Sum()
}
