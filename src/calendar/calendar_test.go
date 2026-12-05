package calendar

import (
	"testing"
	"time"
)

func TestDateJDNAndLeapYears(t *testing.T) {
	if IsLeapYear(1900) || IsLeapYear(2100) || !IsLeapYear(2000) || !IsLeapYear(2024) {
		t.Fatal("leap year check failed")
	}

	// Feb 28 -> Feb 29 -> Mar 1 in 2024
	d := MustDate(2024, time.February, 28)
	d1 := d.AddDays(1)
	if !d1.Equal(MustDate(2024, time.February, 29)) {
		t.Fatalf("expected 2024-02-29, got %s", d1)
	}
	d2 := d1.AddDays(1)
	if !d2.Equal(MustDate(2024, time.March, 1)) {
		t.Fatalf("expected 2024-03-01, got %s", d2)
	}
	if d2.DaysSince(d) != 2 {
		t.Fatalf("DaysSince = %d, want 2", d2.DaysSince(d))
	}

	// Non-leap 2025: Feb 28 + 1 day = Mar 1
	d25 := MustDate(2025, time.February, 28).AddDays(1)
	if !d25.Equal(MustDate(2025, time.March, 1)) {
		t.Fatalf("expected 2025-03-01, got %s", d25)
	}

	// JDN round-trip across 50 years
	cur := MustDate(2000, time.January, 1)
	for i := 0; i < 18262; i++ {
		rt := FromJDN(cur.ToJDN())
		if !rt.Equal(cur) {
			t.Fatalf("JDN round-trip failed on %s: got %s", cur, rt)
		}
		cur = cur.AddDays(1)
	}
}

func TestEOMStickyRolling(t *testing.T) {
	jan31 := MustDate(2024, time.January, 31)
	feb := jan31.AddMonths(1, true)
	if !feb.Equal(MustDate(2024, time.February, 29)) {
		t.Fatalf("got %s, want 2024-02-29", feb)
	}
	mar := feb.AddMonths(1, true)
	if !mar.Equal(MustDate(2024, time.March, 31)) {
		t.Fatalf("got %s, want 2024-03-31", mar)
	}

	// Without EOM sticky: Feb 29 + 1 month -> Mar 29
	marNonEOM := feb.AddMonths(1, false)
	if !marNonEOM.Equal(MustDate(2024, time.March, 29)) {
		t.Fatalf("got %s, want 2024-03-29", marNonEOM)
	}
}

func TestModifiedFollowingMonthCrossing(t *testing.T) {
	// 2025-08-31 is Sunday. Following is 2025-09-01 (next month).
	// ModifiedFollowing must roll back to Friday 2025-08-29.
	cal := WeekendOnlyCalendar()
	aug31 := MustDate(2025, time.August, 31)
	if aug31.Weekday() != time.Sunday {
		t.Fatalf("expected Sunday, got %v", aug31.Weekday())
	}
	if got := cal.Adjust(aug31, Following); !got.Equal(MustDate(2025, time.September, 1)) {
		t.Fatalf("Following got %s, want 2025-09-01", got)
	}
	if got := cal.Adjust(aug31, ModifiedFollowing); !got.Equal(MustDate(2025, time.August, 29)) {
		t.Fatalf("ModifiedFollowing got %s, want 2025-08-29", got)
	}
}

func TestConsecutiveHolidaysAndBitsetLookup(t *testing.T) {
	// Friday May 1, Monday May 4, Tuesday May 5 2026 are holidays; Sat/Sun weekend.
	holidays := []Date{
		MustDate(2026, time.May, 1),
		MustDate(2026, time.May, 4),
		MustDate(2026, time.May, 5),
	}
	cal := NewCalendar("TEST", holidays)

	// Adjusting May 1 (Fri) with Following should skip Sat, Sun, Mon, Tue -> Wed May 6.
	if got := cal.Adjust(MustDate(2026, time.May, 1), Following); !got.Equal(MustDate(2026, time.May, 6)) {
		t.Fatalf("got %s, want 2026-05-06", got)
	}

	// Out-of-range holiday check must return false safely.
	if cal.IsHoliday(MustDate(1990, time.January, 1)) {
		t.Fatal("unexpected holiday before minJDN")
	}
	if cal.IsHoliday(MustDate(2050, time.January, 1)) {
		t.Fatal("unexpected holiday after maxJDN")
	}
}

func TestRegistryJSONAndFallback(t *testing.T) {
	reg := NewRegistry()
	payload := []byte(`{
		"calendars": {
			"RBI-MUMBAI": {
				"holidays": ["2026-01-26", "2026-08-15", "2026-10-02"]
			}
		}
	}`)
	if err := reg.LoadJSON(payload); err != nil {
		t.Fatalf("LoadJSON failed: %v", err)
	}
	cal, err := reg.Get("rbi-mumbai")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !cal.IsHoliday(MustDate(2026, time.January, 26)) {
		t.Fatal("expected 2026-01-26 to be holiday")
	}
	if _, err := reg.Get("UNKNOWN-CAL"); err == nil {
		t.Fatal("expected error for unknown calendar")
	}
	if fb := reg.GetOrDefault("UNKNOWN-CAL"); fb == nil || fb.Name != "WEEKEND_ONLY" {
		t.Fatal("expected WEEKEND_ONLY fallback")
	}
}
