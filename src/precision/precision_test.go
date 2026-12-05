package precision

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

func TestRoundingModes(t *testing.T) {
	// Test HalfEven vs HalfUp vs Truncate on ties at 1e-8 boundary and at 2 decimals.
	cases := []struct {
		name     string
		input    string
		places   int
		mode     RoundingMode
		expected string
	}{
		{"half-even tie down", "10.125", 2, RoundHalfEven, "10.12"},
		{"half-even tie up", "10.135", 2, RoundHalfEven, "10.14"},
		{"half-up tie pos", "10.125", 2, RoundHalfUp, "10.13"},
		{"half-up tie neg", "-10.125", 2, RoundHalfUp, "-10.13"},
		{"half-even tie neg even", "-10.125", 2, RoundHalfEven, "-10.12"},
		{"half-even tie neg odd", "-10.135", 2, RoundHalfEven, "-10.14"},
		{"truncate pos", "10.129", 2, RoundTruncate, "10.12"},
		{"truncate neg", "-10.129", 2, RoundTruncate, "-10.12"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := FromString(tc.input)
			if err != nil {
				t.Fatalf("FromString(%q): %v", tc.input, err)
			}
			got, err := d.Round(tc.places, tc.mode)
			if err != nil {
				t.Fatalf("Round: %v", err)
			}
			if got.String() != tc.expected {
				t.Fatalf("got %s, want %s", got.String(), tc.expected)
			}
		})
	}
}

func TestFromStringRoundingAt8thDecimal(t *testing.T) {
	// 0.000000005 -> tie with even 0 -> 0
	d1, err := FromString("0.000000005")
	if err != nil {
		t.Fatal(err)
	}
	if d1.Raw() != 0 {
		t.Fatalf("got %d, want 0", d1.Raw())
	}
	// 0.000000015 -> tie with odd 1 -> 2
	d2, err := FromString("0.000000015")
	if err != nil {
		t.Fatal(err)
	}
	if d2.Raw() != 2 {
		t.Fatalf("got %d, want 2", d2.Raw())
	}
}

func TestOverflowGuards(t *testing.T) {
	maxDec := FromRaw(math.MaxInt64)
	minDec := FromRaw(math.MinInt64)
	one, _ := FromString("1")

	if _, err := maxDec.Add(one); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow on Add, got %v", err)
	}
	if _, err := minDec.Sub(one); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow on Sub, got %v", err)
	}
	if _, err := minDec.Neg(); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow on Neg(MinInt64), got %v", err)
	}
	if _, err := FromFloat64(math.NaN(), RoundHalfEven); err != ErrNonFiniteFloat {
		t.Fatalf("expected ErrNonFiniteFloat on NaN, got %v", err)
	}
	if _, err := FromFloat64(math.Inf(1), RoundHalfEven); err != ErrNonFiniteFloat {
		t.Fatalf("expected ErrNonFiniteFloat on +Inf, got %v", err)
	}
	if _, err := FromFloat64(1e12, RoundHalfEven); err != ErrOverflow {
		t.Fatalf("expected ErrOverflow on huge float, got %v", err)
	}
	if _, err := one.MulRatio(1, 0, RoundHalfEven); err != ErrDivisionByZero {
		t.Fatalf("expected ErrDivisionByZero, got %v", err)
	}
}

func TestKahanCancellationAndOrderIndependence(t *testing.T) {
	// Classic Neumaier test: 1.0 + 1e16 + 1.0 - 1e16 should yield 2.0 (naive gives 0.0).
	terms := []float64{1.0, 1e16, 1.0, -1e16}
	got := KahanSumSlice(terms)
	if got != 2.0 {
		t.Fatalf("Neumaier sum failed: got %v, want 2.0", got)
	}

	// Random shuffling of 500 mixed-magnitude cash flows vs 256-bit big.Float reference.
	rng := rand.New(rand.NewSource(42))
	base := make([]float64, 500)
	ref := new(big.Float).SetPrec(256)
	for i := range base {
		// Mix large principal flows and tiny fractional coupons.
		if i%50 == 0 {
			base[i] = 1e6 + rng.Float64()
		} else {
			base[i] = (rng.Float64() - 0.3) * 1e-4
		}
		ref.Add(ref, new(big.Float).SetPrec(256).SetFloat64(base[i]))
	}
	refF, _ := ref.Float64()

	for trial := 0; trial < 20; trial++ {
		shuffled := make([]float64, len(base))
		copy(shuffled, base)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		sum := KahanSumSlice(shuffled)
		if math.Abs(sum-refF) > 1e-10 {
			t.Fatalf("trial %d: Kahan sum %v diverged from 256-bit big.Float %v", trial, sum, refF)
		}
	}
}

func TestBigFloat256Parity(t *testing.T) {
	principal, err := FromString("1000000.00")
	if err != nil {
		t.Fatal(err)
	}
	// Exact coupon: 1,000,000 * 0.0725 * (91 / 365)
	c, err := ExactCoupon(principal, 0.0725, 91, 365, RoundHalfEven)
	if err != nil {
		t.Fatal(err)
	}

	pBig := new(big.Float).SetPrec(256).SetInt64(1_000_000)
	rBig := new(big.Float).SetPrec(256).SetFloat64(0.0725)
	nBig := new(big.Float).SetPrec(256).SetInt64(91)
	dBig := new(big.Float).SetPrec(256).SetInt64(365)
	expectedBig := new(big.Float).SetPrec(256).Mul(pBig, rBig)
	expectedBig.Mul(expectedBig, nBig)
	expectedBig.Quo(expectedBig, dBig)
	expF, _ := expectedBig.Float64()

	if math.Abs(c.ToFloat64()-expF) > 1e-8 {
		t.Fatalf("ExactCoupon %v differed from 256-bit big.Float %v", c.ToFloat64(), expF)
	}
}
