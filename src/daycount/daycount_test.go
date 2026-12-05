package daycount

import (
	"math"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
)

func TestZeroAndInvertedDates(t *testing.T) {
	d1 := calendar.MustDate(2025, time.June, 15)
	d2 := calendar.MustDate(2025, time.December, 15)

	convs := []Convention{ACTACT_ISDA, ACTACT_ICMA, ACT360, ACT365F, Thirty360US, ThirtyE360}
	for _, c := range convs {
		got, err := YearFraction(c, d1, d1, d1, d2, 2)
		if err != nil || got != 0.0 {
			t.Fatalf("%s start==end: got (%v, %v), want (0, nil)", c, got, err)
		}
		if _, err := YearFraction(c, d2, d1, d1, d2, 2); err == nil {
			t.Fatalf("%s start>end: expected error", c)
		}
	}
}

func TestISDA2006ReferencePairs(t *testing.T) {
	// ACT/ACT ISDA across leap 2024 -> non-leap 2025: 2024-07-01 to 2025-07-01
	// 2024 has 184 days from Jul 1 to Jan 1 (inclusive of Jul 1, exclusive of Jan 1) out of 366;
	// 2025 has 181 days from Jan 1 to Jul 1 out of 365.
	s := calendar.MustDate(2024, time.July, 1)
	e := calendar.MustDate(2025, time.July, 1)
	got, err := YearFraction(ACTACT_ISDA, s, e, calendar.Date{}, calendar.Date{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := 184.0/366.0 + 181.0/365.0
	if math.Abs(got-want) > 1e-14 {
		t.Fatalf("ACT/ACT ISDA got %.15f, want %.15f", got, want)
	}

	// ACT/360 and ACT/365F
	got360, _ := YearFraction(ACT360, s, e, calendar.Date{}, calendar.Date{}, 0)
	if math.Abs(got360-365.0/360.0) > 1e-14 {
		t.Fatalf("ACT/360 got %v, want %v", got360, 365.0/360.0)
	}
	got365, _ := YearFraction(ACT365F, s, e, calendar.Date{}, calendar.Date{}, 0)
	if math.Abs(got365-1.0) > 1e-14 {
		t.Fatalf("ACT/365F got %v, want 1.0", got365)
	}

	// 30/360 US vs 30E/360 on Jan 30 -> Mar 31
	jan30 := calendar.MustDate(2025, time.January, 30)
	mar31 := calendar.MustDate(2025, time.March, 31)
	us, _ := YearFraction(Thirty360US, jan30, mar31, calendar.Date{}, calendar.Date{}, 0)
	eu, _ := YearFraction(ThirtyE360, jan30, mar31, calendar.Date{}, calendar.Date{}, 0)
	// US: d1=30, d2=30 (because d1==30) => 60/360
	// Euro: d1=30, d2=30 => 60/360. Now test Jan 29 -> Mar 31:
	jan29 := calendar.MustDate(2025, time.January, 29)
	us2, _ := YearFraction(Thirty360US, jan29, mar31, calendar.Date{}, calendar.Date{}, 0)
	eu2, _ := YearFraction(ThirtyE360, jan29, mar31, calendar.Date{}, calendar.Date{}, 0)
	// US: d1=29, d2=31 => (60 + 2)/360 = 62/360
	// Euro: d1=29, d2=30 => (60 + 1)/360 = 61/360
	if math.Abs(us-60.0/360.0) > 1e-14 || math.Abs(eu-60.0/360.0) > 1e-14 {
		t.Fatalf("Jan30-Mar31 mismatch: us=%v eu=%v", us, eu)
	}
	if math.Abs(us2-62.0/360.0) > 1e-14 || math.Abs(eu2-61.0/360.0) > 1e-14 {
		t.Fatalf("Jan29-Mar31 mismatch: us2=%v eu2=%v", us2, eu2)
	}
}

func TestICMARule251RegularAndStubs(t *testing.T) {
	// Regular semi-annual period: 2024-02-01 to 2024-08-01
	refS := calendar.MustDate(2024, time.February, 1)
	refE := calendar.MustDate(2024, time.August, 1)
	reg, err := YearFraction(ACTACT_ICMA, refS, refE, refS, refE, 2)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(reg-0.5) > 1e-14 {
		t.Fatalf("ICMA regular period = %v, want 0.5", reg)
	}

	// Long front stub: 2023-11-01 to 2024-08-01 (3m notional + 6m full)
	// Notional periods anchored at 2024-08-01: [2023-08-01, 2024-02-01) (184 days) and [2024-02-01, 2024-08-01) (182 days).
	// Overlap in first notional: 2023-11-01 to 2024-02-01 = 92 days -> 92 / (2 * 184) = 0.25.
	// Overlap in second notional: 0.5. Total = 0.75.
	longStart := calendar.MustDate(2023, time.November, 1)
	gotLong, err := YearFraction(ACTACT_ICMA, longStart, refE, refS, refE, 2)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(gotLong-0.75) > 1e-14 {
		t.Fatalf("ICMA long stub = %.15f, want 0.75", gotLong)
	}

	// Missing ref period must fail explicitly.
	if _, err := YearFraction(ACTACT_ICMA, refS, refE, calendar.Date{}, calendar.Date{}, 2); err == nil {
		t.Fatal("expected error for missing ICMA reference period")
	}
}
