package elasticity

import (
	"math"
	"testing"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
)

func TestConstantElasticityAndChainRule(t *testing.T) {
	dc := ConstantElasticity{A: 1e6, Epsilon: 1.75}
	for _, p := range []float64{85.0, 100.0, 115.0} {
		ed, err := PriceElasticity(dc, p)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(ed-(-1.75)) > 1e-12 {
			t.Fatalf("ConstantElasticity Ed at P=%v: got %.12f, want -1.75", p, ed)
		}
	}

	// Chain-rule yield elasticity check: Ey = -Ed * D_mod * y
	ey := YieldElasticity(-1.75, 4.5, 0.07)
	wantEy := 1.75 * 4.5 * 0.07
	if math.Abs(ey-wantEy) > 1e-14 {
		t.Fatalf("Ey = %v, want %v", ey, wantEy)
	}
}

func TestClearingPriceAndSegmentedBook(t *testing.T) {
	spec := &instrument.DemandSpec{
		TargetSupply: 600,
		Tranches: []instrument.DemandTranche{
			{Name: "Institutional", Model: "Logistic", QMax: 500, Steepness: 0.25, MidPrice: 101.0},
			{Name: "Retail", Model: "Linear", Alpha: 1000, Beta: 7.0},
		},
	}
	res, err := Analyze(spec, 100.0, 4.2, 0.072, 0.10)
	if err != nil {
		t.Fatal(err)
	}
	dc, _ := FromSpec(spec)
	qStar := dc.DemandAt(res.ClearingPrice)
	if math.Abs(qStar-600.0) > 1e-8 {
		t.Fatalf("clearing price Q(P*) = %v, want 600", qStar)
	}
	if res.PostShockClearing >= res.ClearingPrice {
		t.Fatalf("supply increase should lower clearing price: before=%v after=%v", res.ClearingPrice, res.PostShockClearing)
	}
}

func TestEdgeCasesZeroDemandAndSaturation(t *testing.T) {
	lin := Linear{Alpha: 100, Beta: 1.0}
	if _, err := PriceElasticity(lin, 120.0); err != ErrZeroDemand {
		t.Fatalf("expected ErrZeroDemand, got %v", err)
	}
	if _, err := ClearingPrice(lin, 500.0, 10.0, 95.0); err == nil {
		t.Fatal("expected ErrSupplyOutOfBounds for oversaturated supply")
	}
}

func TestEmpiricalOrderBookOLSFit(t *testing.T) {
	// Synthetic Q = 1e12 * P^(-5)
	orders := []instrument.OrderPoint{
		{Price: 98.0, Quantity: 1e12 * math.Pow(98.0, -5.0)},
		{Price: 100.0, Quantity: 1e12 * math.Pow(100.0, -5.0)},
		{Price: 102.0, Quantity: 1e12 * math.Pow(102.0, -5.0)},
		{Price: 104.0, Quantity: 1e12 * math.Pow(104.0, -5.0)},
	}
	fitted, diag, err := FitConstantElasticity(orders)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(fitted.Epsilon-5.0) > 1e-10 {
		t.Fatalf("OLS Epsilon = %v, want 5.0", fitted.Epsilon)
	}
	if diag.R2 < 0.999999 || diag.StdErrEpsilon > 1e-10 {
		t.Fatalf("unexpected OLS diagnostics: %+v", diag)
	}
}
