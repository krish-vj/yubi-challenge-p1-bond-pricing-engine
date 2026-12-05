package adversarial_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

func TestAdversarialEdgeCases(t *testing.T) {
	cases := []struct {
		name   string
		bond   instrument.Bond
		settle calendar.Date
		yield  float64
	}{
		{
			name: "1-day T-bill",
			bond: instrument.Bond{
				ID: "TBILL-1D", Type: instrument.ZeroCoupon, FaceValue: 1000,
				IssueDate: calendar.MustDate(2026, time.May, 1), MaturityDate: calendar.MustDate(2026, time.May, 2),
				Frequency: 0, DayCount: daycount.ACT360, BusinessDayConv: calendar.Unadjusted,
			},
			settle: calendar.MustDate(2026, time.May, 1),
			yield:  0.05,
		},
		{
			name: "100-year ultra-long bond",
			bond: instrument.Bond{
				ID: "CENTURY-100Y", Type: instrument.Fixed, FaceValue: 1000,
				IssueDate: calendar.MustDate(2025, time.January, 15), MaturityDate: calendar.MustDate(2125, time.January, 15),
				CouponRate: 0.045, Frequency: 2, DayCount: daycount.ACTACT_ICMA, BusinessDayConv: calendar.Unadjusted,
			},
			settle: calendar.MustDate(2026, time.March, 10),
			yield:  0.048,
		},
		{
			name: "Feb 29 leap-year maturity EOM",
			bond: instrument.Bond{
				ID: "LEAP-FEB29", Type: instrument.Fixed, FaceValue: 100,
				IssueDate: calendar.MustDate(2024, time.February, 29), MaturityDate: calendar.MustDate(2028, time.February, 29),
				CouponRate: 0.06, Frequency: 2, DayCount: daycount.ACTACT_ISDA, BusinessDayConv: calendar.ModifiedFollowing, EndOfMonth: true,
			},
			settle: calendar.MustDate(2024, time.August, 31),
			yield:  0.055,
		},
		{
			name: "Settlement 1 day before maturity",
			bond: instrument.Bond{
				ID: "NEAR-MAT", Type: instrument.Fixed, FaceValue: 1000,
				IssueDate: calendar.MustDate(2024, time.June, 15), MaturityDate: calendar.MustDate(2026, time.June, 15),
				CouponRate: 0.08, Frequency: 2, DayCount: daycount.ACT365F, BusinessDayConv: calendar.Unadjusted,
			},
			settle: calendar.MustDate(2026, time.June, 14),
			yield:  0.06,
		},
		{
			name: "500% hyperinflationary coupon & deep negative yield -10%",
			bond: instrument.Bond{
				ID: "HYPER-NEG", Type: instrument.Fixed, FaceValue: 100,
				IssueDate: calendar.MustDate(2025, time.January, 1), MaturityDate: calendar.MustDate(2030, time.January, 1),
				CouponRate: 5.00, Frequency: 2, DayCount: daycount.Thirty360US, BusinessDayConv: calendar.Unadjusted,
			},
			settle: calendar.MustDate(2025, time.July, 1),
			yield:  -0.10,
		},
		{
			name: "0% coupon fixed bond",
			bond: instrument.Bond{
				ID: "ZERO-COUPON-FIXED", Type: instrument.Fixed, FaceValue: 1000,
				IssueDate: calendar.MustDate(2025, time.January, 1), MaturityDate: calendar.MustDate(2030, time.January, 1),
				CouponRate: 0.0, Frequency: 2, DayCount: daycount.ACT365F, BusinessDayConv: calendar.Unadjusted,
			},
			settle: calendar.MustDate(2026, time.January, 1),
			yield:  0.07,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			flows, err := schedule.Generate(&tc.bond, nil, nil)
			if err != nil {
				t.Fatalf("schedule: %v", err)
			}
			res, err := pricer.PriceFromYield(&tc.bond, flows, tc.settle, tc.yield)
			if err != nil {
				t.Fatalf("PriceFromYield: %v", err)
			}
			if math.IsNaN(res.CleanPrice) || math.IsInf(res.CleanPrice, 0) ||
				math.IsNaN(res.DirtyPrice) || math.IsInf(res.DirtyPrice, 0) {
				t.Fatalf("non-finite output: %+v", res)
			}
			ySolved, _, err := pricer.SolveYTM(&tc.bond, flows, tc.settle, res.CleanPrice)
			if err != nil {
				t.Fatalf("SolveYTM: %v", err)
			}
			if math.Abs(ySolved-tc.yield) > 1e-10 {
				t.Fatalf("round-trip mismatch: got %.12f, want %.12f", ySolved, tc.yield)
			}
		})
	}
}

func TestInvertedYieldCurveAndMalformedPayloads(t *testing.T) {
	inv, err := curve.New("INVERTED", calendar.Date{}, curve.Continuous, curve.MonotoneCubic,
		[]float64{0.25, 1.0, 5.0, 10.0, 30.0},
		[]float64{0.055, 0.050, 0.040, 0.036, 0.034})
	if err != nil {
		t.Fatal(err)
	}
	if inv.DiscountFactor(10.0) <= 0 || inv.DiscountFactor(10.0) >= 1 {
		t.Fatalf("unexpected DF on inverted curve: %v", inv.DiscountFactor(10.0))
	}

	malformed := [][]byte{
		[]byte(`{}`),
		[]byte(`{"id":"X","face_value":-5}`),
		[]byte(`{"id":"X","face_value":100,"issue_date":"2026-01-01","maturity_date":"2025-01-01"}`),
		[]byte(`{"id":"X","face_value":100,"issue_date":"not-a-date"}`),
	}
	for _, raw := range malformed {
		var b instrument.Bond
		if err := json.Unmarshal(raw, &b); err == nil {
			if err := b.Validate(); err == nil {
				t.Fatalf("expected error for malformed payload %s", string(raw))
			}
		}
	}
}

func FuzzBondPricingAndRoundTrip(f *testing.F) {
	f.Add(1000.0, 0.075, 0.068, 2, 5, 120)
	f.Add(100.0, 0.0, -0.02, 1, 10, 45)
	f.Add(500.0, 0.18, 0.45, 4, 30, 300)

	f.Fuzz(func(t *testing.T, face, coupon, yield float64, freqIdx, years, settleDays int) {
		if math.IsNaN(face) || math.IsInf(face, 0) || face <= 1 || face > 1e8 {
			return
		}
		if math.IsNaN(coupon) || math.IsInf(coupon, 0) || coupon < 0 || coupon > 2.0 {
			return
		}
		if math.IsNaN(yield) || math.IsInf(yield, 0) || yield < -0.08 || yield > 2.0 {
			return
		}
		freqs := []int{1, 2, 4, 12}
		freq := freqs[((freqIdx%4)+4)%4]
		if years < 1 {
			years = 1
		}
		if years > 50 {
			years = 50
		}

		issue := calendar.MustDate(2024, time.January, 15)
		mat := issue.AddMonths(12*years, false)
		totalDays := mat.DaysSince(issue)
		if totalDays <= 2 {
			return
		}
		offset := ((settleDays % (totalDays - 1)) + (totalDays - 1)) % (totalDays - 1)
		settle := issue.AddDays(offset)

		b := &instrument.Bond{
			ID: "FUZZ", Type: instrument.Fixed, FaceValue: face,
			IssueDate: issue, MaturityDate: mat,
			CouponRate: coupon, Frequency: freq,
			DayCount: daycount.ACTACT_ICMA, BusinessDayConv: calendar.Unadjusted,
		}
		flows, err := schedule.Generate(b, nil, nil)
		if err != nil {
			t.Fatalf("schedule failed: %v", err)
		}
		res, err := pricer.PriceFromYield(b, flows, settle, yield)
		if err != nil {
			t.Fatalf("PriceFromYield failed: %v", err)
		}
		if math.IsNaN(res.CleanPrice) || math.IsInf(res.CleanPrice, 0) {
			t.Fatalf("non-finite CleanPrice")
		}
		ySolved, _, err := pricer.SolveYTM(b, flows, settle, res.CleanPrice)
		if err != nil {
			t.Fatalf("SolveYTM failed: %v", err)
		}
		if math.Abs(ySolved-yield) > 1e-8 {
			t.Fatalf("round-trip drift: y=%v solved=%v", yield, ySolved)
		}
	})
}

func FuzzPortfolioJSONUnmarshal(f *testing.F) {
	f.Add([]byte(`{"id":"B1","face_value":100,"issue_date":"2025-01-01","maturity_date":"2030-01-01","coupon_rate":0.05,"frequency":2}`))
	f.Add([]byte(`{"id":"","face_value":-1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var b instrument.Bond
		if err := json.Unmarshal(data, &b); err == nil {
			_ = b.Validate()
		}
	})
}
