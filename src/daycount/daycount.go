// Package daycount implements stateless, integer-arithmetic fixed-income day-count
// conventions: ACT/ACT (ISDA), ACT/ACT (ICMA), ACT/360, ACT/365F, 30/360 (US), and 30E/360.
package daycount

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
)

var (
	ErrInvertedDates           = errors.New("daycount: start date is after end date")
	ErrUnsupportedConvention   = errors.New("daycount: unsupported day-count convention")
	ErrMissingReferencePeriod  = errors.New("daycount: ACT/ACT (ICMA) requires valid refStart < refEnd")
	ErrInvalidICMAFrequency    = errors.New("daycount: ACT/ACT (ICMA) requires frequency in {1, 2, 4, 12}")
)

// Convention identifies a fixed-income day-count basis.
type Convention uint8

const (
	ACTACT_ISDA Convention = iota
	ACTACT_ICMA
	ACT360
	ACT365F
	Thirty360US
	ThirtyE360
)

// String returns the canonical convention identifier.
func (c Convention) String() string {
	switch c {
	case ACTACT_ISDA:
		return "ACT/ACT (ISDA)"
	case ACTACT_ICMA:
		return "ACT/ACT (ICMA)"
	case ACT360:
		return "ACT/360"
	case ACT365F:
		return "ACT/365F"
	case Thirty360US:
		return "30/360 (US)"
	case ThirtyE360:
		return "30E/360"
	default:
		return "UNKNOWN"
	}
}

// ParseConvention parses a day-count convention string.
func ParseConvention(s string) (Convention, error) {
	norm := strings.ToUpper(strings.TrimSpace(s))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	norm = strings.ReplaceAll(norm, " ", "")
	switch norm {
	case "ACT/ACT(ISDA)", "ACT/ACTISDA", "ACTACTISDA", "ACT/ACT":
		return ACTACT_ISDA, nil
	case "ACT/ACT(ICMA)", "ACT/ACTICMA", "ACTACTICMA", "ISMA":
		return ACTACT_ICMA, nil
	case "ACT/360", "ACTUAL/360", "ACT360":
		return ACT360, nil
	case "ACT/365F", "ACT/365FIXED", "ACT365F", "ACTUAL/365FIXED", "ACT/365":
		return ACT365F, nil
	case "30/360(US)", "30/360US", "30/360", "BONDBASIS":
		return Thirty360US, nil
	case "30E/360", "30/360EURO", "30/360EUROBOND", "EUROBONDBASIS":
		return ThirtyE360, nil
	default:
		return ACTACT_ISDA, fmt.Errorf("%w: %q", ErrUnsupportedConvention, s)
	}
}

// MarshalJSON encodes Convention as its canonical string.
func (c Convention) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.String())
}

// UnmarshalJSON decodes a string into Convention.
func (c *Convention) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, err := ParseConvention(s)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// YearFraction computes the year fraction between start and end under conv.
// For ACT/ACT (ICMA), refStart, refEnd, and freq define the reference coupon period.
func YearFraction(conv Convention, start, end, refStart, refEnd calendar.Date, freq int) (float64, error) {
	cmp := start.Compare(end)
	if cmp > 0 {
		return 0, fmt.Errorf("%w: %s > %s", ErrInvertedDates, start, end)
	}
	if cmp == 0 {
		return 0.0, nil
	}

	switch conv {
	case ACT360:
		return float64(end.DaysSince(start)) / 360.0, nil
	case ACT365F:
		return float64(end.DaysSince(start)) / 365.0, nil
	case ACTACT_ISDA:
		return actActISDA(start, end), nil
	case ACTACT_ICMA:
		return actActICMA(start, end, refStart, refEnd, freq)
	case Thirty360US:
		return thirty360(start, end, false), nil
	case ThirtyE360:
		return thirty360(start, end, true), nil
	default:
		return 0, ErrUnsupportedConvention
	}
}

func yearBasis(year int) float64 {
	if calendar.IsLeapYear(year) {
		return 366.0
	}
	return 365.0
}

func actActISDA(start, end calendar.Date) float64 {
	if start.Year == end.Year {
		return float64(end.DaysSince(start)) / yearBasis(start.Year)
	}
	jan1Next := calendar.MustDate(start.Year+1, time.January, 1)
	sum := float64(jan1Next.DaysSince(start)) / yearBasis(start.Year)
	if end.Year-start.Year > 1 {
		sum += float64(end.Year - start.Year - 1)
	}
	jan1End := calendar.MustDate(end.Year, time.January, 1)
	sum += float64(end.DaysSince(jan1End)) / yearBasis(end.Year)
	return sum
}

func actActICMA(start, end, refStart, refEnd calendar.Date, freq int) (float64, error) {
	if freq != 1 && freq != 2 && freq != 4 && freq != 12 {
		return 0, ErrInvalidICMAFrequency
	}
	if refStart.IsZero() || refEnd.IsZero() || !refStart.Before(refEnd) {
		return 0, ErrMissingReferencePeriod
	}
	// Standard regular or short-stub period contained within [refStart, refEnd].
	if !start.Before(refStart) && !end.After(refEnd) {
		refDays := refEnd.DaysSince(refStart)
		return float64(end.DaysSince(start)) / (float64(freq) * float64(refDays)), nil
	}

	// ICMA Rule 251 long-stub / multi-period decomposition using notional sub-periods.
	monthsPerPeriod := 12 / freq
	eom := refEnd.IsEndOfMonth()
	total := 0.0

	// Walk backward from refEnd if start < refStart, or forward from refStart if end > refEnd.
	// Anchor notional periods at refStart/refEnd so regular spacing is preserved.
	curStart := refStart
	for curStart.After(start) {
		curStart = curStart.AddMonths(-monthsPerPeriod, eom)
	}
	for curStart.Before(end) {
		curEnd := curStart.AddMonths(monthsPerPeriod, eom)
		subStart := curStart
		if start.After(subStart) {
			subStart = start
		}
		subEnd := curEnd
		if end.Before(subEnd) {
			subEnd = end
		}
		if subStart.Before(subEnd) {
			refDays := curEnd.DaysSince(curStart)
			total += float64(subEnd.DaysSince(subStart)) / (float64(freq) * float64(refDays))
		}
		curStart = curEnd
	}
	return total, nil
}

func thirty360(start, end calendar.Date, euro bool) float64 {
	d1 := start.Day
	d2 := end.Day
	if d1 == 31 {
		d1 = 30
	}
	if euro {
		if d2 == 31 {
			d2 = 30
		}
	} else {
		if d2 == 31 && d1 == 30 {
			d2 = 30
		}
	}
	days := (end.Year-start.Year)*360 + (int(end.Month)-int(start.Month))*30 + (d2 - d1)
	return float64(days) / 360.0
}
