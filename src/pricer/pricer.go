// Package pricer computes clean/dirty bond prices, accrued interest (including ex-dividend
// negative accrual), Macaulay/Modified duration, DV01, convexity, and solves YTM and Z-spread
// using a safeguarded hybrid Newton-Raphson + Brent's bracketed solver.
package pricer

import (
	"errors"
	"fmt"
	"math"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/precision"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

var (
	ErrMaturedBond         = errors.New("pricer: settlement date is on or after maturity")
	ErrSolverDidNotConverge = errors.New("pricer: hybrid solver failed to converge")
	ErrUnbracketedTarget   = errors.New("pricer: target price cannot be bracketed within valid yield domain")
	ErrInvalidQuote        = errors.New("pricer: bond has no valid market quote or curve")
	ErrInvalidTargetPrice  = errors.New("pricer: target price must be finite and > 0")
)

const (
	solverTol     = 1e-12
	maxSolverIter = 100
)

// PriceResult holds complete valuation, accrual, and risk sensitivities for a bond.
type PriceResult struct {
	BondID           string        `json:"bond_id"`
	SettlementDate   calendar.Date `json:"settlement_date"`
	CleanPrice       float64       `json:"clean_price"`
	DirtyPrice       float64       `json:"dirty_price"`
	PricePer100      float64       `json:"price_per_100"`
	AccruedInterest  float64       `json:"accrued_interest"`
	IsExDividend     bool          `json:"is_ex_dividend"`
	YTM              float64       `json:"ytm"`
	ZSpread          *float64      `json:"z_spread,omitempty"`
	MacaulayDuration float64       `json:"macaulay_duration"`
	ModifiedDuration float64       `json:"modified_duration"`
	DV01             float64       `json:"dv01"`
	Convexity        float64       `json:"convexity"`
	SolverIterations int           `json:"solver_iterations"`
	NextCouponDate   calendar.Date `json:"next_coupon_date,omitempty"`
	DaysAccrued      int           `json:"days_accrued"`
}

type pvTerm struct {
	amount float64
	t      float64
	tCurve float64
}

// PriceBond evaluates a bond given its schedule, settlement date, and optional discount curve.
// Resolution priority:
//  1. If b.Quote.Yield != nil -> price from yield (+ solve ZSpread if curve != nil).
//  2. If b.Quote.CleanPrice != nil -> solve YTM from clean price (+ solve ZSpread if curve != nil).
//  3. If curve != nil (with optional b.Quote.ZSpread) -> price from curve (+ solve YTM from dirty price).
func PriceBond(b *instrument.Bond, flows []schedule.CashFlow, settlement calendar.Date, crv *curve.Curve) (*PriceResult, error) {
	if b == nil {
		return nil, schedule.ErrNilBond
	}
	if !settlement.Before(b.MaturityDate) {
		return nil, ErrMaturedBond
	}

	freq := b.Frequency
	if freq == 0 {
		freq = 2 // Bond-equivalent semi-annual convention for zero-coupon bonds
	}

	var stackBuf [64]pvTerm
	terms := stackBuf[:0]
	var ai float64
	var isExDiv bool
	var daysAccrued int
	var nextCoupon calendar.Date

	terms, ai, isExDiv, daysAccrued, nextCoupon, err := prepareTerms(b, flows, settlement, freq, terms)
	if err != nil {
		return nil, err
	}
	if len(terms) == 0 {
		return nil, ErrMaturedBond
	}

	res := &PriceResult{
		BondID:          b.ID,
		SettlementDate:  settlement,
		AccruedInterest: ai,
		IsExDividend:    isExDiv,
		NextCouponDate:  nextCoupon,
		DaysAccrued:     daysAccrued,
	}

	switch {
	case b.Quote != nil && b.Quote.Yield != nil:
		y := *b.Quote.Yield
		p, _, macDur, conv := evalYieldTerms(terms, y, freq)
		modDur := macDur / (1.0 + y/float64(freq))
		res.YTM = y
		res.DirtyPrice = p
		res.CleanPrice = p - ai
		res.PricePer100 = (res.CleanPrice / b.FaceValue) * 100.0
		res.MacaulayDuration = macDur
		res.ModifiedDuration = modDur
		res.DV01 = modDur * p * 1e-4
		res.Convexity = conv
		if crv != nil {
			z, iters, err := solveZSpreadTerms(terms, crv, p)
			if err == nil {
				res.ZSpread = &z
				res.SolverIterations = iters
			}
		}
		return res, nil

	case b.Quote != nil && b.Quote.CleanPrice != nil:
		cleanTarget := *b.Quote.CleanPrice
		dirtyTarget := cleanTarget + ai
		if math.IsNaN(dirtyTarget) || math.IsInf(dirtyTarget, 0) || dirtyTarget <= 0 {
			return nil, ErrInvalidTargetPrice
		}
		y, iters, err := solveYTMTerms(terms, freq, dirtyTarget)
		if err != nil {
			return nil, err
		}
		p, _, macDur, conv := evalYieldTerms(terms, y, freq)
		modDur := macDur / (1.0 + y/float64(freq))
		res.YTM = y
		res.DirtyPrice = p
		res.CleanPrice = p - ai
		res.PricePer100 = (res.CleanPrice / b.FaceValue) * 100.0
		res.MacaulayDuration = macDur
		res.ModifiedDuration = modDur
		res.DV01 = modDur * p * 1e-4
		res.Convexity = conv
		res.SolverIterations = iters
		if crv != nil {
			z, _, err := solveZSpreadTerms(terms, crv, p)
			if err == nil {
				res.ZSpread = &z
			}
		}
		return res, nil

	case crv != nil:
		z := 0.0
		if b.Quote != nil && b.Quote.ZSpread != nil {
			z = *b.Quote.ZSpread
		}
		p, _ := evalCurveTerms(terms, crv, z)
		y, iters, err := solveYTMTerms(terms, freq, p)
		if err != nil {
			return nil, err
		}
		_, _, macDur, conv := evalYieldTerms(terms, y, freq)
		modDur := macDur / (1.0 + y/float64(freq))
		res.YTM = y
		res.ZSpread = &z
		res.DirtyPrice = p
		res.CleanPrice = p - ai
		res.PricePer100 = (res.CleanPrice / b.FaceValue) * 100.0
		res.MacaulayDuration = macDur
		res.ModifiedDuration = modDur
		res.DV01 = modDur * p * 1e-4
		res.Convexity = conv
		res.SolverIterations = iters
		return res, nil

	default:
		return nil, ErrInvalidQuote
	}
}

// PriceFromYield computes dirty price, clean price, and Greeks for a given yield y.
func PriceFromYield(b *instrument.Bond, flows []schedule.CashFlow, settlement calendar.Date, y float64) (*PriceResult, error) {
	clone := *b
	clone.Quote = &instrument.MarketQuote{Yield: &y}
	return PriceBond(&clone, flows, settlement, nil)
}

// SolveYTM solves the yield to maturity given a target clean price.
func SolveYTM(b *instrument.Bond, flows []schedule.CashFlow, settlement calendar.Date, cleanPrice float64) (float64, int, error) {
	if b == nil {
		return 0, 0, schedule.ErrNilBond
	}
	if !settlement.Before(b.MaturityDate) {
		return 0, 0, ErrMaturedBond
	}
	freq := b.Frequency
	if freq == 0 {
		freq = 2
	}
	var stackBuf [64]pvTerm
	terms, ai, _, _, _, err := prepareTerms(b, flows, settlement, freq, stackBuf[:0])
	if err != nil {
		return 0, 0, err
	}
	return solveYTMTerms(terms, freq, cleanPrice+ai)
}

func prepareTerms(b *instrument.Bond, flows []schedule.CashFlow, settlement calendar.Date, freq int, dst []pvTerm) ([]pvTerm, float64, bool, int, calendar.Date, error) {
	// Find first period whose AccrualEnd is strictly after settlement.
	firstIdx := -1
	for i := range flows {
		if settlement.Before(flows[i].AccrualEnd) {
			firstIdx = i
			break
		}
	}
	if firstIdx == -1 {
		return nil, 0, false, 0, calendar.Date{}, ErrMaturedBond
	}

	active := flows[firstIdx]
	nextCoupon := active.PaymentDate
	ai := 0.0
	isExDiv := false
	daysAccrued := 0

	if b.Type != instrument.ZeroCoupon && settlement.After(active.AccrualStart) {
		if b.ExDividendDays > 0 {
			exDivDate := active.PaymentDate.AddDays(-b.ExDividendDays)
			if !settlement.Before(exDivDate) {
				isExDiv = true
			}
		}
		if isExDiv {
			remDCF, err := daycount.YearFraction(b.DayCount, settlement, active.AccrualEnd, active.RefStart, active.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			ai = -active.Notional * active.CouponRate * remDCF
			daysAccrued = -active.AccrualEnd.DaysSince(settlement)
		} else {
			accDCF, err := daycount.YearFraction(b.DayCount, active.AccrualStart, settlement, active.RefStart, active.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			ai = active.Notional * active.CouponRate * accDCF
			daysAccrued = settlement.DaysSince(active.AccrualStart)
		}
	}

	// Build PV terms with street-convention period timing and exact curve year-fractions.
	periodCum := 0.0
	terms := dst[:0]
	for i := firstIdx; i < len(flows); i++ {
		cf := flows[i]
		var stepPeriods float64
		if b.Type == instrument.ZeroCoupon {
			tZ, err := daycount.YearFraction(b.DayCount, settlement, cf.AccrualEnd, cf.RefStart, cf.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			stepPeriods = tZ * float64(freq)
		} else if i == firstIdx && settlement.After(cf.AccrualStart) {
			fullDCF, err := daycount.YearFraction(b.DayCount, cf.AccrualStart, cf.AccrualEnd, cf.RefStart, cf.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			remDCF, err := daycount.YearFraction(b.DayCount, settlement, cf.AccrualEnd, cf.RefStart, cf.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			if fullDCF > 0 {
				if cf.IsStub {
					stepPeriods = (remDCF / fullDCF) * (float64(freq) * fullDCF)
				} else {
					stepPeriods = remDCF / fullDCF
				}
			}
		} else if cf.IsStub {
			dcf, err := daycount.YearFraction(b.DayCount, cf.AccrualStart, cf.AccrualEnd, cf.RefStart, cf.RefEnd, freq)
			if err != nil {
				return nil, 0, false, 0, calendar.Date{}, err
			}
			stepPeriods = float64(freq) * dcf
		} else {
			stepPeriods = 1.0
		}
		periodCum += stepPeriods
		tYield := periodCum / float64(freq)

		tCurve := tYield
		if !settlement.After(cf.PaymentDate) {
			if dc, err := daycount.YearFraction(b.DayCount, settlement, cf.PaymentDate, cf.RefStart, cf.RefEnd, freq); err == nil {
				tCurve = dc
			}
		}

		amt := cf.TotalAmount
		if i == firstIdx && isExDiv {
			amt = cf.PrincipalAmount
		}
		if amt != 0 {
			terms = append(terms, pvTerm{
				amount: amt,
				t:      tYield,
				tCurve: tCurve,
			})
		}
	}

	return terms, ai, isExDiv, daysAccrued, nextCoupon, nil
}

func evalYieldTerms(terms []pvTerm, y float64, freq int) (price, dPrice, macDur, convexity float64) {
	m := float64(freq)
	base := 1.0 + y/m
	if base <= 0 {
		return math.NaN(), math.NaN(), 0, 0
	}
	invBase := 1.0 / base
	invBase2 := invBase * invBase

	var pvSum, dSum, macSum, convSum precision.KahanSum
	for _, term := range terms {
		df := math.Pow(base, -m*term.t)
		pv := term.amount * df
		pvSum.Add(pv)
		dSum.Add(-term.t * pv * invBase)
		macSum.Add(term.t * pv)
		convSum.Add(term.t * (term.t + 1.0/m) * pv * invBase2)
	}
	price = pvSum.Sum()
	dPrice = dSum.Sum()
	if price != 0 {
		macDur = macSum.Sum() / price
		convexity = convSum.Sum() / price
	}
	return price, dPrice, macDur, convexity
}

func evalCurveTerms(terms []pvTerm, crv *curve.Curve, z float64) (price, dPrice float64) {
	var pvSum, dSum precision.KahanSum
	for _, term := range terms {
		df := crv.DiscountFactor(term.tCurve) * math.Exp(-z*term.tCurve)
		pv := term.amount * df
		pvSum.Add(pv)
		dSum.Add(-term.tCurve * pv)
	}
	return pvSum.Sum(), dSum.Sum()
}

func solveYTMTerms(terms []pvTerm, freq int, targetDirty float64) (float64, int, error) {
	if targetDirty <= 0 || math.IsNaN(targetDirty) || math.IsInf(targetDirty, 0) {
		return 0, 0, ErrInvalidTargetPrice
	}
	yMin := -float64(freq) + 1e-4

	evalFn := func(y float64) (float64, float64) {
		p, dp, _, _ := evalYieldTerms(terms, y, freq)
		return p - targetDirty, dp
	}

	lo := -0.15
	if lo <= yMin {
		lo = yMin * 0.5
	}
	hi := 0.50

	flo, _ := evalFn(lo)
	for step := 0; step < 30 && flo < 0; step++ {
		lo = 0.5*(lo+yMin)
		if lo <= yMin+1e-6 {
			lo = yMin + 1e-6
			flo, _ = evalFn(lo)
			break
		}
		flo, _ = evalFn(lo)
	}

	fhi, _ := evalFn(hi)
	for step := 0; step < 20 && fhi > 0; step++ {
		hi *= 2.0
		if hi > 50.0 {
			hi = 50.0
			fhi, _ = evalFn(hi)
			break
		}
		fhi, _ = evalFn(hi)
	}

	if math.IsNaN(flo) || math.IsNaN(fhi) || flo*fhi > 0 {
		return 0, 0, fmt.Errorf("%w: f(%.4f)=%.4f, f(%.4f)=%.4f", ErrUnbracketedTarget, lo, flo, hi, fhi)
	}

	return hybridNewtonBrent(lo, hi, flo, fhi, solverTol*targetDirty, evalFn)
}

func solveZSpreadTerms(terms []pvTerm, crv *curve.Curve, targetDirty float64) (float64, int, error) {
	evalFn := func(z float64) (float64, float64) {
		p, dp := evalCurveTerms(terms, crv, z)
		return p - targetDirty, dp
	}
	lo, hi := -0.20, 0.50
	flo, _ := evalFn(lo)
	for step := 0; step < 15 && flo < 0; step++ {
		lo *= 2.0
		flo, _ = evalFn(lo)
	}
	fhi, _ := evalFn(hi)
	for step := 0; step < 15 && fhi > 0; step++ {
		hi *= 2.0
		fhi, _ = evalFn(hi)
	}
	if flo*fhi > 0 {
		return 0, 0, ErrUnbracketedTarget
	}
	return hybridNewtonBrent(lo, hi, flo, fhi, solverTol*targetDirty, evalFn)
}

// hybridNewtonBrent combines fast quadratic Newton-Raphson steps with a safeguarded
// Brent/bisection bracket [a, b] so convergence is guaranteed even when derivatives flatten.
func hybridNewtonBrent(a, b, fa, fb, absTol float64, fn func(x float64) (f, df float64)) (float64, int, error) {
	if math.Abs(fa) <= absTol {
		return a, 0, nil
	}
	if math.Abs(fb) <= absTol {
		return b, 0, nil
	}

	// Maintain invariant: f(a) and f(b) have opposite signs; b is current best iterate,
	// a is contrapoint, c is previous iterate.
	if math.Abs(fa) < math.Abs(fb) {
		a, b = b, a
		fa, fb = fb, fa
	}
	c, fc := a, fa
	x := 0.5 * (a + b)
	fx, dfx := fn(x)
	prevStep := math.Abs(b - a)

	for iter := 1; iter <= maxSolverIter; iter++ {
		if math.Abs(fx) <= absTol || math.Abs(b-a) <= 1e-14 {
			return x, iter, nil
		}

		// Update bracket [a, b] with x.
		if fa*fx < 0 {
			b, fb = x, fx
		} else {
			a, fa = x, fx
		}
		if math.Abs(fa) < math.Abs(fb) {
			c, fc = b, fb
			a, b = b, a
			fa, fb = fb, fa
		}

		// Candidate 1: Newton-Raphson step from x.
		useNewton := false
		var xNext float64
		if dfx != 0 && !math.IsNaN(dfx) && !math.IsInf(dfx, 0) {
			xCand := x - fx/dfx
			// Accept Newton step if strictly inside (min(a,b), max(a,b)) and making progress.
			loBound, hiBound := math.Min(a, b), math.Max(a, b)
			stepSize := math.Abs(xCand - x)
			if xCand > loBound && xCand < hiBound && stepSize < 0.99*prevStep {
				xNext = xCand
				prevStep = stepSize
				useNewton = true
			}
		}

		if !useNewton {
			// Safeguarded Brent inverse-quadratic / secant / bisection fallback.
			loBound, hiBound := math.Min(a, b), math.Max(a, b)
			mid := 0.5 * (loBound + hiBound)
			if fa != fc && fb != fc {
				// Inverse quadratic interpolation
				s := a*fb*fc/((fa-fb)*(fa-fc)) +
					b*fa*fc/((fb-fa)*(fb-fc)) +
					c*fa*fb/((fc-fa)*(fc-fb))
				if s > loBound && s < hiBound {
					xNext = s
				} else {
					xNext = mid
				}
			} else if fa != fb {
				s := b - fb*(b-a)/(fb-fa)
				if s > loBound && s < hiBound {
					xNext = s
				} else {
					xNext = mid
				}
			} else {
				xNext = mid
			}
			prevStep = math.Abs(b - a)
		}

		c, fc = x, fx
		x = xNext
		fx, dfx = fn(x)
	}

	return x, maxSolverIter, fmt.Errorf("%w (residual=%.3e)", ErrSolverDidNotConverge, fx)
}
