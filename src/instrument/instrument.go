// Package instrument defines fixed-income bond term-sheet domain models,
// enumerations, and strict schema validation.
package instrument

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
)

var (
	ErrMissingID             = errors.New("instrument: bond id is required")
	ErrInvalidFaceValue      = errors.New("instrument: face_value must be finite and > 0")
	ErrInvalidDates          = errors.New("instrument: maturity_date must be strictly after issue_date and dated_date")
	ErrInvalidFrequency      = errors.New("instrument: frequency must be 1, 2, 4, or 12 (0 for zero-coupon)")
	ErrInvalidCouponRate     = errors.New("instrument: coupon_rate must be finite and >= 0")
	ErrInvalidSettlementLag  = errors.New("instrument: settlement_lag must be >= 0")
	ErrInvalidExDividendDays = errors.New("instrument: ex_dividend_days must be >= 0")
	ErrInvalidStubDates      = errors.New("instrument: stub boundary date is outside (dated_date, maturity_date)")
	ErrInvalidStepUp         = errors.New("instrument: invalid step-up schedule")
	ErrInvalidAmortization   = errors.New("instrument: invalid amortization schedule")
	ErrInvalidFRNSpec        = errors.New("instrument: invalid FRN specification")
	ErrInvalidBondType       = errors.New("instrument: unsupported bond type")
	ErrInvalidStubType       = errors.New("instrument: unsupported stub type")
)

// BondType classifies the cash-flow structure of a bond.
type BondType uint8

const (
	Fixed BondType = iota
	ZeroCoupon
	FRN
	StepUp
	Amortizing
)

func (t BondType) String() string {
	switch t {
	case Fixed:
		return "Fixed"
	case ZeroCoupon:
		return "ZeroCoupon"
	case FRN:
		return "FRN"
	case StepUp:
		return "StepUp"
	case Amortizing:
		return "Amortizing"
	default:
		return "Unknown"
	}
}

func ParseBondType(s string) (BondType, error) {
	norm := strings.ToUpper(strings.TrimSpace(s))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	norm = strings.ReplaceAll(norm, " ", "")
	switch norm {
	case "", "FIXED", "BULLET":
		return Fixed, nil
	case "ZEROCOUPON", "ZERO", "ZCB":
		return ZeroCoupon, nil
	case "FRN", "FLOATING", "FLOATER", "FLOATINGRATENOTE":
		return FRN, nil
	case "STEPUP", "STEP":
		return StepUp, nil
	case "AMORTIZING", "SINKINGFUND", "AMORT":
		return Amortizing, nil
	default:
		return Fixed, fmt.Errorf("%w: %q", ErrInvalidBondType, s)
	}
}

func (t BondType) MarshalJSON() ([]byte, error) { return json.Marshal(t.String()) }
func (t *BondType) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, err := ParseBondType(s)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}

// StubType controls how odd first or last coupon periods are isolated.
type StubType uint8

const (
	StubNone StubType = iota
	StubShortFront
	StubLongFront
	StubShortBack
	StubLongBack
)

func (s StubType) String() string {
	switch s {
	case StubNone:
		return "None"
	case StubShortFront:
		return "ShortFront"
	case StubLongFront:
		return "LongFront"
	case StubShortBack:
		return "ShortBack"
	case StubLongBack:
		return "LongBack"
	default:
		return "Unknown"
	}
}

func ParseStubType(str string) (StubType, error) {
	norm := strings.ToUpper(strings.TrimSpace(str))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	norm = strings.ReplaceAll(norm, " ", "")
	switch norm {
	case "", "NONE":
		return StubNone, nil
	case "SHORTFRONT":
		return StubShortFront, nil
	case "LONGFRONT":
		return StubLongFront, nil
	case "SHORTBACK":
		return StubShortBack, nil
	case "LONGBACK":
		return StubLongBack, nil
	default:
		return StubNone, fmt.Errorf("%w: %q", ErrInvalidStubType, str)
	}
}

func (s StubType) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }
func (s *StubType) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	parsed, err := ParseStubType(str)
	if err != nil {
		return err
	}
	*s = parsed
	return nil
}

// StepUpEntry defines a coupon rate change effective on EffectiveDate.
type StepUpEntry struct {
	EffectiveDate calendar.Date `json:"effective_date"`
	Rate          float64       `json:"rate"`
}

// AmortizationEntry defines a scheduled principal repayment as a fraction of FaceValue (0..1].
type AmortizationEntry struct {
	Date         calendar.Date `json:"date"`
	PrincipalPct float64       `json:"principal_pct"`
}

// FRNSpec defines floating-rate note parameters.
type FRNSpec struct {
	IndexName        string   `json:"index_name"`
	SpreadBps        float64  `json:"spread_bps"`
	CurrentIndexRate float64  `json:"current_index_rate"`
	FloorRate        *float64 `json:"floor_rate,omitempty"`
	CapRate          *float64 `json:"cap_rate,omitempty"`
}

// DemandTranche defines one investor segment in a multi-tranche order book.
type DemandTranche struct {
	Name       string  `json:"name"`
	Model      string  `json:"model"`
	A          float64 `json:"a,omitempty"`
	Elasticity float64 `json:"elasticity,omitempty"`
	Alpha      float64 `json:"alpha,omitempty"`
	Beta       float64 `json:"beta,omitempty"`
	QMax       float64 `json:"q_max,omitempty"`
	Steepness  float64 `json:"steepness,omitempty"`
	MidPrice   float64 `json:"mid_price,omitempty"`
}

// OrderPoint represents a price-quantity observation in an auction/book-building ladder.
type OrderPoint struct {
	Price    float64 `json:"price"`
	Quantity float64 `json:"quantity"`
}

// DemandSpec configures price elasticity of demand modeling for a bond.
type DemandSpec struct {
	Model        string          `json:"model"`
	A            float64         `json:"a,omitempty"`
	Elasticity   float64         `json:"elasticity,omitempty"`
	Alpha        float64         `json:"alpha,omitempty"`
	Beta         float64         `json:"beta,omitempty"`
	QMax         float64         `json:"q_max,omitempty"`
	Steepness    float64         `json:"steepness,omitempty"`
	MidPrice     float64         `json:"mid_price,omitempty"`
	TargetSupply float64         `json:"target_supply,omitempty"`
	Orders       []OrderPoint    `json:"orders,omitempty"`
	Tranches     []DemandTranche `json:"tranches,omitempty"`
}

// MarketQuote supplies either a target yield, clean price, or Z-spread for valuation.
type MarketQuote struct {
	Yield      *float64 `json:"yield,omitempty"`
	CleanPrice *float64 `json:"clean_price,omitempty"`
	ZSpread    *float64 `json:"z_spread,omitempty"`
}

// Bond represents a complete fixed-income instrument term sheet.
type Bond struct {
	ID                    string              `json:"id"`
	ISIN                  string              `json:"isin,omitempty"`
	Issuer                string              `json:"issuer,omitempty"`
	Currency              string              `json:"currency,omitempty"`
	Type                  BondType            `json:"type"`
	FaceValue             float64             `json:"face_value"`
	IssueDate             calendar.Date       `json:"issue_date"`
	DatedDate             calendar.Date       `json:"dated_date,omitempty"`
	MaturityDate          calendar.Date       `json:"maturity_date"`
	FirstCouponDate       calendar.Date       `json:"first_coupon_date,omitempty"`
	LastRegularCouponDate calendar.Date       `json:"last_regular_coupon_date,omitempty"`
	CouponRate            float64             `json:"coupon_rate"`
	Frequency             int                 `json:"frequency"`
	DayCount              daycount.Convention `json:"day_count"`
	BusinessDayConv       calendar.Convention `json:"business_day_conv"`
	CalendarName          string              `json:"calendar,omitempty"`
	EndOfMonth            bool                `json:"end_of_month,omitempty"`
	SettlementLag         int                 `json:"settlement_lag,omitempty"`
	ExDividendDays        int                 `json:"ex_dividend_days,omitempty"`
	StubType              StubType            `json:"stub_type,omitempty"`
	StepUps               []StepUpEntry       `json:"step_ups,omitempty"`
	Amortizations         []AmortizationEntry `json:"amortizations,omitempty"`
	FRN                   *FRNSpec            `json:"frn,omitempty"`
	Demand                *DemandSpec         `json:"demand,omitempty"`
	Quote                 *MarketQuote        `json:"quote,omitempty"`
}

// EffectiveDatedDate returns DatedDate if set, otherwise IssueDate.
func (b *Bond) EffectiveDatedDate() calendar.Date {
	if !b.DatedDate.IsZero() {
		return b.DatedDate
	}
	return b.IssueDate
}

// Validate enforces strict schema and financial invariants on the term sheet.
func (b *Bond) Validate() error {
	if strings.TrimSpace(b.ID) == "" {
		return ErrMissingID
	}
	if math.IsNaN(b.FaceValue) || math.IsInf(b.FaceValue, 0) || b.FaceValue <= 0 {
		return ErrInvalidFaceValue
	}
	if b.IssueDate.IsZero() || b.MaturityDate.IsZero() || !b.MaturityDate.After(b.IssueDate) {
		return ErrInvalidDates
	}
	dated := b.EffectiveDatedDate()
	if !b.MaturityDate.After(dated) || dated.Before(b.IssueDate) {
		return ErrInvalidDates
	}
	if b.SettlementLag < 0 {
		return ErrInvalidSettlementLag
	}
	if b.ExDividendDays < 0 {
		return ErrInvalidExDividendDays
	}

	if b.Type == ZeroCoupon {
		if b.Frequency != 0 && b.Frequency != 1 && b.Frequency != 2 {
			return ErrInvalidFrequency
		}
		if math.IsNaN(b.CouponRate) || math.IsInf(b.CouponRate, 0) || b.CouponRate < 0 {
			return ErrInvalidCouponRate
		}
	} else {
		switch b.Frequency {
		case 1, 2, 4, 12:
		default:
			return ErrInvalidFrequency
		}
		if math.IsNaN(b.CouponRate) || math.IsInf(b.CouponRate, 0) || b.CouponRate < 0 {
			return ErrInvalidCouponRate
		}
	}

	if !b.FirstCouponDate.IsZero() {
		if !b.FirstCouponDate.After(dated) || b.FirstCouponDate.After(b.MaturityDate) {
			return fmt.Errorf("%w: first_coupon_date %s", ErrInvalidStubDates, b.FirstCouponDate)
		}
	}
	if !b.LastRegularCouponDate.IsZero() {
		if !b.LastRegularCouponDate.After(dated) || !b.LastRegularCouponDate.Before(b.MaturityDate) {
			return fmt.Errorf("%w: last_regular_coupon_date %s", ErrInvalidStubDates, b.LastRegularCouponDate)
		}
		if !b.FirstCouponDate.IsZero() && b.LastRegularCouponDate.Before(b.FirstCouponDate) {
			return fmt.Errorf("%w: last_regular_coupon_date before first_coupon_date", ErrInvalidStubDates)
		}
	}

	if len(b.StepUps) > 0 {
		var prev calendar.Date
		for i, s := range b.StepUps {
			if s.EffectiveDate.IsZero() || math.IsNaN(s.Rate) || math.IsInf(s.Rate, 0) || s.Rate < 0 {
				return fmt.Errorf("%w at index %d", ErrInvalidStepUp, i)
			}
			if !prev.IsZero() && !s.EffectiveDate.After(prev) {
				return fmt.Errorf("%w: dates must be strictly increasing", ErrInvalidStepUp)
			}
			prev = s.EffectiveDate
		}
	}

	if len(b.Amortizations) > 0 {
		var prev calendar.Date
		sumPct := 0.0
		for i, a := range b.Amortizations {
			if a.Date.IsZero() || !a.Date.After(dated) || a.Date.After(b.MaturityDate) {
				return fmt.Errorf("%w: date out of range at index %d", ErrInvalidAmortization, i)
			}
			if !prev.IsZero() && !a.Date.After(prev) {
				return fmt.Errorf("%w: dates must be strictly increasing", ErrInvalidAmortization)
			}
			if math.IsNaN(a.PrincipalPct) || math.IsInf(a.PrincipalPct, 0) || a.PrincipalPct <= 0 || a.PrincipalPct > 1.0 {
				return fmt.Errorf("%w: principal_pct must be in (0, 1] at index %d", ErrInvalidAmortization, i)
			}
			sumPct += a.PrincipalPct
			prev = a.Date
		}
		if sumPct > 1.0+1e-9 {
			return fmt.Errorf("%w: total principal_pct %.6f exceeds 100%%", ErrInvalidAmortization, sumPct)
		}
	}

	if b.Type == FRN {
		if b.FRN == nil {
			return fmt.Errorf("%w: frn object is required for FRN bond", ErrInvalidFRNSpec)
		}
		if math.IsNaN(b.FRN.SpreadBps) || math.IsInf(b.FRN.SpreadBps, 0) ||
			math.IsNaN(b.FRN.CurrentIndexRate) || math.IsInf(b.FRN.CurrentIndexRate, 0) {
			return fmt.Errorf("%w: non-finite spread or index rate", ErrInvalidFRNSpec)
		}
		if b.FRN.FloorRate != nil && b.FRN.CapRate != nil && *b.FRN.CapRate < *b.FRN.FloorRate {
			return fmt.Errorf("%w: cap_rate < floor_rate", ErrInvalidFRNSpec)
		}
	}

	return nil
}
