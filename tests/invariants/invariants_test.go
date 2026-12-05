package invariants_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/elasticity"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/report"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

func buildRandomBonds(seed int64, count int) []instrument.Bond {
	rng := rand.New(rand.NewSource(seed))
	convs := []daycount.Convention{
		daycount.ACTACT_ISDA,
		daycount.ACTACT_ICMA,
		daycount.ACT360,
		daycount.ACT365F,
		daycount.Thirty360US,
		daycount.ThirtyE360,
	}
	freqs := []int{1, 2, 4, 12}
	bonds := make([]instrument.Bond, count)
	for i := 0; i < count; i++ {
		freq := freqs[rng.Intn(len(freqs))]
		years := 1 + rng.Intn(25)
		issue := calendar.MustDate(2024, time.Month(1+rng.Intn(12)), 1+rng.Intn(28))
		mat := issue.AddMonths(12*years, false)
		y := -0.04 + rng.Float64()*0.30
		exDiv := 0
		if rng.Intn(4) == 0 {
			exDiv = 7
		}
		bonds[i] = instrument.Bond{
			ID:              fmt.Sprintf("INV-%04d", i),
			Type:            instrument.Fixed,
			FaceValue:       100.0 * float64(1+rng.Intn(10)),
			IssueDate:       issue,
			MaturityDate:    mat,
			CouponRate:      0.01 + rng.Float64()*0.12,
			Frequency:       freq,
			DayCount:        convs[rng.Intn(len(convs))],
			BusinessDayConv: calendar.ModifiedFollowing,
			ExDividendDays:  exDiv,
			Quote:           &instrument.MarketQuote{Yield: &y},
		}
	}
	return bonds
}

func TestAccountingIdentityAndMonotonicityAndConvexity(t *testing.T) {
	bonds := buildRandomBonds(20261204, 150)
	rng := rand.New(rand.NewSource(99))

	for i := range bonds {
		b := &bonds[i]
		flows, err := schedule.Generate(b, nil, nil)
		if err != nil {
			t.Fatalf("schedule(%s): %v", b.ID, err)
		}
		// Pick random settlement strictly before maturity
		totalDays := b.MaturityDate.DaysSince(b.IssueDate)
		settle := b.IssueDate.AddDays(rng.Intn(totalDays - 1))

		y1 := -0.04 + rng.Float64()*0.40
		y2 := y1 + 0.005 + rng.Float64()*0.10

		r1, err := pricer.PriceFromYield(b, flows, settle, y1)
		if err != nil {
			t.Fatalf("PriceFromYield(%s, y1): %v", b.ID, err)
		}
		r2, err := pricer.PriceFromYield(b, flows, settle, y2)
		if err != nil {
			t.Fatalf("PriceFromYield(%s, y2): %v", b.ID, err)
		}

		// 1. Accounting Identity: |P_dirty - (P_clean + AI)| <= 1e-10
		if math.Abs(r1.DirtyPrice-(r1.CleanPrice+r1.AccruedInterest)) > 1e-10 {
			t.Fatalf("%s accounting identity violated: dirty=%v clean+AI=%v", b.ID, r1.DirtyPrice, r1.CleanPrice+r1.AccruedInterest)
		}
		// 1b. Accrued Interest Sign Invariant (carving out ex-dividend window)
		if r1.IsExDividend {
			if r1.AccruedInterest > 0 {
				t.Fatalf("%s ex-dividend AI must be <= 0, got %v", b.ID, r1.AccruedInterest)
			}
		} else {
			if r1.AccruedInterest < 0 {
				t.Fatalf("%s cum-dividend AI must be >= 0, got %v", b.ID, r1.AccruedInterest)
			}
		}

		// 2. Strict Monotonicity: y1 < y2 => P(y1) > P(y2)
		if r1.DirtyPrice <= r2.DirtyPrice {
			t.Fatalf("%s monotonicity violated: P(%v)=%v <= P(%v)=%v", b.ID, y1, r1.DirtyPrice, y2, r2.DirtyPrice)
		}

		// 3. Positive Convexity (finite-difference second derivative > 0)
		dy := 1e-4
		rUp, _ := pricer.PriceFromYield(b, flows, settle, y1+dy)
		rDn, _ := pricer.PriceFromYield(b, flows, settle, y1-dy)
		fdConv := (rUp.DirtyPrice + rDn.DirtyPrice - 2.0*r1.DirtyPrice) / (dy * dy)
		if fdConv <= 0 {
			t.Fatalf("%s positive convexity violated: fdConv=%v", b.ID, fdConv)
		}

		// 4. YTM Round-Trip Parity: |y - YTM(P(y))| <= 1e-10
		ySolved, _, err := pricer.SolveYTM(b, flows, settle, r1.CleanPrice)
		if err != nil {
			t.Fatalf("%s SolveYTM(%v): %v", b.ID, y1, err)
		}
		if math.Abs(y1-ySolved) > 1e-10 {
			t.Fatalf("%s YTM round-trip violated: y=%v solved=%v", b.ID, y1, ySolved)
		}
	}
}

func TestParBondIdentityAcrossFrequencies(t *testing.T) {
	for _, freq := range []int{1, 2, 4, 12} {
		c := 0.065
		b := &instrument.Bond{
			ID:              fmt.Sprintf("PAR-F%d", freq),
			Type:            instrument.Fixed,
			FaceValue:       1000.0,
			IssueDate:       calendar.MustDate(2024, time.January, 15),
			MaturityDate:    calendar.MustDate(2030, time.January, 15),
			CouponRate:      c,
			Frequency:       freq,
			DayCount:        daycount.ACTACT_ICMA,
			BusinessDayConv: calendar.Unadjusted,
		}
		flows, err := schedule.Generate(b, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Check on every coupon payment date prior to maturity
		for k := 0; k < len(flows)-1; k++ {
			settle := flows[k].AccrualEnd
			res, err := pricer.PriceFromYield(b, flows, settle, c)
			if err != nil {
				t.Fatal(err)
			}
			if res.AccruedInterest != 0 {
				t.Fatalf("freq=%d period=%d AI=%v, want 0", freq, k, res.AccruedInterest)
			}
			if math.Abs(res.CleanPrice-b.FaceValue) > 1e-10 {
				t.Fatalf("freq=%d period=%d CleanPrice=%v, want %v", freq, k, res.CleanPrice, b.FaceValue)
			}
		}
	}
}

func TestElasticityChainRuleAndSupplyMonotonicity(t *testing.T) {
	b := &instrument.Bond{
		ID:              "ELAST-INV",
		Type:            instrument.Fixed,
		FaceValue:       100.0,
		IssueDate:       calendar.MustDate(2025, time.January, 15),
		MaturityDate:    calendar.MustDate(2035, time.January, 15),
		CouponRate:      0.07,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
	}
	flows, _ := schedule.Generate(b, nil, nil)
	settle := calendar.MustDate(2025, time.April, 15)
	y := 0.072
	pRes, _ := pricer.PriceFromYield(b, flows, settle, y)

	models := []elasticity.DemandCurve{
		elasticity.ConstantElasticity{A: 1e6, Epsilon: 1.6},
		elasticity.Linear{Alpha: 2000, Beta: 12.0},
		elasticity.Logistic{QMax: 1000, Steepness: 0.2, MidPrice: 100.0},
	}

	for _, dc := range models {
		// D_mod = -(1/P_dirty)*(dP_dirty/dy), so chain rule Ey = -Ed * D_mod * y holds on dirty price.
		dirtyPer100 := (pRes.DirtyPrice / b.FaceValue) * 100.0
		ed, err := elasticity.PriceElasticity(dc, dirtyPer100)
		if err != nil {
			t.Fatal(err)
		}
		eyAnalytical := elasticity.YieldElasticity(ed, pRes.ModifiedDuration, y)

		// Numerical finite difference dQ(P_dirty)/dy * (y/Q)
		dy := 1e-6
		rUp, _ := pricer.PriceFromYield(b, flows, settle, y+dy)
		rDn, _ := pricer.PriceFromYield(b, flows, settle, y-dy)
		q0 := dc.DemandAt(dirtyPer100)
		qUp := dc.DemandAt((rUp.DirtyPrice / b.FaceValue) * 100.0)
		qDn := dc.DemandAt((rDn.DirtyPrice / b.FaceValue) * 100.0)
		eyNum := ((qUp - qDn) / (2.0 * dy)) * (y / q0)

		if math.Abs(eyAnalytical-eyNum) > 1e-5 {
			t.Fatalf("%s Ey mismatch: analytical=%v numerical=%v", dc.ModelName(), eyAnalytical, eyNum)
		}

		// Supply increase lowers clearing price: P*(S + dS) <= P*(S)
		s1 := q0 * 0.8
		s2 := s1 * 1.10
		p1, err := elasticity.ClearingPrice(dc, s1, 10.0, 300.0)
		if err != nil {
			t.Fatal(err)
		}
		p2, err := elasticity.ClearingPrice(dc, s2, 10.0, 300.0)
		if err != nil {
			t.Fatal(err)
		}
		if p2 > p1 {
			t.Fatalf("%s supply increase raised clearing price: p1=%v p2=%v", dc.ModelName(), p1, p2)
		}
	}
}

func TestConcurrencyDeterminismSHA256(t *testing.T) {
	bonds := buildRandomBonds(777, 250)
	jobs := make([]engine.Job, len(bonds))
	settle := calendar.MustDate(2025, time.June, 15)
	for i := range bonds {
		jobs[i] = engine.Job{Index: i, Bond: bonds[i], Settlement: settle}
	}

	hashForWorkers := func(w int) [32]byte {
		out := engine.Run(context.Background(), jobs, nil, w)
		// Zero timing fields before hashing deterministic valuation output
		out.Summary.TotalElapsedMs = 0
		out.Summary.ThroughputBPS = 0
		out.Summary.P50Micros = 0
		out.Summary.P95Micros = 0
		out.Summary.P99Micros = 0
		out.Summary.P999Micros = 0
		out.Summary.Workers = 0
		for i := range out.Results {
			out.Results[i].DurationNs = 0
		}
		var buf bytes.Buffer
		if err := report.WriteJSON(&buf, out); err != nil {
			t.Fatalf("WriteJSON(w=%d): %v", w, err)
		}
		return sha256.Sum256(buf.Bytes())
	}

	baseHash := hashForWorkers(1)
	for _, w := range []int{2, 4, 8, 16} {
		h := hashForWorkers(w)
		if h != baseHash {
			t.Fatalf("SHA-256 determinism mismatch between workers=1 and workers=%d", w)
		}
	}
}
