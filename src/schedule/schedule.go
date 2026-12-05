// Package schedule generates deterministic fixed-income cash-flow schedules
// with front/back stub isolation, step-up coupons, FRN caps/floors, and amortizing principal.
package schedule

import (
	"errors"
	"math"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
)

var (
	ErrNilBond          = errors.New("schedule: nil bond")
	ErrEmptySchedule    = errors.New("schedule: generated zero cash flows")
	ErrPrincipalMismatch = errors.New("schedule: amortizing principal sum mismatch")
)

// RateProvider supplies forward index rates for FRN coupon resets.
type RateProvider interface {
	ForwardRate(t1, t2 float64) (float64, error)
}

// CashFlow represents a single scheduled coupon and/or principal cash flow.
type CashFlow struct {
	PeriodIndex     int
	AccrualStart    calendar.Date
	AccrualEnd      calendar.Date
	PaymentDate     calendar.Date
	RefStart        calendar.Date
	RefEnd          calendar.Date
	CouponRate      float64
	Notional        float64
	YearFraction    float64
	CouponAmount    float64
	PrincipalAmount float64
	TotalAmount     float64
	IsStub          bool
}

type periodBoundary struct {
	start    calendar.Date
	end      calendar.Date
	refStart calendar.Date
	refEnd   calendar.Date
	isStub   bool
}

// Generate constructs the cash-flow schedule for b.
func Generate(b *instrument.Bond, cal *calendar.Calendar, indexCurve RateProvider) ([]CashFlow, error) {
	return GenerateInto(b, cal, indexCurve, nil)
}

// GenerateInto appends the cash-flow schedule into dst[:0] to enable zero-allocation buffer reuse.
func GenerateInto(b *instrument.Bond, cal *calendar.Calendar, indexCurve RateProvider, dst []CashFlow) ([]CashFlow, error) {
	if b == nil {
		return nil, ErrNilBond
	}
	if err := b.Validate(); err != nil {
		return nil, err
	}
	if cal == nil {
		cal = calendar.WeekendOnlyCalendar()
	}

	out := dst[:0]
	dated := b.EffectiveDatedDate()

	if b.Type == instrument.ZeroCoupon {
		payDate := cal.Adjust(b.MaturityDate, b.BusinessDayConv)
		dcf, err := daycount.YearFraction(b.DayCount, dated, b.MaturityDate, dated, b.MaturityDate, 1)
		if err != nil {
			return nil, err
		}
		out = append(out, CashFlow{
			PeriodIndex:     0,
			AccrualStart:    dated,
			AccrualEnd:      b.MaturityDate,
			PaymentDate:     payDate,
			RefStart:        dated,
			RefEnd:          b.MaturityDate,
			CouponRate:      0,
			Notional:        b.FaceValue,
			YearFraction:    dcf,
			CouponAmount:    0,
			PrincipalAmount: b.FaceValue,
			TotalAmount:     b.FaceValue,
			IsStub:          false,
		})
		return out, nil
	}

	stepMonths := 12 / b.Frequency
	var pBuf [64]periodBoundary
	periods := buildPeriodsInto(b, dated, stepMonths, pBuf[:0])
	if len(periods) == 0 {
		return nil, ErrEmptySchedule
	}

	remainingPrincipal := b.FaceValue
	amortIdx := 0

	for i, p := range periods {
		dcf, err := daycount.YearFraction(b.DayCount, p.start, p.end, p.refStart, p.refEnd, b.Frequency)
		if err != nil {
			return nil, err
		}

		rate := resolveCouponRate(b, dated, p.start, p.end, indexCurve)
		notional := remainingPrincipal
		couponAmt := notional * rate * dcf

		principalAmt := 0.0
		for amortIdx < len(b.Amortizations) {
			a := b.Amortizations[amortIdx]
			if !a.Date.After(p.end) && a.Date.After(p.start) {
				repay := a.PrincipalPct * b.FaceValue
				if repay > remainingPrincipal {
					repay = remainingPrincipal
				}
				principalAmt += repay
				remainingPrincipal -= repay
				amortIdx++
			} else if !a.Date.After(p.start) {
				amortIdx++
			} else {
				break
			}
		}

		// Final period redeems all remaining principal so balance decays to exact 0.
		if i == len(periods)-1 && remainingPrincipal > 0 {
			principalAmt += remainingPrincipal
			remainingPrincipal = 0
		}

		payDate := cal.Adjust(p.end, b.BusinessDayConv)
		out = append(out, CashFlow{
			PeriodIndex:     i,
			AccrualStart:    p.start,
			AccrualEnd:      p.end,
			PaymentDate:     payDate,
			RefStart:        p.refStart,
			RefEnd:          p.refEnd,
			CouponRate:      rate,
			Notional:        notional,
			YearFraction:    dcf,
			CouponAmount:    couponAmt,
			PrincipalAmount: principalAmt,
			TotalAmount:     couponAmt + principalAmt,
			IsStub:          p.isStub,
		})
	}

	return out, nil
}

func resolveCouponRate(b *instrument.Bond, dated, pStart, pEnd calendar.Date, indexCurve RateProvider) float64 {
	switch b.Type {
	case instrument.StepUp:
		rate := b.CouponRate
		for _, s := range b.StepUps {
			if !s.EffectiveDate.After(pStart) {
				rate = s.Rate
			} else {
				break
			}
		}
		return rate
	case instrument.FRN:
		idxRate := b.FRN.CurrentIndexRate
		if indexCurve != nil {
			t1 := float64(pStart.DaysSince(dated)) / 365.0
			t2 := float64(pEnd.DaysSince(dated)) / 365.0
			if t2 > t1 && t1 >= 0 {
				if fwd, err := indexCurve.ForwardRate(t1, t2); err == nil && !math.IsNaN(fwd) && !math.IsInf(fwd, 0) {
					idxRate = fwd
				}
			}
		}
		rate := idxRate + b.FRN.SpreadBps/10000.0
		if b.FRN.FloorRate != nil && rate < *b.FRN.FloorRate {
			rate = *b.FRN.FloorRate
		}
		if b.FRN.CapRate != nil && rate > *b.FRN.CapRate {
			rate = *b.FRN.CapRate
		}
		return rate
	default:
		return b.CouponRate
	}
}

func buildPeriodsInto(b *instrument.Bond, dated calendar.Date, stepMonths int, dst []periodBoundary) []periodBoundary {
	eom := b.EndOfMonth

	// Explicit FirstCouponDate or LastRegularCouponDate takes precedence.
	if !b.FirstCouponDate.IsZero() || !b.LastRegularCouponDate.IsZero() {
		return buildExplicitStubPeriods(b, dated, stepMonths, eom)
	}

	if b.StubType == instrument.StubShortBack || b.StubType == instrument.StubLongBack {
		return buildForwardPeriods(dated, b.MaturityDate, stepMonths, eom, b.StubType == instrument.StubLongBack)
	}

	return buildBackwardPeriodsInto(dated, b.MaturityDate, stepMonths, eom, b.StubType == instrument.StubLongFront, dst)
}

func buildBackwardPeriodsInto(dated, maturity calendar.Date, stepMonths int, eom, longFront bool, dst []periodBoundary) []periodBoundary {
	var revBuf [64]calendar.Date
	rev := revBuf[:0]
	cur := maturity
	rev = append(rev, cur)
	for {
		prev := cur.AddMonths(-stepMonths, eom)
		if !prev.After(dated) {
			break
		}
		rev = append(rev, prev)
		cur = prev
	}

	// If cur > dated and adding -stepMonths landed strictly before dated, we have a front stub.
	hasFrontStub := !cur.AddMonths(-stepMonths, eom).Equal(dated)
	if !cur.Equal(dated) {
		rev = append(rev, dated)
	} else {
		hasFrontStub = false
	}

	// Reverse into chronological dates using stack buffer when <= 64 dates.
	n := len(rev)
	var datesBuf [64]calendar.Date
	var dates []calendar.Date
	if n <= len(datesBuf) {
		dates = datesBuf[:n]
	} else {
		dates = make([]calendar.Date, n)
	}
	for i := 0; i < n; i++ {
		dates[i] = rev[n-1-i]
	}

	// Merge first two periods into a long front stub if requested and at least 3 dates exist.
	if longFront && hasFrontStub && len(dates) >= 3 {
		copy(dates[1:], dates[2:])
		dates = dates[:len(dates)-1]
	}

	periods := dst[:0]
	for i := 0; i < len(dates)-1; i++ {
		s, e := dates[i], dates[i+1]
		rs, re := s, e
		stub := i == 0 && hasFrontStub
		if stub {
			re = e
			rs = e.AddMonths(-stepMonths, eom)
		}
		periods = append(periods, periodBoundary{
			start:    s,
			end:      e,
			refStart: rs,
			refEnd:   re,
			isStub:   stub,
		})
	}
	return periods
}

func buildForwardPeriods(dated, maturity calendar.Date, stepMonths int, eom, longBack bool) []periodBoundary {
	var dates []calendar.Date
	cur := dated
	dates = append(dates, cur)
	hasBackStub := false
	for {
		next := cur.AddMonths(stepMonths, eom)
		if !next.Before(maturity) {
			if !next.Equal(maturity) {
				hasBackStub = true
			}
			dates = append(dates, maturity)
			break
		}
		dates = append(dates, next)
		cur = next
	}

	if longBack && hasBackStub && len(dates) >= 3 {
		// Merge penultimate and final stub into a long back stub.
		dates = append(dates[:len(dates)-2], dates[len(dates)-1])
	}

	periods := make([]periodBoundary, 0, len(dates)-1)
	for i := 0; i < len(dates)-1; i++ {
		s, e := dates[i], dates[i+1]
		rs, re := s, e
		stub := i == len(dates)-2 && hasBackStub
		if stub {
			rs = s
			re = s.AddMonths(stepMonths, eom)
		}
		periods = append(periods, periodBoundary{
			start:    s,
			end:      e,
			refStart: rs,
			refEnd:   re,
			isStub:   stub,
		})
	}
	return periods
}

func buildExplicitStubPeriods(b *instrument.Bond, dated calendar.Date, stepMonths int, eom bool) []periodBoundary {
	startReg := dated
	if !b.FirstCouponDate.IsZero() {
		startReg = b.FirstCouponDate
	}
	endReg := b.MaturityDate
	if !b.LastRegularCouponDate.IsZero() {
		endReg = b.LastRegularCouponDate
	}

	var periods []periodBoundary
	if startReg.After(dated) {
		expectedRegStart := startReg.AddMonths(-stepMonths, eom)
		periods = append(periods, periodBoundary{
			start:    dated,
			end:      startReg,
			refStart: expectedRegStart,
			refEnd:   startReg,
			isStub:   !expectedRegStart.Equal(dated),
		})
	}

	if endReg.After(startReg) {
		reg := buildBackwardPeriodsInto(startReg, endReg, stepMonths, eom, false, nil)
		periods = append(periods, reg...)
	}

	if b.MaturityDate.After(endReg) {
		expectedRegEnd := endReg.AddMonths(stepMonths, eom)
		periods = append(periods, periodBoundary{
			start:    endReg,
			end:      b.MaturityDate,
			refStart: endReg,
			refEnd:   expectedRegEnd,
			isStub:   !expectedRegEnd.Equal(b.MaturityDate),
		})
	}
	return periods
}
