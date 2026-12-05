package engine

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
)

func makeSyntheticJobs(n int, includeBad bool) []Job {
	jobs := make([]Job, n)
	settle := calendar.MustDate(2025, time.March, 15)
	for i := 0; i < n; i++ {
		y := 0.05 + float64(i%50)*0.001
		face := 1000.0
		if includeBad && i == n/2 {
			face = -100 // corrupt bond
		}
		jobs[i] = Job{
			Index:      i,
			Settlement: settle,
			Bond: instrument.Bond{
				ID:              fmt.Sprintf("SYNTH-%05d", i),
				Type:            instrument.Fixed,
				FaceValue:       face,
				IssueDate:       calendar.MustDate(2024, time.January, 15),
				MaturityDate:    calendar.MustDate(2029+i%10, time.January, 15),
				CouponRate:      0.065,
				Frequency:       2,
				DayCount:        daycount.ACTACT_ICMA,
				BusinessDayConv: calendar.ModifiedFollowing,
				Quote:           &instrument.MarketQuote{Yield: &y},
			},
		}
	}
	return jobs
}

func TestDeterminismAndErrorIsolation(t *testing.T) {
	jobs := makeSyntheticJobs(500, true)
	reg := calendar.NewRegistry()

	out1 := Run(context.Background(), jobs, reg, 1)
	out8 := Run(context.Background(), jobs, reg, 8)

	if out1.Summary.ErrorCount != 1 || out8.Summary.ErrorCount != 1 {
		t.Fatalf("expected exactly 1 isolated error, got w1=%d w8=%d", out1.Summary.ErrorCount, out8.Summary.ErrorCount)
	}
	if out1.Summary.SuccessCount != 499 || out8.Summary.SuccessCount != 499 {
		t.Fatalf("expected 499 successes, got w1=%d w8=%d", out1.Summary.SuccessCount, out8.Summary.SuccessCount)
	}

	for i := range out1.Results {
		r1, r8 := out1.Results[i], out8.Results[i]
		if r1.Index != i || r8.Index != i || r1.BondID != r8.BondID {
			t.Fatalf("ordering mismatch at %d", i)
		}
		if (r1.Err == nil) != (r8.Err == nil) {
			t.Fatalf("error mismatch at %d", i)
		}
		if r1.Price != nil {
			if math.Float64bits(r1.Price.CleanPrice) != math.Float64bits(r8.Price.CleanPrice) ||
				math.Float64bits(r1.Price.ModifiedDuration) != math.Float64bits(r8.Price.ModifiedDuration) {
				t.Fatalf("non-deterministic bit output at %d", i)
			}
		}
	}
}

func TestContextCancellation(t *testing.T) {
	jobs := makeSyntheticJobs(2000, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := Run(ctx, jobs, nil, 4)
	if out.Summary.ErrorCount != len(jobs) {
		t.Fatalf("expected all %d jobs cancelled, got errors=%d", len(jobs), out.Summary.ErrorCount)
	}
}

func TestConcurrent10kBatchRace(t *testing.T) {
	jobs := makeSyntheticJobs(10_000, false)
	out := Run(context.Background(), jobs, nil, 8)
	if out.Summary.SuccessCount != 10_000 || out.Summary.ErrorCount != 0 {
		t.Fatalf("expected 10,000 successes, got ok=%d err=%d", out.Summary.SuccessCount, out.Summary.ErrorCount)
	}
}
