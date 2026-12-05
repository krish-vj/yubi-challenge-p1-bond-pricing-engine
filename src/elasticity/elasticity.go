// Package elasticity models fixed-income investor demand curves, price & yield
// elasticity of demand, primary-issuance market clearing prices, and supply-shock impacts.
package elasticity

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
)

var (
	ErrInvalidDemandParams = errors.New("elasticity: invalid demand curve parameters")
	ErrZeroDemand          = errors.New("elasticity: demand is zero at given price")
	ErrInvalidPrice        = errors.New("elasticity: price must be finite and > 0")
	ErrSupplyOutOfBounds   = errors.New("elasticity: target supply cannot be cleared within price bracket")
)

// DemandCurve models investor quantity demanded Q(P) as a function of bond price P.
type DemandCurve interface {
	ModelName() string
	DemandAt(price float64) float64
	DemandSlope(price float64) float64
}

// ConstantElasticity models Q(P) = A * P^(-Epsilon).
type ConstantElasticity struct {
	A       float64
	Epsilon float64
}

func (c ConstantElasticity) ModelName() string { return "ConstantElasticity" }
func (c ConstantElasticity) DemandAt(p float64) float64 {
	if p <= 0 {
		return math.Inf(1)
	}
	return c.A * math.Pow(p, -c.Epsilon)
}
func (c ConstantElasticity) DemandSlope(p float64) float64 {
	if p <= 0 {
		return 0
	}
	return -c.Epsilon * c.A * math.Pow(p, -c.Epsilon-1.0)
}

// Linear models Q(P) = max(0, Alpha - Beta * P).
type Linear struct {
	Alpha float64
	Beta  float64
}

func (l Linear) ModelName() string { return "Linear" }
func (l Linear) DemandAt(p float64) float64 {
	q := l.Alpha - l.Beta*p
	if q < 0 {
		return 0
	}
	return q
}
func (l Linear) DemandSlope(p float64) float64 {
	if l.Alpha-l.Beta*p <= 0 {
		return 0
	}
	return -l.Beta
}

// Logistic models S-curve institutional book-building: Q(P) = QMax / (1 + exp(k*(P - MidPrice))).
type Logistic struct {
	QMax      float64
	Steepness float64
	MidPrice  float64
}

func (g Logistic) ModelName() string { return "Logistic" }
func (g Logistic) DemandAt(p float64) float64 {
	z := g.Steepness * (p - g.MidPrice)
	if z > 500 {
		return 0
	}
	if z < -500 {
		return g.QMax
	}
	return g.QMax / (1.0 + math.Exp(z))
}
func (g Logistic) DemandSlope(p float64) float64 {
	q := g.DemandAt(p)
	if q == 0 || g.QMax == 0 {
		return 0
	}
	return -g.Steepness * q * (1.0 - q/g.QMax)
}

// SegmentedBook aggregates multiple investor tranches into one composite order book.
type SegmentedBook struct {
	Tranches []DemandCurve
}

func (s SegmentedBook) ModelName() string { return "SegmentedBook" }
func (s SegmentedBook) DemandAt(p float64) float64 {
	sum := 0.0
	for _, tr := range s.Tranches {
		sum += tr.DemandAt(p)
	}
	return sum
}
func (s SegmentedBook) DemandSlope(p float64) float64 {
	sum := 0.0
	for _, tr := range s.Tranches {
		sum += tr.DemandSlope(p)
	}
	return sum
}

// FitDiagnostics reports goodness-of-fit and standard error for empirical OLS estimation.
type FitDiagnostics struct {
	SampleSize    int     `json:"sample_size"`
	StdErrEpsilon float64 `json:"std_err_epsilon"`
	R2            float64 `json:"r2"`
}

// FitConstantElasticity estimates Q(P) = A * P^(-Epsilon) from order-book observations
// via log-log OLS: ln(Q) = ln(A) - Epsilon * ln(P), returning fitted curve and SE(Epsilon).
func FitConstantElasticity(orders []instrument.OrderPoint) (ConstantElasticity, FitDiagnostics, error) {
	if len(orders) < 3 {
		return ConstantElasticity{}, FitDiagnostics{}, fmt.Errorf("%w: empirical fit requires >= 3 order points", ErrInvalidDemandParams)
	}
	n := float64(len(orders))
	var sumX, sumY float64
	for _, o := range orders {
		if o.Price <= 0 || o.Quantity <= 0 || math.IsNaN(o.Price) || math.IsNaN(o.Quantity) {
			return ConstantElasticity{}, FitDiagnostics{}, fmt.Errorf("%w: order price and quantity must be > 0", ErrInvalidDemandParams)
		}
		sumX += math.Log(o.Price)
		sumY += math.Log(o.Quantity)
	}
	meanX := sumX / n
	meanY := sumY / n

	var sxx, sxy, syy float64
	for _, o := range orders {
		dx := math.Log(o.Price) - meanX
		dy := math.Log(o.Quantity) - meanY
		sxx += dx * dx
		sxy += dx * dy
		syy += dy * dy
	}
	if sxx <= 0 {
		return ConstantElasticity{}, FitDiagnostics{}, fmt.Errorf("%w: distinct order prices required", ErrInvalidDemandParams)
	}

	slope := sxy / sxx
	if slope >= 0 {
		return ConstantElasticity{}, FitDiagnostics{}, fmt.Errorf("%w: estimated demand slope must be downward-sloping", ErrInvalidDemandParams)
	}
	intercept := meanY - slope*meanX
	eps := -slope
	a := math.Exp(intercept)

	var sse float64
	for _, o := range orders {
		pred := intercept + slope*math.Log(o.Price)
		res := math.Log(o.Quantity) - pred
		sse += res * res
	}
	se := math.Sqrt((sse / (n - 2.0)) / sxx)
	r2 := 1.0
	if syy > 0 {
		r2 = 1.0 - sse/syy
	}

	return ConstantElasticity{A: a, Epsilon: eps}, FitDiagnostics{
		SampleSize:    len(orders),
		StdErrEpsilon: se,
		R2:            r2,
	}, nil
}

// FromSpec constructs a validated DemandCurve from instrument.DemandSpec.
func FromSpec(spec *instrument.DemandSpec) (DemandCurve, error) {
	dc, _, err := fromSpecWithDiagnostics(spec)
	return dc, err
}

func fromSpecWithDiagnostics(spec *instrument.DemandSpec) (DemandCurve, *FitDiagnostics, error) {
	if spec == nil {
		return nil, nil, ErrInvalidDemandParams
	}
	norm := strings.ToUpper(strings.TrimSpace(spec.Model))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	if norm == "EMPIRICALORDERBOOK" || (norm == "" && len(spec.Orders) > 0) {
		fitted, diag, err := FitConstantElasticity(spec.Orders)
		if err != nil {
			return nil, nil, err
		}
		return fitted, &diag, nil
	}
	if len(spec.Tranches) > 0 {
		tranches := make([]DemandCurve, 0, len(spec.Tranches))
		for _, t := range spec.Tranches {
			dc, err := buildSingleCurve(t.Model, t.A, t.Elasticity, t.Alpha, t.Beta, t.QMax, t.Steepness, t.MidPrice)
			if err != nil {
				return nil, nil, err
			}
			tranches = append(tranches, dc)
		}
		return SegmentedBook{Tranches: tranches}, nil, nil
	}
	dc, err := buildSingleCurve(spec.Model, spec.A, spec.Elasticity, spec.Alpha, spec.Beta, spec.QMax, spec.Steepness, spec.MidPrice)
	return dc, nil, err
}

func buildSingleCurve(model string, a, eps, alpha, beta, qmax, steepness, mid float64) (DemandCurve, error) {
	norm := strings.ToUpper(strings.TrimSpace(model))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	switch norm {
	case "CONSTANTELASTICITY", "ISOELASTIC", "POWER":
		if a <= 0 || eps <= 0 {
			return nil, fmt.Errorf("%w: constant elasticity requires a > 0, elasticity > 0", ErrInvalidDemandParams)
		}
		return ConstantElasticity{A: a, Epsilon: eps}, nil
	case "LINEAR":
		if alpha <= 0 || beta <= 0 {
			return nil, fmt.Errorf("%w: linear requires alpha > 0, beta > 0", ErrInvalidDemandParams)
		}
		return Linear{Alpha: alpha, Beta: beta}, nil
	case "LOGISTIC", "BOOKBUILDING":
		if qmax <= 0 || steepness <= 0 || mid <= 0 {
			return nil, fmt.Errorf("%w: logistic requires q_max > 0, steepness > 0, mid_price > 0", ErrInvalidDemandParams)
		}
		return Logistic{QMax: qmax, Steepness: steepness, MidPrice: mid}, nil
	default:
		return nil, fmt.Errorf("%w: unknown model %q", ErrInvalidDemandParams, model)
	}
}

// PriceElasticity computes point price elasticity of demand: Ed = (dQ/dP) * (P/Q).
func PriceElasticity(dc DemandCurve, price float64) (float64, error) {
	if price <= 0 || math.IsNaN(price) || math.IsInf(price, 0) {
		return 0, ErrInvalidPrice
	}
	q := dc.DemandAt(price)
	if q <= 0 || math.IsNaN(q) || math.IsInf(q, 0) {
		return 0, ErrZeroDemand
	}
	return dc.DemandSlope(price) * (price / q), nil
}

// ArcElasticity computes midpoint arc price elasticity between p1 and p2.
func ArcElasticity(dc DemandCurve, p1, p2 float64) (float64, error) {
	if p1 <= 0 || p2 <= 0 || p1 == p2 {
		return 0, ErrInvalidPrice
	}
	q1, q2 := dc.DemandAt(p1), dc.DemandAt(p2)
	if q1+q2 <= 0 {
		return 0, ErrZeroDemand
	}
	return ((q2 - q1) / ((q1 + q2) * 0.5)) / ((p2 - p1) / ((p1 + p2) * 0.5)), nil
}

// YieldElasticity bridges price elasticity and modified duration: Ey = -Ed * D_mod * y.
func YieldElasticity(ed, modDuration, ytm float64) float64 {
	return -ed * modDuration * ytm
}

// ClearingPrice solves Q(P*) = targetSupply on [pMin, pMax] via Brent's method.
func ClearingPrice(dc DemandCurve, targetSupply, pMin, pMax float64) (float64, error) {
	if targetSupply <= 0 || pMin <= 0 || pMax <= pMin {
		return 0, ErrInvalidDemandParams
	}
	fa := dc.DemandAt(pMin) - targetSupply
	fb := dc.DemandAt(pMax) - targetSupply
	if math.Abs(fa) <= 1e-12 {
		return pMin, nil
	}
	if math.Abs(fb) <= 1e-12 {
		return pMax, nil
	}
	if fa*fb > 0 {
		return 0, fmt.Errorf("%w: Q(%.2f)=%.2f, Q(%.2f)=%.2f, S=%.2f", ErrSupplyOutOfBounds, pMin, dc.DemandAt(pMin), pMax, dc.DemandAt(pMax), targetSupply)
	}

	a, b := pMin, pMax
	c, fc := a, fa
	d, e := b-a, b-a

	for iter := 0; iter < 100; iter++ {
		if fb*fc > 0 {
			c, fc = a, fa
			d, e = b-a, b-a
		}
		if math.Abs(fc) < math.Abs(fb) {
			a, b, c = b, c, b
			fa, fb, fc = fb, fc, fb
		}
		tol := 2e-13*math.Abs(b) + 1e-12
		m := 0.5 * (c - b)
		if math.Abs(m) <= tol || math.Abs(fb) <= 1e-12*targetSupply {
			return b, nil
		}
		if math.Abs(e) >= tol && math.Abs(fa) > math.Abs(fb) {
			s := fb / fa
			var p, q float64
			if a == c {
				p = 2.0 * m * s
				q = 1.0 - s
			} else {
				q = fa / fc
				r := fb / fc
				p = s * (2.0*m*q*(q-r) - (b-a)*(r-1.0))
				q = (q - 1.0) * (r - 1.0) * (s - 1.0)
			}
			if p > 0 {
				q = -q
			} else {
				p = -p
			}
			if 2.0*p < math.Min(3.0*m*q-math.Abs(tol*q), math.Abs(e*q)) {
				e = d
				d = p / q
			} else {
				d = m
				e = m
			}
		} else {
			d = m
			e = m
		}
		a, fa = b, fb
		if math.Abs(d) > tol {
			b += d
		} else if m > 0 {
			b += tol
		} else {
			b -= tol
		}
		fb = dc.DemandAt(b) - targetSupply
	}
	return b, nil
}

// AnalysisResult summarizes demand elasticity, clearing price, and supply shock impact.
type AnalysisResult struct {
	Model             string          `json:"model"`
	OfferPrice        float64         `json:"offer_price"`
	DemandAtOffer     float64         `json:"demand_at_offer"`
	TargetSupply      float64         `json:"target_supply"`
	BidToCover        float64         `json:"bid_to_cover"`
	PriceElasticity   float64         `json:"price_elasticity"`
	YieldElasticity   float64         `json:"yield_elasticity"`
	ClearingPrice     float64         `json:"clearing_price"`
	ShockPct          float64         `json:"supply_shock_pct"`
	PostShockClearing float64         `json:"post_shock_clearing_price"`
	ExactPriceImpact  float64         `json:"exact_price_impact_pct"`
	ApproxPriceImpact float64         `json:"approx_price_impact_pct"`
	Fit               *FitDiagnostics `json:"fit_diagnostics,omitempty"`
}

// Analyze evaluates elasticity and primary-market clearing metrics for a bond.
func Analyze(spec *instrument.DemandSpec, offerPrice, modDuration, ytm, supplyShockPct float64) (*AnalysisResult, error) {
	dc, diag, err := fromSpecWithDiagnostics(spec)
	if err != nil {
		return nil, err
	}
	modelName := dc.ModelName()
	if diag != nil {
		modelName = "EmpiricalOLS"
	}
	qOffer := dc.DemandAt(offerPrice)
	ed, err := PriceElasticity(dc, offerPrice)
	if err != nil {
		return nil, err
	}
	ey := YieldElasticity(ed, modDuration, ytm)

	supply := spec.TargetSupply
	if supply <= 0 {
		supply = qOffer * 0.8 // Default 1.25x bid-to-cover if unspecified
	}
	bidToCover := qOffer / supply

	pMin := math.Max(1e-4, offerPrice*0.05)
	pMax := offerPrice * 5.0
	pStar, err := ClearingPrice(dc, supply, pMin, pMax)
	if err != nil {
		return nil, err
	}

	if supplyShockPct == 0 {
		supplyShockPct = 0.10 // +10% issuance supply shock default
	}
	shockSupply := supply * (1.0 + supplyShockPct)
	pShock, err := ClearingPrice(dc, shockSupply, pMin, pMax)
	if err != nil {
		return nil, err
	}
	edAtStar, err := PriceElasticity(dc, pStar)
	if err != nil {
		edAtStar = ed
	}

	return &AnalysisResult{
		Model:             modelName,
		OfferPrice:        offerPrice,
		DemandAtOffer:     qOffer,
		TargetSupply:      supply,
		BidToCover:        bidToCover,
		PriceElasticity:   ed,
		YieldElasticity:   ey,
		ClearingPrice:     pStar,
		ShockPct:          supplyShockPct,
		PostShockClearing: pShock,
		ExactPriceImpact:  (pShock - pStar) / pStar,
		ApproxPriceImpact: (1.0 / edAtStar) * supplyShockPct,
		Fit:               diag,
	}, nil
}
