// Package engine executes deterministic concurrent bond valuation batches
// using bounded worker pools, atomic work-stealing, sync.Pool scratch buffers,
// and index-ordered result aggregation.
package engine

import (
	"context"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/elasticity"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/precision"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/schedule"
)

// Job describes a single bond valuation + optional elasticity request.
type Job struct {
	Index          int
	Bond           instrument.Bond
	Curve          *curve.Curve
	Settlement     calendar.Date
	SupplyShockPct float64
}

// JobResult holds the deterministic valuation result or isolated error for a Job.
type JobResult struct {
	Index      int                        `json:"index"`
	BondID     string                     `json:"bond_id"`
	Currency   string                     `json:"currency,omitempty"`
	CurveName  string                     `json:"curve_name,omitempty"`
	FaceValue  float64                    `json:"face_value,omitempty"`
	Price      *pricer.PriceResult        `json:"price,omitempty"`
	Elasticity *elasticity.AnalysisResult `json:"elasticity,omitempty"`
	Error      string                     `json:"error,omitempty"`
	Err        error                      `json:"-"`
	DurationNs int64                      `json:"duration_ns"`
}

// CurrencySummary aggregates valuation totals within a single currency.
type CurrencySummary struct {
	Currency       string  `json:"currency"`
	BondCount      int     `json:"bond_count"`
	TotalClean     float64 `json:"total_clean_value"`
	TotalDirty     float64 `json:"total_dirty_value"`
	WeightedModDur float64 `json:"weighted_modified_duration"`
}

// BatchSummary aggregates portfolio-level totals by currency and latency percentiles.
type BatchSummary struct {
	TotalJobs         int                        `json:"total_jobs"`
	SuccessCount      int                        `json:"success_count"`
	ErrorCount        int                        `json:"error_count"`
	Workers           int                        `json:"workers"`
	TotalElapsedMs    float64                    `json:"total_elapsed_ms"`
	ThroughputBPS     float64                    `json:"throughput_bonds_per_sec"`
	P50Micros         float64                    `json:"p50_us"`
	P95Micros         float64                    `json:"p95_us"`
	P99Micros         float64                    `json:"p99_us"`
	P999Micros        float64                    `json:"p999_us"`
	CurrencySummaries map[string]CurrencySummary `json:"currency_summaries,omitempty"`
}

// BatchOutput is the complete deterministic output of an Engine run.
type BatchOutput struct {
	Summary BatchSummary `json:"summary"`
	Results []JobResult  `json:"results"`
}

var flowPool = sync.Pool{
	New: func() any {
		s := make([]schedule.CashFlow, 0, 64)
		return &s
	},
}

// Run executes all jobs concurrently across `workers` goroutines, returning results
// in exact job.Index order regardless of worker scheduling.
func Run(ctx context.Context, jobs []Job, reg *calendar.Registry, workers int) BatchOutput {
	startAll := time.Now()
	n := len(jobs)
	if n == 0 {
		return BatchOutput{
			Summary: BatchSummary{Workers: workers},
			Results: nil,
		}
	}
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers > n {
		workers = n
	}
	if reg == nil {
		reg = calendar.NewRegistry()
	}

	results := make([]JobResult, n)
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)

	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			bufPtr := flowPool.Get().(*[]schedule.CashFlow)
			defer func() {
				*bufPtr = (*bufPtr)[:0]
				flowPool.Put(bufPtr)
			}()

			for {
				if ctx.Err() != nil {
					return
				}
				idx := int(next.Add(1)) - 1
				if idx >= n {
					return
				}
				job := &jobs[idx]
				t0 := time.Now()
				res := evalSingleJob(job, reg, bufPtr)
				res.DurationNs = time.Since(t0).Nanoseconds()
				results[idx] = res
			}
		}()
	}

	wg.Wait()
	elapsed := time.Since(startAll)

	// Mark any unexecuted jobs if ctx was cancelled early.
	if ctx.Err() != nil {
		for i := range results {
			if results[i].BondID == "" && results[i].Err == nil {
				results[i].Index = jobs[i].Index
				results[i].BondID = jobs[i].Bond.ID
				results[i].Err = ctx.Err()
				results[i].Error = ctx.Err().Error()
			}
		}
	}

	summary := buildSummary(results, workers, elapsed)
	return BatchOutput{Summary: summary, Results: results}
}

func evalSingleJob(job *Job, reg *calendar.Registry, bufPtr *[]schedule.CashFlow) JobResult {
	ccy := job.Bond.Currency
	if ccy == "" {
		ccy = "UNSPECIFIED"
	}
	curveName := ""
	if job.Curve != nil {
		curveName = job.Curve.Name
	}
	out := JobResult{
		Index:     job.Index,
		BondID:    job.Bond.ID,
		Currency:  ccy,
		CurveName: curveName,
		FaceValue: job.Bond.FaceValue,
	}
	cal := reg.GetOrDefault(job.Bond.CalendarName)

	flows, err := schedule.GenerateInto(&job.Bond, cal, job.Curve, *bufPtr)
	if err != nil {
		out.Err = err
		out.Error = err.Error()
		return out
	}
	*bufPtr = flows

	settlement := job.Settlement
	if settlement.IsZero() {
		dated := job.Bond.EffectiveDatedDate()
		if job.Bond.SettlementLag > 0 {
			if adv, err := cal.AdvanceBusinessDays(dated, job.Bond.SettlementLag); err == nil {
				settlement = adv
			} else {
				settlement = dated
			}
		} else {
			settlement = dated
		}
	}

	pRes, err := pricer.PriceBond(&job.Bond, flows, settlement, job.Curve)
	if err != nil {
		out.Err = err
		out.Error = err.Error()
		return out
	}
	out.Price = pRes

	if job.Bond.Demand != nil {
		eRes, err := elasticity.Analyze(job.Bond.Demand, pRes.PricePer100, pRes.ModifiedDuration, pRes.YTM, job.SupplyShockPct)
		if err != nil {
			out.Err = err
			out.Error = err.Error()
			return out
		}
		out.Elasticity = eRes
	}

	return out
}

type ccyAccum struct {
	count    int
	dirtySum precision.KahanSum
	cleanSum precision.KahanSum
	durSum   precision.KahanSum
}

func buildSummary(results []JobResult, workers int, elapsed time.Duration) BatchSummary {
	n := len(results)
	latencies := make([]int64, 0, n)
	ccyMap := make(map[string]*ccyAccum)
	successCount, errCount := 0, 0

	for i := range results {
		r := &results[i]
		latencies = append(latencies, r.DurationNs)
		if r.Err != nil {
			errCount++
			continue
		}
		successCount++
		if r.Price != nil {
			ccy := r.Currency
			if ccy == "" {
				ccy = "UNSPECIFIED"
			}
			acc, ok := ccyMap[ccy]
			if !ok {
				acc = &ccyAccum{}
				ccyMap[ccy] = acc
			}
			scale := 1.0
			if r.FaceValue > 0 {
				scale = 1_000_000.0 / r.FaceValue
			}
			cleanEq := r.Price.CleanPrice * scale
			dirtyEq := r.Price.DirtyPrice * scale
			acc.count++
			acc.dirtySum.Add(dirtyEq)
			acc.cleanSum.Add(cleanEq)
			acc.durSum.Add(dirtyEq * r.Price.ModifiedDuration)
		}
	}

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	ccySummaries := make(map[string]CurrencySummary, len(ccyMap))
	for ccy, acc := range ccyMap {
		td := acc.dirtySum.Sum()
		wd := 0.0
		if td > 0 {
			wd = acc.durSum.Sum() / td
		}
		ccySummaries[ccy] = CurrencySummary{
			Currency:       ccy,
			BondCount:      acc.count,
			TotalClean:     acc.cleanSum.Sum(),
			TotalDirty:     td,
			WeightedModDur: wd,
		}
	}

	elapsedSec := elapsed.Seconds()
	throughput := 0.0
	if elapsedSec > 0 {
		throughput = float64(n) / elapsedSec
	}

	return BatchSummary{
		TotalJobs:         n,
		SuccessCount:      successCount,
		ErrorCount:        errCount,
		Workers:           workers,
		TotalElapsedMs:    float64(elapsed.Microseconds()) / 1000.0,
		ThroughputBPS:     throughput,
		P50Micros:         percentileMicros(latencies, 0.50),
		P95Micros:         percentileMicros(latencies, 0.95),
		P99Micros:         percentileMicros(latencies, 0.99),
		P999Micros:        percentileMicros(latencies, 0.999),
		CurrencySummaries: ccySummaries,
	}
}

func percentileMicros(sortedNs []int64, p float64) float64 {
	if len(sortedNs) == 0 {
		return 0
	}
	idx := int(float64(len(sortedNs)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sortedNs) {
		idx = len(sortedNs) - 1
	}
	return float64(sortedNs[idx]) / 1000.0
}
