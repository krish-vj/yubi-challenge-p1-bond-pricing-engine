package benchmarks_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/elasticity"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

func sampleBenchBond() *instrument.Bond {
	return &instrument.Bond{
		ID:              "BENCH-10Y",
		Type:            instrument.Fixed,
		FaceValue:       1000,
		IssueDate:       calendar.MustDate(2024, time.January, 15),
		MaturityDate:    calendar.MustDate(2034, time.January, 15),
		CouponRate:      0.0725,
		Frequency:       2,
		DayCount:        daycount.ACTACT_ICMA,
		BusinessDayConv: calendar.Unadjusted,
	}
}

func sampleBenchCurve() *curve.Curve {
	c, _ := curve.New("BENCH-CRV", calendar.Date{}, curve.Continuous, curve.LogLinearDiscount,
		[]float64{0.5, 1, 2, 5, 10}, []float64{0.060, 0.062, 0.065, 0.068, 0.071})
	return c
}

func TestBenchmarkHelpersSmoke(t *testing.T) {
	jobs := makeBatchJobs(25)
	out := engine.Run(context.Background(), jobs, calendar.NewRegistry(), 2)
	if out.Summary.SuccessCount != 25 || out.Summary.ErrorCount != 0 {
		t.Fatalf("unexpected smoke failure: %+v", out.Summary)
	}
}

func BenchmarkStageScheduleGenerate(b *testing.B) {
	bond := sampleBenchBond()
	buf := make([]schedule.CashFlow, 0, 32)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		flows, err := schedule.GenerateInto(bond, nil, nil, buf)
		if err != nil || len(flows) == 0 {
			b.Fatal(err)
		}
		buf = flows
	}
}

func BenchmarkStagePriceFromYield(b *testing.B) {
	bond := sampleBenchBond()
	flows, err := schedule.Generate(bond, nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	settle := calendar.MustDate(2026, time.April, 15)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := pricer.PriceFromYield(bond, flows, settle, 0.0710)
		if err != nil || res.CleanPrice <= 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStageSolveYTM(b *testing.B) {
	bond := sampleBenchBond()
	flows, _ := schedule.Generate(bond, nil, nil)
	settle := calendar.MustDate(2026, time.April, 15)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		y, _, err := pricer.SolveYTM(bond, flows, settle, 1012.50)
		if err != nil || y <= 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkStageSolveZSpread(b *testing.B) {
	bond := sampleBenchBond()
	cp := 1012.50
	bond.Quote = &instrument.MarketQuote{CleanPrice: &cp}
	flows, _ := schedule.Generate(bond, nil, nil)
	settle := calendar.MustDate(2026, time.April, 15)
	crv := sampleBenchCurve()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := pricer.PriceBond(bond, flows, settle, crv)
		if err != nil || res.ZSpread == nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStageElasticity(b *testing.B) {
	spec := &instrument.DemandSpec{
		Model:        "ConstantElasticity",
		A:            1.0573e23,
		Elasticity:   10.0,
		TargetSupply: 800.0,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res, err := elasticity.Analyze(spec, 100.72, 5.56, 0.0705, 0.10)
		if err != nil || res.ClearingPrice <= 0 {
			b.Fatal(err)
		}
	}
}

func makeBatchJobs(n int) []engine.Job {
	jobs := make([]engine.Job, n)
	settle := calendar.MustDate(2026, time.April, 15)
	for i := 0; i < n; i++ {
		cp := 950.0 + float64(i%100)
		jobs[i] = engine.Job{
			Index:      i,
			Settlement: settle,
			Bond: instrument.Bond{
				ID:              fmt.Sprintf("B-%06d", i),
				Currency:        "INR",
				Type:            instrument.Fixed,
				FaceValue:       1000,
				IssueDate:       calendar.MustDate(2024, time.January, 15),
				MaturityDate:    calendar.MustDate(2028+i%15, time.January, 15),
				CouponRate:      0.0725,
				Frequency:       2,
				DayCount:        daycount.ACTACT_ICMA,
				BusinessDayConv: calendar.ModifiedFollowing,
				Quote:           &instrument.MarketQuote{CleanPrice: &cp},
			},
		}
	}
	return jobs
}

func BenchmarkEngineScaling(b *testing.B) {
	sizes := []int{1000, 10000}
	workerCounts := []int{1, 4, 8, runtime.GOMAXPROCS(0)}
	reg := calendar.NewRegistry()

	for _, sz := range sizes {
		jobs := makeBatchJobs(sz)
		for _, w := range workerCounts {
			name := fmt.Sprintf("N=%d/W=%d", sz, w)
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				var lastOut engine.BatchOutput
				for i := 0; i < b.N; i++ {
					lastOut = engine.Run(context.Background(), jobs, reg, w)
				}
				b.ReportMetric(lastOut.Summary.ThroughputBPS, "bonds/s")
				b.ReportMetric(lastOut.Summary.P99Micros, "p99_us")
			})
		}
	}
}
