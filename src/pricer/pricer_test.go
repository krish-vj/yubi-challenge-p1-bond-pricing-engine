package pricer

import (
	"math"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

func TestParBondAndZeroCouponParity(t *testing.T) {
	b := &instrument.Bond{
		ID:              "PAR-5Y",
		Type:            instrument.Fixed,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2029, time.January, 15),
		CouponRate:      0.075,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
	}
	flows, err := schedule.Generate(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Settle on coupon payment date 2025-01-15 with y == c == 0.075
	settle := calendar.MustDate(2025, time.January, 15)
	res, err := PriceFromYield(b, flows, settle, 0.075)
	if err != nil {
		t.Fatal(err)
	}
	if res.AccruedInterest != 0 {
		t.Fatalf("expected AI=0 on coupon date, got %v", res.AccruedInterest)
	}
	if math.Abs(res.CleanPrice-1000.0) > 1e-11 {
		t.Fatalf("par bond CleanPrice = %.12f, want 1000", res.CleanPrice)
	}

	// Zero-coupon closed-form check: 5 years, ACT/365F, y=0.06 semi-annual
	zcb := &instrument.Bond{
		ID:              "ZCB-5Y",
		Type:            instrument.ZeroCoupon,
		FaceValue:       100,
		IssueDate:       calendar.MustDate(2025, time.January, 1),
		MaturityDate:    calendar.MustDate(2030, time.January, 1),
		Frequency:       0,
		DayCount:        daycount.ACT365F,
		BusinessDayConv: calendar.Unadjusted,
	}
	zFlows, _ := schedule.Generate(zcb, nil, nil)
	zRes, err := PriceFromYield(zcb, zFlows, calendar.MustDate(2025, time.January, 1), 0.06)
	if err != nil {
		t.Fatal(err)
	}
	tYears := float64(zcb.MaturityDate.DaysSince(zcb.IssueDate)) / 365.0
	want := 100.0 * math.Pow(1.0+0.06/2.0, -2.0*tYears)
	if math.Abs(zRes.CleanPrice-want) > 1e-12 {
		t.Fatalf("ZCB price = %.12f, want %.12f", zRes.CleanPrice, want)
	}
}

func TestExtremeYieldsAndExDividend(t *testing.T) {
	b := &instrument.Bond{
		ID:              "EXDIV-10Y",
		Type:            instrument.Fixed,
		FaceValue:       100,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2034, time.January, 15),
		CouponRate:      0.08,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
		ExDividendDays:  7,
	}
	flows, _ := schedule.Generate(b, nil, nil)

	// Ex-dividend settlement: 3 days before 2025-01-15
	exSettle := calendar.MustDate(2025, time.January, 12)
	exRes, err := PriceFromYield(b, flows, exSettle, 0.07)
	if err != nil {
		t.Fatal(err)
	}
	if !exRes.IsExDividend || exRes.AccruedInterest >= 0 {
		t.Fatalf("expected ex-dividend negative AI, got isEx=%v AI=%v", exRes.IsExDividend, exRes.AccruedInterest)
	}
	if math.Abs(exRes.DirtyPrice-(exRes.CleanPrice+exRes.AccruedInterest)) > 1e-12 {
		t.Fatal("dirty != clean + AI under ex-dividend")
	}

	// Extreme yield round-trips: -5% and +250%
	for _, y := range []float64{-0.05, 0.0001, 0.15, 2.50} {
		settle := calendar.MustDate(2024, time.October, 1)
		pRes, err := PriceFromYield(b, flows, settle, y)
		if err != nil {
			t.Fatalf("PriceFromYield(%v): %v", y, err)
		}
		ySolved, iters, err := SolveYTM(b, flows, settle, pRes.CleanPrice)
		if err != nil {
			t.Fatalf("SolveYTM(%v): %v", y, err)
		}
		if math.Abs(ySolved-y) > 1e-11 {
			t.Fatalf("YTM round-trip(%v): got %.12f (iters=%d)", y, ySolved, iters)
		}
		if iters > 25 {
			t.Fatalf("YTM solver took too many iterations (%d) for y=%v", iters, y)
		}
	}
}

func TestZSpreadRoundTrip(t *testing.T) {
	crv, err := curve.New("TEST", calendar.Date{}, curve.Continuous, curve.LogLinearDiscount,
		[]float64{0.5, 1, 2, 5, 10}, []float64{0.05, 0.055, 0.06, 0.065, 0.068})
	if err != nil {
		t.Fatal(err)
	}
	zTarget := 0.0150 // 150 bps
	b := &instrument.Bond{
		ID:              "ZSPREAD-5Y",
		Type:            instrument.Fixed,
		FaceValue:       100,
		IssueDate:       calendar.MustDate(2025, time.January, 1),
		MaturityDate:    calendar.MustDate(2030, time.January, 1),
		CouponRate:      0.075,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
		Quote:           &instrument.MarketQuote{ZSpread: &zTarget},
	}
	flows, _ := schedule.Generate(b, nil, nil)
	settle := calendar.MustDate(2025, time.March, 15)
	res, err := PriceBond(b, flows, settle, crv)
	if err != nil {
		t.Fatal(err)
	}
	// Re-price from CleanPrice with curve -> must recover zTarget
	b2 := *b
	b2.Quote = &instrument.MarketQuote{CleanPrice: &res.CleanPrice}
	res2, err := PriceBond(&b2, flows, settle, crv)
	if err != nil {
		t.Fatal(err)
	}
	if res2.ZSpread == nil || math.Abs(*res2.ZSpread-zTarget) > 1e-11 {
		t.Fatalf("Z-spread round-trip failed: got %v, want %v", res2.ZSpread, zTarget)
	}
}
