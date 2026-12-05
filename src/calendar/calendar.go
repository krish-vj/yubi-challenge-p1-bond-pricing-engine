// Package calendar implements allocation-free Gregorian/Julian date arithmetic,
// O(1) bitset-backed holiday calendars, business-day adjustment rules, and EOM sticky rolling.
package calendar

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var (
	ErrInvalidDate         = errors.New("calendar: invalid Gregorian date")
	ErrInvalidConvention   = errors.New("calendar: unsupported business-day convention")
	ErrNoBusinessDayFound  = errors.New("calendar: no business day found within search window")
	ErrCalendarNotFound    = errors.New("calendar: calendar not found")
	ErrInvalidCalendarJSON = errors.New("calendar: invalid holiday JSON payload")
)

// Date is a timezone-free, stack-allocated Gregorian calendar date.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// IsLeapYear reports whether year is a Gregorian leap year.
func IsLeapYear(year int) bool {
	return year%4 == 0 && (year%100 != 0 || year%400 == 0)
}

// DaysInMonth returns the number of days in (year, month).
func DaysInMonth(year int, month time.Month) int {
	switch month {
	case time.January, time.March, time.May, time.July, time.August, time.October, time.December:
		return 31
	case time.April, time.June, time.September, time.November:
		return 30
	case time.February:
		if IsLeapYear(year) {
			return 29
		}
		return 28
	default:
		return 0
	}
}

// NewDate validates and constructs a Date.
func NewDate(year int, month time.Month, day int) (Date, error) {
	if year < 1 || year > 9999 || month < time.January || month > time.December {
		return Date{}, ErrInvalidDate
	}
	dim := DaysInMonth(year, month)
	if day < 1 || day > dim {
		return Date{}, ErrInvalidDate
	}
	return Date{Year: year, Month: month, Day: day}, nil
}

// MustDate constructs a Date or panics (intended for static test constants).
func MustDate(year int, month time.Month, day int) Date {
	d, err := NewDate(year, month, day)
	if err != nil {
		panic(err)
	}
	return d
}

// ParseDate parses a "YYYY-MM-DD" date string without heap allocations.
func ParseDate(s string) (Date, error) {
	s = strings.TrimSpace(s)
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return Date{}, fmt.Errorf("%w: %q", ErrInvalidDate, s)
	}
	y, ok1 := parseDigits(s[0:4])
	m, ok2 := parseDigits(s[5:7])
	d, ok3 := parseDigits(s[8:10])
	if !ok1 || !ok2 || !ok3 {
		return Date{}, fmt.Errorf("%w: %q", ErrInvalidDate, s)
	}
	return NewDate(y, time.Month(m), d)
}

func parseDigits(s string) (int, bool) {
	val := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		val = val*10 + int(c-'0')
	}
	return val, true
}

// IsZero reports whether d is the zero Date.
func (d Date) IsZero() bool {
	return d.Year == 0 && d.Month == 0 && d.Day == 0
}

// String formats d as YYYY-MM-DD.
func (d Date) String() string {
	return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day)
}

// MarshalJSON encodes Date as a "YYYY-MM-DD" JSON string.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte(`""`), nil
	}
	return json.Marshal(d.String())
}

// UnmarshalJSON decodes a "YYYY-MM-DD" JSON string into Date.
func (d *Date) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if strings.TrimSpace(s) == "" {
		*d = Date{}
		return nil
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// ToJDN converts d to the proleptic Gregorian Julian Day Number using integer arithmetic
// (Fliegel & Van Flandern / Richards algorithm).
func (d Date) ToJDN() int {
	y := d.Year
	m := int(d.Month)
	day := d.Day
	a := (14 - m) / 12
	y2 := y + 4800 - a
	m2 := m + 12*a - 3
	return day + (153*m2+2)/5 + 365*y2 + y2/4 - y2/100 + y2/400 - 32045
}

// FromJDN converts a Julian Day Number back to a Gregorian Date.
func FromJDN(jdn int) Date {
	a := jdn + 32044
	b := (4*a + 3) / 146097
	c := a - (146097*b)/4
	d := (4*c + 3) / 1461
	e := c - (1461*d)/4
	m := (5*e + 2) / 153
	day := e - (153*m+2)/5 + 1
	month := m + 3 - 12*(m/10)
	year := 100*b + d - 4800 + (m / 10)
	return Date{Year: year, Month: time.Month(month), Day: day}
}

// Compare returns -1 if d < other, 0 if d == other, +1 if d > other.
func (d Date) Compare(other Date) int {
	if d.Year != other.Year {
		if d.Year < other.Year {
			return -1
		}
		return 1
	}
	if d.Month != other.Month {
		if d.Month < other.Month {
			return -1
		}
		return 1
	}
	if d.Day != other.Day {
		if d.Day < other.Day {
			return -1
		}
		return 1
	}
	return 0
}

// Before reports whether d is strictly before other.
func (d Date) Before(other Date) bool { return d.Compare(other) < 0 }

// After reports whether d is strictly after other.
func (d Date) After(other Date) bool { return d.Compare(other) > 0 }

// Equal reports whether d == other.
func (d Date) Equal(other Date) bool { return d.Compare(other) == 0 }

// DaysSince returns d - other in exact calendar days.
func (d Date) DaysSince(other Date) int {
	return d.ToJDN() - other.ToJDN()
}

// AddDays returns d shifted by n calendar days (positive or negative).
func (d Date) AddDays(n int) Date {
	return FromJDN(d.ToJDN() + n)
}

// Weekday returns the day of the week (Sunday=0 .. Saturday=6).
func (d Date) Weekday() time.Weekday {
	// JDN 0 (Nov 24, -4713) was Monday; (JDN + 1) % 7 maps Sunday=0.
	w := (d.ToJDN() + 1) % 7
	if w < 0 {
		w += 7
	}
	return time.Weekday(w)
}

// IsEndOfMonth reports whether d is the last calendar day of its month.
func (d Date) IsEndOfMonth() bool {
	return d.Day == DaysInMonth(d.Year, d.Month)
}

// AddMonths adds n months (positive or negative). If eom is true and d is at
// end-of-month, the returned date sticks to the last day of the target month.
func (d Date) AddMonths(n int, eom bool) Date {
	totalMonths := d.Year*12 + (int(d.Month) - 1) + n
	year := totalMonths / 12
	rem := totalMonths % 12
	if rem < 0 {
		rem += 12
		year--
	}
	month := time.Month(rem + 1)
	maxDay := DaysInMonth(year, month)
	day := d.Day
	if (eom && d.IsEndOfMonth()) || day > maxDay {
		day = maxDay
	}
	return Date{Year: year, Month: month, Day: day}
}

// Convention specifies business-day rolling rules.
type Convention uint8

const (
	Unadjusted Convention = iota
	Following
	ModifiedFollowing
	Preceding
	ModifiedPreceding
)

// String returns the canonical convention name.
func (c Convention) String() string {
	switch c {
	case Unadjusted:
		return "Unadjusted"
	case Following:
		return "Following"
	case ModifiedFollowing:
		return "ModifiedFollowing"
	case Preceding:
		return "Preceding"
	case ModifiedPreceding:
		return "ModifiedPreceding"
	default:
		return "Unknown"
	}
}

// ParseConvention parses a business-day convention string (case/separator tolerant).
func ParseConvention(s string) (Convention, error) {
	norm := strings.ToUpper(strings.TrimSpace(s))
	norm = strings.ReplaceAll(norm, "_", "")
	norm = strings.ReplaceAll(norm, "-", "")
	norm = strings.ReplaceAll(norm, " ", "")
	switch norm {
	case "", "UNADJUSTED", "NONE":
		return Unadjusted, nil
	case "FOLLOWING", "F":
		return Following, nil
	case "MODIFIEDFOLLOWING", "MODFOLLOWING", "MF":
		return ModifiedFollowing, nil
	case "PRECEDING", "P":
		return Preceding, nil
	case "MODIFIEDPRECEDING", "MODPRECEDING", "MP":
		return ModifiedPreceding, nil
	default:
		return Unadjusted, fmt.Errorf("%w: %q", ErrInvalidConvention, s)
	}
}

// MarshalJSON encodes Convention as a string.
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

const maxSearchDays = 3660

// Calendar stores weekend rules and an O(1) bitset of market holidays.
// Instances are immutable after construction and safe for concurrent reads.
type Calendar struct {
	Name        string
	weekendMask [7]bool
	holidays    []int
	minJDN      int
	maxJDN      int
	bitset      []uint64
}

// NewCalendar builds an immutable Calendar with the provided holidays and optional weekend days
// (defaults to Saturday and Sunday if none are provided).
func NewCalendar(name string, holidayDates []Date, weekendDays ...time.Weekday) *Calendar {
	cal := &Calendar{Name: name}
	if len(weekendDays) == 0 {
		cal.weekendMask[time.Saturday] = true
		cal.weekendMask[time.Sunday] = true
	} else {
		for _, w := range weekendDays {
			cal.weekendMask[w] = true
		}
	}
	if len(holidayDates) == 0 {
		return cal
	}

	jdns := make([]int, 0, len(holidayDates))
	for _, d := range holidayDates {
		if !d.IsZero() {
			jdns = append(jdns, d.ToJDN())
		}
	}
	if len(jdns) == 0 {
		return cal
	}
	sort.Ints(jdns)
	// Deduplicate
	unique := jdns[:0]
	for _, j := range jdns {
		if len(unique) == 0 || unique[len(unique)-1] != j {
			unique = append(unique, j)
		}
	}
	cal.holidays = unique
	cal.minJDN = unique[0]
	cal.maxJDN = unique[len(unique)-1]
	span := cal.maxJDN - cal.minJDN + 1
	// Guard against absurd spans (> 400 years = ~146k days = ~2.3k uint64 words)
	if span <= 200_000 {
		words := (span + 63) / 64
		cal.bitset = make([]uint64, words)
		for _, j := range unique {
			off := j - cal.minJDN
			cal.bitset[off>>6] |= 1 << uint(off&63)
		}
	}
	return cal
}

// WeekendOnlyCalendar returns a calendar with standard Sat/Sun weekends and no holidays.
func WeekendOnlyCalendar() *Calendar {
	return NewCalendar("WEEKEND_ONLY", nil)
}

// IsWeekend reports whether d falls on a configured weekend day.
func (c *Calendar) IsWeekend(d Date) bool {
	return c.weekendMask[d.Weekday()]
}

// IsHoliday reports whether d is an explicit holiday in O(1) via the bitset.
func (c *Calendar) IsHoliday(d Date) bool {
	if len(c.holidays) == 0 {
		return false
	}
	jdn := d.ToJDN()
	if jdn < c.minJDN || jdn > c.maxJDN {
		return false
	}
	if c.bitset != nil {
		off := jdn - c.minJDN
		return (c.bitset[off>>6] & (1 << uint(off&63))) != 0
	}
	idx := sort.SearchInts(c.holidays, jdn)
	return idx < len(c.holidays) && c.holidays[idx] == jdn
}

// IsBusinessDay reports whether d is neither a weekend nor a holiday.
func (c *Calendar) IsBusinessDay(d Date) bool {
	return !c.IsWeekend(d) && !c.IsHoliday(d)
}

// Adjust rolls d to a business day according to conv.
func (c *Calendar) Adjust(d Date, conv Convention) Date {
	if conv == Unadjusted || c == nil || c.IsBusinessDay(d) {
		return d
	}
	switch conv {
	case Following:
		return c.stepUntilBusinessDay(d, 1)
	case ModifiedFollowing:
		adj := c.stepUntilBusinessDay(d, 1)
		if adj.Month != d.Month {
			return c.stepUntilBusinessDay(d, -1)
		}
		return adj
	case Preceding:
		return c.stepUntilBusinessDay(d, -1)
	case ModifiedPreceding:
		adj := c.stepUntilBusinessDay(d, -1)
		if adj.Month != d.Month {
			return c.stepUntilBusinessDay(d, 1)
		}
		return adj
	default:
		return d
	}
}

func (c *Calendar) stepUntilBusinessDay(d Date, dir int) Date {
	cur := d
	for i := 0; i < maxSearchDays; i++ {
		if c.IsBusinessDay(cur) {
			return cur
		}
		cur = cur.AddDays(dir)
	}
	return d
}

// AdvanceBusinessDays shifts d by n business days (positive or negative).
func (c *Calendar) AdvanceBusinessDays(d Date, n int) (Date, error) {
	if n == 0 {
		return d, nil
	}
	if c == nil {
		return d.AddDays(n), nil
	}
	dir := 1
	remaining := n
	if n < 0 {
		dir = -1
		remaining = -n
	}
	cur := d
	steps := 0
	for remaining > 0 {
		cur = cur.AddDays(dir)
		steps++
		if steps > maxSearchDays {
			return Date{}, ErrNoBusinessDayFound
		}
		if c.IsBusinessDay(cur) {
			remaining--
		}
	}
	return cur, nil
}

// holidayJSONFile represents the pluggable holiday calendar JSON schema.
type holidayJSONFile struct {
	Calendars map[string]struct {
		WeekendDays []string `json:"weekend_days"`
		Holidays    []string `json:"holidays"`
	} `json:"calendars"`
}

// Registry stores named immutable calendars for fast concurrent lookup.
type Registry struct {
	calendars map[string]*Calendar
}

// NewRegistry creates a Registry pre-populated with WEEKEND_ONLY and NONE.
func NewRegistry() *Registry {
	return &Registry{
		calendars: map[string]*Calendar{
			"WEEKEND_ONLY": WeekendOnlyCalendar(),
			"NONE":         NewCalendar("NONE", nil, []time.Weekday{}...),
		},
	}
}

// Register adds or replaces a calendar by upper-cased name.
func (r *Registry) Register(cal *Calendar) {
	if cal == nil {
		return
	}
	r.calendars[strings.ToUpper(strings.TrimSpace(cal.Name))] = cal
}

// Get returns a calendar by name, or falls back to WEEKEND_ONLY if name is empty.
func (r *Registry) Get(name string) (*Calendar, error) {
	key := strings.ToUpper(strings.TrimSpace(name))
	if key == "" {
		return r.calendars["WEEKEND_ONLY"], nil
	}
	cal, ok := r.calendars[key]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrCalendarNotFound, name)
	}
	return cal, nil
}

// GetOrDefault returns the named calendar if present, otherwise WEEKEND_ONLY.
func (r *Registry) GetOrDefault(name string) *Calendar {
	cal, err := r.Get(name)
	if err != nil {
		return r.calendars["WEEKEND_ONLY"]
	}
	return cal
}

// LoadJSON parses a holiday JSON document and registers all defined calendars.
func (r *Registry) LoadJSON(data []byte) error {
	var parsed holidayJSONFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidCalendarJSON, err)
	}
	if len(parsed.Calendars) == 0 {
		return fmt.Errorf("%w: missing calendars map", ErrInvalidCalendarJSON)
	}
	for name, spec := range parsed.Calendars {
		dates := make([]Date, 0, len(spec.Holidays))
		for _, ds := range spec.Holidays {
			d, err := ParseDate(ds)
			if err != nil {
				return fmt.Errorf("%w (%s): %v", ErrInvalidCalendarJSON, name, err)
			}
			dates = append(dates, d)
		}
		var weekends []time.Weekday
		for _, ws := range spec.WeekendDays {
			wd, ok := parseWeekday(ws)
			if !ok {
				return fmt.Errorf("%w (%s): invalid weekday %q", ErrInvalidCalendarJSON, name, ws)
			}
			weekends = append(weekends, wd)
		}
		// Keep explicit empty weekend_days if specified, vs nil default Sat/Sun.
		if spec.WeekendDays != nil && len(spec.WeekendDays) == 0 {
			cal := NewCalendar(name, dates)
			cal.weekendMask = [7]bool{}
			r.Register(cal)
		} else {
			r.Register(NewCalendar(name, dates, weekends...))
		}
	}
	return nil
}

func parseWeekday(s string) (time.Weekday, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "SUN", "SUNDAY":
		return time.Sunday, true
	case "MON", "MONDAY":
		return time.Monday, true
	case "TUE", "TUESDAY":
		return time.Tuesday, true
	case "WED", "WEDNESDAY":
		return time.Wednesday, true
	case "THU", "THURSDAY":
		return time.Thursday, true
	case "FRI", "FRIDAY":
		return time.Friday, true
	case "SAT", "SATURDAY":
		return time.Saturday, true
	default:
		return time.Sunday, false
	}
}
