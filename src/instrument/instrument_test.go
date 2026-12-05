package instrument

import (
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
)

func validFixedBond() Bond {
	return Bond{
		ID:              "BOND-001",
		Type:            Fixed,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2029, time.January, 15),
		CouponRate:      0.075,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.ModifiedFollowing,
	}
}

func TestBondValidation(t *testing.T) {
	b0 := validFixedBond()
	if err := b0.Validate(); err != nil {
		t.Fatalf("expected valid bond, got %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Bond)
	}{
		{"missing id", func(b *Bond) { b.ID = "" }},
		{"zero face value", func(b *Bond) { b.FaceValue = 0 }},
		{"negative face value", func(b *Bond) { b.FaceValue = -100 }},
		{"inverted dates", func(b *Bond) { b.MaturityDate = b.IssueDate }},
		{"invalid frequency", func(b *Bond) { b.Frequency = 3 }},
		{"negative coupon", func(b *Bond) { b.CouponRate = -0.01 }},
		{"negative settlement lag", func(b *Bond) { b.SettlementLag = -1 }},
		{"negative ex-dividend", func(b *Bond) { b.ExDividendDays = -2 }},
		{"first coupon <= dated", func(b *Bond) { b.FirstCouponDate = b.IssueDate }},
		{"amortization > 100%", func(b *Bond) {
			b.Type = Amortizing
			b.Amortizations = []AmortizationEntry{
				{Date: calendar.MustDate(2026, time.January, 15), PrincipalPct: 0.6},
				{Date: calendar.MustDate(2028, time.January, 15), PrincipalPct: 0.5},
			}
		}},
		{"stepup unsorted", func(b *Bond) {
			b.Type = StepUp
			b.StepUps = []StepUpEntry{
				{EffectiveDate: calendar.MustDate(2027, time.January, 15), Rate: 0.08},
				{EffectiveDate: calendar.MustDate(2026, time.January, 15), Rate: 0.07},
			}
		}},
		{"frn missing spec", func(b *Bond) { b.Type = FRN; b.FRN = nil }},
		{"frn cap < floor", func(b *Bond) {
			fl, cp := 0.08, 0.05
			b.Type = FRN
			b.FRN = &FRNSpec{IndexName: "SOFR", SpreadBps: 150, FloorRate: &fl, CapRate: &cp}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := validFixedBond()
			tc.mutate(&b)
			if err := b.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
