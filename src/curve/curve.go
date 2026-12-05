// Package curve implements yield curve ingestion, discount factor extraction,
// log-linear discount interpolation, linear zero interpolation, and Fritsch-Carlson
// monotone cubic Hermite interpolation.
package curve

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
)

var (
	ErrEmptyCurve       = errors.New("curve: at least one tenor point is required")
	ErrInvalidTenor     = errors.New("curve: tenor must be finite and > 0")
	ErrUnsortedTenor    = errors.New("curve: tenors must be strictly increasing")
	ErrDuplicateTenor   = errors.New("curve: duplicate tenor")
	ErrNonFiniteRate    = errors.New("curve: rate must be finite")
	ErrInvalidRateBound = errors.New("curve: periodic compounding rate <= -freq")
	ErrInvalidInterval  = errors.New("curve: forward interval requires t2 > t1 >= 0")
)

// Compounding defines how zero rates map to discount factors.
type Compounding uint8

const (
	Continuous Compounding = iota
	Annual
	SemiAnnual
	Quarterly
)

func (c Compounding) String() string {
	switch c {
	case Continuous:
		return "Continuous"
	case Annual:
		return "Annual"
	case SemiAnnual:
		return "SemiAnnual"
	case Quarterly:
		return "Quarterly"
	default:
		return "Continuous"
	}
}

func ParseCompounding(s string) (Compounding, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", "CONTINUOUS", "CONT":
		return Continuous, nil
	case "ANNUAL", "1":
		return Annual, nil
	case "SEMIANNUAL", "SEMI-ANNUAL", "SEMI_ANNUAL", "SA", "2":
		return SemiAnnual, nil
	case "QUARTERLY", "Q", "4":
		return Quarterly, nil
	default:
		return Continuous, fmt.Errorf("curve: unsupported compounding %q", s)
	}
}

// Interpolation defines the curve interpolation scheme.
type Interpolation uint8

const (
	LogLinearDiscount Interpolation = iota
	LinearZero
	MonotoneCubic
)

func (i Interpolation) String() string {
	switch i {
	case LogLinearDiscount:
		return "LogLinearDiscount"
	case LinearZero:
		return "LinearZero"
	case MonotoneCubic:
		return "MonotoneCubic"
	default:
		return "LogLinearDiscount"
	}
}

func ParseInterpolation(s string) (Interpolation, error) {
	norm := strings.ToUpper(strings.TrimSpace(s))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	switch norm {
	case "", "LOGLINEARDISCOUNT", "LOGLINEAR":
		return LogLinearDiscount, nil
	case "LINEARZERO", "LINEAR":
		return LinearZero, nil
	case "MONOTONECUBIC", "CUBIC", "PCHIP":
		return MonotoneCubic, nil
	default:
		return LogLinearDiscount, fmt.Errorf("curve: unsupported interpolation %q", s)
	}
}

// Point is a raw input knot on a yield curve.
type Point struct {
	TenorYears float64 `json:"tenor_years,omitempty"`
	Tenor      string  `json:"tenor,omitempty"`
	Rate       float64 `json:"rate"`
}

// Spec is the JSON-serializable curve definition.
type Spec struct {
	Name          string        `json:"name"`
	AsOfDate      calendar.Date `json:"as_of_date,omitempty"`
	Compounding   string        `json:"compounding,omitempty"`
	Interpolation string        `json:"interpolation,omitempty"`
	Points        []Point       `json:"points"`
}

// Curve is an immutable, concurrency-safe zero-rate and discount-factor curve.
type Curve struct {
	Name          string
	AsOfDate      calendar.Date
	Compounding   Compounding
	Interpolation Interpolation
	tenors        []float64
	rates         []float64
	logDFs        []float64
	tangents      []float64 // PCHIP slopes for MonotoneCubic
}

// New constructs and validates an immutable Curve from strictly increasing tenors.
func New(name string, asOf calendar.Date, comp Compounding, interp Interpolation, tenors, rates []float64) (*Curve, error) {
	if len(tenors) == 0 || len(tenors) != len(rates) {
		return nil, ErrEmptyCurve
	}
	n := len(tenors)
	ts := make([]float64, n)
	rs := make([]float64, n)
	ldfs := make([]float64, n)

	for i := 0; i < n; i++ {
		t := tenors[i]
		r := rates[i]
		if math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
			return nil, fmt.Errorf("%w at index %d: %v", ErrInvalidTenor, i, t)
		}
		if math.IsNaN(r) || math.IsInf(r, 0) {
			return nil, fmt.Errorf("%w at index %d", ErrNonFiniteRate, i)
		}
		if i > 0 {
			if t == ts[i-1] {
				return nil, fmt.Errorf("%w: %v", ErrDuplicateTenor, t)
			}
			if t < ts[i-1] {
				return nil, fmt.Errorf("%w: %v < %v", ErrUnsortedTenor, t, ts[i-1])
			}
		}
		df, err := rateToDF(r, t, comp)
		if err != nil {
			return nil, err
		}
		ts[i] = t
		rs[i] = r
		ldfs[i] = math.Log(df)
	}

	c := &Curve{
		Name:          name,
		AsOfDate:      asOf,
		Compounding:   comp,
		Interpolation: interp,
		tenors:        ts,
		rates:         rs,
		logDFs:        ldfs,
	}
	if interp == MonotoneCubic {
		c.tangents = computePCHIPTangents(ts, rs)
	}
	return c, nil
}

// FromSpec builds a Curve from a JSON Spec.
func FromSpec(spec Spec) (*Curve, error) {
	comp, err := ParseCompounding(spec.Compounding)
	if err != nil {
		return nil, err
	}
	interp, err := ParseInterpolation(spec.Interpolation)
	if err != nil {
		return nil, err
	}
	tenors := make([]float64, len(spec.Points))
	rates := make([]float64, len(spec.Points))
	for i, p := range spec.Points {
		t := p.TenorYears
		if t == 0 && p.Tenor != "" {
			parsed, err := ParseTenorYears(p.Tenor)
			if err != nil {
				return nil, err
			}
			t = parsed
		}
		tenors[i] = t
		rates[i] = p.Rate
	}
	return New(spec.Name, spec.AsOfDate, comp, interp, tenors, rates)
}

// LoadJSON parses a Spec JSON payload into a Curve.
func LoadJSON(data []byte) (*Curve, error) {
	var spec Spec
	if err := json.Unmarshal(data, &spec); err != nil {
		return nil, err
	}
	return FromSpec(spec)
}

// ParseTenorYears parses strings like "3M", "6M", "1Y", "10Y", "90D".
func ParseTenorYears(s string) (float64, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	if len(u) < 2 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidTenor, s)
	}
	unit := u[len(u)-1]
	val, err := strconv.ParseFloat(u[:len(u)-1], 64)
	if err != nil || val <= 0 || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("%w: %q", ErrInvalidTenor, s)
	}
	switch unit {
	case 'D':
		return val / 365.0, nil
	case 'W':
		return (val * 7.0) / 365.0, nil
	case 'M':
		return val / 12.0, nil
	case 'Y':
		return val, nil
	default:
		return 0, fmt.Errorf("%w: %q", ErrInvalidTenor, s)
	}
}

func rateToDF(r, t float64, comp Compounding) (float64, error) {
	switch comp {
	case Continuous:
		return math.Exp(-r * t), nil
	case Annual:
		if r <= -1.0 {
			return 0, ErrInvalidRateBound
		}
		return math.Pow(1.0+r, -t), nil
	case SemiAnnual:
		if r <= -2.0 {
			return 0, ErrInvalidRateBound
		}
		return math.Pow(1.0+r/2.0, -2.0*t), nil
	case Quarterly:
		if r <= -4.0 {
			return 0, ErrInvalidRateBound
		}
		return math.Pow(1.0+r/4.0, -4.0*t), nil
	default:
		return math.Exp(-r * t), nil
	}
}

func dfToRate(df, t float64, comp Compounding) float64 {
	if t <= 0 || df <= 0 {
		return 0
	}
	switch comp {
	case Continuous:
		return -math.Log(df) / t
	case Annual:
		return math.Pow(df, -1.0/t) - 1.0
	case SemiAnnual:
		return 2.0 * (math.Pow(df, -1.0/(2.0*t)) - 1.0)
	case Quarterly:
		return 4.0 * (math.Pow(df, -1.0/(4.0*t)) - 1.0)
	default:
		return -math.Log(df) / t
	}
}

// DiscountFactor returns DF(t) with DF(0) = 1.0 and flat zero-rate extrapolation outside knot bounds.
func (c *Curve) DiscountFactor(t float64) float64 {
	if t <= 0 {
		return 1.0
	}
	n := len(c.tenors)
	if t <= c.tenors[0] {
		df, _ := rateToDF(c.rates[0], t, c.Compounding)
		return df
	}
	if t >= c.tenors[n-1] {
		df, _ := rateToDF(c.rates[n-1], t, c.Compounding)
		return df
	}

	idx := sort.SearchFloat64s(c.tenors, t)
	if idx < n && c.tenors[idx] == t {
		return math.Exp(c.logDFs[idx])
	}
	i := idx - 1
	t0, t1 := c.tenors[i], c.tenors[i+1]
	w := (t - t0) / (t1 - t0)

	switch c.Interpolation {
	case LogLinearDiscount:
		logDF := c.logDFs[i]*(1.0-w) + c.logDFs[i+1]*w
		return math.Exp(logDF)
	case LinearZero:
		r := c.rates[i]*(1.0-w) + c.rates[i+1]*w
		df, _ := rateToDF(r, t, c.Compounding)
		return df
	case MonotoneCubic:
		r := evalPCHIP(t, t0, t1, c.rates[i], c.rates[i+1], c.tangents[i], c.tangents[i+1])
		df, _ := rateToDF(r, t, c.Compounding)
		return df
	default:
		logDF := c.logDFs[i]*(1.0-w) + c.logDFs[i+1]*w
		return math.Exp(logDF)
	}
}

// ZeroRate returns the zero rate r(t) consistent with DiscountFactor(t).
func (c *Curve) ZeroRate(t float64) float64 {
	if t <= 0 {
		return c.rates[0]
	}
	n := len(c.tenors)
	if t <= c.tenors[0] {
		return c.rates[0]
	}
	if t >= c.tenors[n-1] {
		return c.rates[n-1]
	}
	if c.Interpolation == LogLinearDiscount {
		return dfToRate(c.DiscountFactor(t), t, c.Compounding)
	}
	idx := sort.SearchFloat64s(c.tenors, t)
	if idx < n && c.tenors[idx] == t {
		return c.rates[idx]
	}
	i := idx - 1
	t0, t1 := c.tenors[i], c.tenors[i+1]
	if c.Interpolation == MonotoneCubic {
		return evalPCHIP(t, t0, t1, c.rates[i], c.rates[i+1], c.tangents[i], c.tangents[i+1])
	}
	w := (t - t0) / (t1 - t0)
	return c.rates[i]*(1.0-w) + c.rates[i+1]*w
}

// ForwardRate returns the implied forward rate over [t1, t2].
func (c *Curve) ForwardRate(t1, t2 float64) (float64, error) {
	if t1 < 0 || t2 <= t1 {
		return 0, ErrInvalidInterval
	}
	df1 := c.DiscountFactor(t1)
	df2 := c.DiscountFactor(t2)
	dt := t2 - t1
	if c.Compounding == Continuous {
		return math.Log(df1/df2) / dt, nil
	}
	return (df1/df2 - 1.0) / dt, nil
}

// Shifted returns a new Curve with all knot zero rates shifted by bps basis points.
func (c *Curve) Shifted(bps float64) (*Curve, error) {
	delta := bps / 10000.0
	shiftedRates := make([]float64, len(c.rates))
	for i, r := range c.rates {
		shiftedRates[i] = r + delta
	}
	return New(c.Name, c.AsOfDate, c.Compounding, c.Interpolation, c.tenors, shiftedRates)
}

// computePCHIPTangents implements Fritsch-Carlson monotone piecewise cubic Hermite slopes.
func computePCHIPTangents(x, y []float64) []float64 {
	n := len(x)
	m := make([]float64, n)
	if n == 1 {
		return m
	}
	if n == 2 {
		s := (y[1] - y[0]) / (x[1] - x[0])
		m[0], m[1] = s, s
		return m
	}

	h := make([]float64, n-1)
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		h[i] = x[i+1] - x[i]
		d[i] = (y[i+1] - y[i]) / h[i]
	}

	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] > 0 {
			w1 := 2*h[i] + h[i-1]
			w2 := h[i] + 2*h[i-1]
			m[i] = (w1 + w2) / (w1/d[i-1] + w2/d[i])
		}
	}
	m[0] = pchipEndpoint(h[0], h[1], d[0], d[1])
	m[n-1] = pchipEndpoint(h[n-2], h[n-3], d[n-2], d[n-3])
	return m
}

func pchipEndpoint(h1, h2, d1, d2 float64) float64 {
	m := ((2*h1+h2)*d1 - h1*d2) / (h1 + h2)
	if m*d1 <= 0 {
		return 0
	}
	if d1*d2 <= 0 && math.Abs(m) > 3*math.Abs(d1) {
		return 3 * d1
	}
	return m
}

func evalPCHIP(t, t0, t1, y0, y1, m0, m1 float64) float64 {
	h := t1 - t0
	s := (t - t0) / h
	s2 := s * s
	s3 := s2 * s
	h00 := 2*s3 - 3*s2 + 1
	h10 := s3 - 2*s2 + s
	h01 := -2*s3 + 3*s2
	h11 := s3 - s2
	return h00*y0 + h10*h*m0 + h01*y1 + h11*h*m1
}
