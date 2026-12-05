package integration_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

// TestGoldenVectorTextbookParity verifies exact closed-form bond valuation
// against analytical fixed-income textbook formulas (Tuckman / Fabozzi / QuantLib).
func TestGoldenVectorTextbookParity(t *testing.T) {
	// Golden Vector 1: 3-year semi-annual bond, Face=100, Coupon=6%, Yield=8% on coupon date.
	// Analytical PV = sum_{k=1..6} 3/(1.04)^k + 100/(1.04)^6
	//               = 3 * (1 - 1.04^-6)/0.04 + 100 * 1.04^-6
	//               = 94.75786334517516
	b := &instrument.Bond{
		ID:              "GOLDEN-3Y-SA",
		Type:            instrument.Fixed,
		FaceValue:       100.0,
		IssueDate:       calendar.MustDate(2025, time.January, 15),
		MaturityDate:    calendar.MustDate(2028, time.January, 15),
		CouponRate:      0.06,
		Frequency:       2,
		DayCount:        daycount.Thirty360US,
		BusinessDayConv: calendar.Unadjusted,
	}
	flows, err := schedule.Generate(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pricer.PriceFromYield(b, flows, b.IssueDate, 0.08)
	if err != nil {
		t.Fatal(err)
	}
	wantPrice := 3.0*(1.0-math.Pow(1.04, -6))/0.04 + 100.0*math.Pow(1.04, -6)
	if math.Abs(res.CleanPrice-wantPrice) > 1e-12 {
		t.Fatalf("Golden Vector 1 CleanPrice = %.14f, want %.14f", res.CleanPrice, wantPrice)
	}

	// Verify exact Macaulay Duration for Golden Vector 1:
	// D_mac = (1/P) * [sum_{k=1..6} (k/2)*3*(1.04)^(-k) + 3*100*(1.04)^(-6)]
	num := 0.0
	for k := 1; k <= 6; k++ {
		num += (float64(k) / 2.0) * 3.0 * math.Pow(1.04, -float64(k))
	}
	num += 3.0 * 100.0 * math.Pow(1.04, -6)
	wantMacDur := num / wantPrice
	if math.Abs(res.MacaulayDuration-wantMacDur) > 1e-12 {
		t.Fatalf("Golden Vector 1 MacDur = %.14f, want %.14f", res.MacaulayDuration, wantMacDur)
	}

	// Golden Vector 2: Mid-period settlement with 30/360 US accrued interest (exactly 90 days = 0.25y)
	// Settlement 2025-04-15 -> 30/360 US from 2025-01-15 to 2025-04-15 = 90/360 = 0.25y => AI = 100*0.06*0.25 = 1.50
	settleMid := calendar.MustDate(2025, time.April, 15)
	resMid, err := pricer.PriceFromYield(b, flows, settleMid, 0.08)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(resMid.AccruedInterest-1.50) > 1e-12 {
		t.Fatalf("Golden Vector 2 AI = %.12f, want 1.50", resMid.AccruedInterest)
	}
	// Dirty price at t=0.25y into first period equals P(0) * (1.04)^(0.5)
	wantDirtyMid := wantPrice * math.Pow(1.04, 0.5)
	if math.Abs(resMid.DirtyPrice-wantDirtyMid) > 1e-11 {
		t.Fatalf("Golden Vector 2 Dirty = %.12f, want %.12f", resMid.DirtyPrice, wantDirtyMid)
	}
}

func TestSamplePortfolioEndToEnd(t *testing.T) {
	root := filepath.Join("..", "..")
	hBytes, err := os.ReadFile(filepath.Join(root, "data", "holidays_in_us.json"))
	if err != nil {
		t.Fatal(err)
	}
	reg := calendar.NewRegistry()
	if err := reg.LoadJSON(hBytes); err != nil {
		t.Fatal(err)
	}

	pBytes, err := os.ReadFile(filepath.Join(root, "data", "sample_portfolio.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pf struct {
		ValuationDate calendar.Date         `json:"valuation_date"`
		Curves        map[string]curve.Spec `json:"curves"`
		Bonds         []struct {
			instrument.Bond
			CurveName string `json:"curve_name"`
		} `json:"bonds"`
	}
	if err := json.Unmarshal(pBytes, &pf); err != nil {
		t.Fatal(err)
	}

	curves := map[string]*curve.Curve{}
	for k, spec := range pf.Curves {
		c, err := curve.FromSpec(spec)
		if err != nil {
			t.Fatal(err)
		}
		curves[k] = c
	}

	jobs := make([]engine.Job, len(pf.Bonds))
	for i, pb := range pf.Bonds {
		jobs[i] = engine.Job{
			Index:      i,
			Bond:       pb.Bond,
			Curve:      curves[pb.CurveName],
			Settlement: pf.ValuationDate,
		}
	}

	out := engine.Run(context.Background(), jobs, reg, 4)
	if out.Summary.ErrorCount != 0 || out.Summary.SuccessCount != len(pf.Bonds) {
		t.Fatalf("sample portfolio had errors: %+v", out.Summary)
	}
}
