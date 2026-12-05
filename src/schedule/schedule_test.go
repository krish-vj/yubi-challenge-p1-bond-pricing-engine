package schedule

import (
	"math"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
)

func TestRegularSemiAnnualAndQuarterly(t *testing.T) {
	b := &instrument.Bond{
		ID:              "REG-2Y-SA",
		Type:            instrument.Fixed,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2026, time.January, 15),
		CouponRate:      0.06,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
	}
	flows, err := Generate(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(flows) != 4 {
		t.Fatalf("expected 4 semi-annual flows, got %d", len(flows))
	}
	for i, cf := range flows {
		if cf.IsStub {
			t.Fatalf("period %d unexpectedly marked stub", i)
		}
		if math.Abs(cf.CouponAmount-30.0) > 1e-10 {
			t.Fatalf("period %d coupon = %v, want 30", i, cf.CouponAmount)
		}
	}
	if flows[3].PrincipalAmount != 1000 {
		t.Fatalf("final principal = %v, want 1000", flows[3].PrincipalAmount)
	}
}

func TestFrontAndBackStubs(t *testing.T) {
	// Dated 2024-03-15, Maturity 2025-06-15, semi-annual => regular dates 2024-06-15, 2024-12-15, 2025-06-15
	// Short front stub: [2024-03-15, 2024-06-15)
	b := &instrument.Bond{
		ID:              "STUB-FRONT",
		Type:            instrument.Fixed,
		FaceValue:       100,
		IssueDate:       calendar.MustDate(2024, time.March, 15),
		MaturityDate:    calendar.MustDate(2025, time.June, 15),
		CouponRate:      0.08,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
		StubType:        instrument.StubShortFront,
	}
	flows, err := Generate(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(flows) != 3 || !flows[0].IsStub || flows[1].IsStub || flows[2].IsStub {
		t.Fatalf("unexpected short front stub layout: %+v", flows)
	}

	// Long front stub merges [2024-03-15, 2024-06-15) + [2024-06-15, 2024-12-15) -> [2024-03-15, 2024-12-15)
	b.StubType = instrument.StubLongFront
	longFlows, err := Generate(b, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(longFlows) != 2 || !longFlows[0].IsStub || !longFlows[0].AccrualEnd.Equal(calendar.MustDate(2024, time.December, 15)) {
		t.Fatalf("unexpected long front stub layout: %+v", longFlows)
	}

	// Short back stub: Dated 2024-01-15, Maturity 2025-04-15
	bBack := &instrument.Bond{
		ID:              "STUB-BACK",
		Type:            instrument.Fixed,
		FaceValue:       100,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2025, time.April, 15),
		CouponRate:      0.08,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
		StubType:        instrument.StubShortBack,
	}
	backFlows, err := Generate(bBack, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(backFlows) != 3 || !backFlows[2].IsStub || backFlows[0].IsStub {
		t.Fatalf("unexpected short back stub layout: %+v", backFlows)
	}
}

func TestStepUpAndAmortizingAndZeroCoupon(t *testing.T) {
	stepBond := &instrument.Bond{
		ID:              "STEP-1",
		Type:            instrument.StepUp,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 1),
		MaturityDate:    calendar.MustDate(2026, time.January, 1),
		CouponRate:      0.05,
		Frequency:       1,
		DayCount:        daycount.Thirty360US,
		BusinessDayConv: calendar.Unadjusted,
		StepUps: []instrument.StepUpEntry{
			{EffectiveDate: calendar.MustDate(2025, time.January, 1), Rate: 0.08},
		},
	}
	stepFlows, err := Generate(stepBond, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(stepFlows) != 2 || stepFlows[0].CouponRate != 0.05 || stepFlows[1].CouponRate != 0.08 {
		t.Fatalf("step-up rates mismatch: %+v", stepFlows)
	}

	amortBond := &instrument.Bond{
		ID:              "AMORT-1",
		Type:            instrument.Amortizing,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 1),
		MaturityDate:    calendar.MustDate(2026, time.January, 1),
		CouponRate:      0.06,
		Frequency:       1,
		DayCount:        daycount.Thirty360US,
		BusinessDayConv: calendar.Unadjusted,
		Amortizations: []instrument.AmortizationEntry{
			{Date: calendar.MustDate(2025, time.January, 1), PrincipalPct: 0.40},
		},
	}
	amortFlows, err := Generate(amortBond, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if amortFlows[0].PrincipalAmount != 400 || amortFlows[1].PrincipalAmount != 600 {
		t.Fatalf("amortizing principal mismatch: p0=%v p1=%v", amortFlows[0].PrincipalAmount, amortFlows[1].PrincipalAmount)
	}
	if amortFlows[1].Notional != 600 || math.Abs(amortFlows[1].CouponAmount-36.0) > 1e-10 {
		t.Fatalf("amortizing period 2 notional/coupon mismatch: %+v", amortFlows[1])
	}

	zcb := &instrument.Bond{
		ID:              "ZCB-1",
		Type:            instrument.ZeroCoupon,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 1),
		MaturityDate:    calendar.MustDate(2029, time.January, 1),
		Frequency:       0,
		DayCount:        daycount.ACT365F,
		BusinessDayConv: calendar.Unadjusted,
	}
	zcbFlows, err := Generate(zcb, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(zcbFlows) != 1 || zcbFlows[0].TotalAmount != 1000 || zcbFlows[0].CouponAmount != 0 {
		t.Fatalf("zero-coupon mismatch: %+v", zcbFlows)
	}
}
