package curve

import (
	"math"
	"testing"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
)

func TestKnotRecoveryAndExtrapolation(t *testing.T) {
	tenors := []float64{0.5, 1.0, 2.0, 5.0, 10.0}
	rates := []float64{0.060, 0.062, 0.065, 0.070, 0.073}

	for _, interp := range []Interpolation{LogLinearDiscount, LinearZero, MonotoneCubic} {
		c, err := New("INR-GOV", calendar.Date{}, Continuous, interp, tenors, rates)
		if err != nil {
			t.Fatalf("New(%s): %v", interp, err)
		}
		if c.DiscountFactor(0) != 1.0 {
			t.Fatalf("%s DF(0) = %v, want 1.0", interp, c.DiscountFactor(0))
		}
		for i, tn := range tenors {
			wantDF := math.Exp(-rates[i] * tn)
			if math.Abs(c.DiscountFactor(tn)-wantDF) > 1e-14 {
				t.Fatalf("%s knot %v DF mismatch", interp, tn)
			}
			if math.Abs(c.ZeroRate(tn)-rates[i]) > 1e-14 {
				t.Fatalf("%s knot %v rate mismatch", interp, tn)
			}
		}
		// Flat extrapolation bounds
		if math.Abs(c.ZeroRate(0.1)-rates[0]) > 1e-14 {
			t.Fatalf("%s short flat extrap failed", interp)
		}
		if math.Abs(c.ZeroRate(25.0)-rates[len(rates)-1]) > 1e-14 {
			t.Fatalf("%s long flat extrap failed", interp)
		}
		// Monotonic decreasing DF under positive rates
		prev := 1.0
		for tm := 0.25; tm <= 15.0; tm += 0.25 {
			df := c.DiscountFactor(tm)
			if df >= prev {
				t.Fatalf("%s non-monotonic DF at t=%v: %v >= %v", interp, tm, df, prev)
			}
			prev = df
		}
	}
}

func TestNegativeRatesAndValidation(t *testing.T) {
	// Negative rates under EUR-like curve
	c, err := New("EUR-NEG", calendar.Date{}, Continuous, LogLinearDiscount, []float64{1, 2, 5}, []float64{-0.005, -0.003, 0.001})
	if err != nil {
		t.Fatal(err)
	}
	if c.DiscountFactor(1.0) <= 1.0 {
		t.Fatalf("expected DF(1.0) > 1 for negative yield, got %v", c.DiscountFactor(1.0))
	}

	// Unsorted / duplicate / empty rejections
	if _, err := New("BAD", calendar.Date{}, Continuous, LogLinearDiscount, []float64{2, 1}, []float64{0.05, 0.06}); err == nil {
		t.Fatal("expected unsorted tenor error")
	}
	if _, err := New("BAD", calendar.Date{}, Continuous, LogLinearDiscount, []float64{1, 1}, []float64{0.05, 0.06}); err == nil {
		t.Fatal("expected duplicate tenor error")
	}
	if _, err := New("BAD", calendar.Date{}, Continuous, LogLinearDiscount, nil, nil); err == nil {
		t.Fatal("expected empty curve error")
	}
}

func TestPositiveForwardRatesLogLinear(t *testing.T) {
	c, err := New("POS", calendar.Date{}, Continuous, LogLinearDiscount, []float64{1, 3, 5}, []float64{0.04, 0.05, 0.06})
	if err != nil {
		t.Fatal(err)
	}
	for tm := 0.5; tm < 6.0; tm += 0.5 {
		fwd, err := c.ForwardRate(tm, tm+0.5)
		if err != nil || fwd <= 0 {
			t.Fatalf("expected positive forward rate at [%v, %v], got (%v, %v)", tm, tm+0.5, fwd, err)
		}
	}
}
