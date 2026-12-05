package report

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/pricer"
)

func TestReportFormatsAndNaNGuard(t *testing.T) {
	out := engine.BatchOutput{
		Summary: engine.BatchSummary{
			TotalJobs: 1, SuccessCount: 1, Workers: 4,
			TotalElapsedMs: 0.5, ThroughputBPS: 2000,
			CurrencySummaries: map[string]engine.CurrencySummary{
				"INR": {Currency: "INR", BondCount: 1, TotalClean: 100.0, TotalDirty: 101.5, WeightedModDur: 4.1},
			},
		},
		Results: []engine.JobResult{
			{
				Index:    0,
				BondID:   "TEST-1",
				Currency: "INR",
				Price: &pricer.PriceResult{
					BondID:           "TEST-1",
					SettlementDate:   calendar.MustDate(2025, time.March, 15),
					CleanPrice:       100.0,
					DirtyPrice:       101.5,
					PricePer100:      100.0,
					AccruedInterest:  1.5,
					YTM:              0.07,
					MacaulayDuration: 4.24,
					ModifiedDuration: 4.1,
					DV01:             0.0416,
					Convexity:        20.5,
				},
			},
		},
	}

	var buf bytes.Buffer
	if err := WriteJSON(&buf, out); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if !strings.Contains(buf.String(), `"bond_id": "TEST-1"`) {
		t.Fatalf("unexpected JSON output: %s", buf.String())
	}

	buf.Reset()
	if err := WriteCSV(&buf, out); err != nil {
		t.Fatalf("WriteCSV: %v", err)
	}
	if !strings.Contains(buf.String(), "TEST-1,2025-03-15") {
		t.Fatalf("unexpected CSV output: %s", buf.String())
	}

	buf.Reset()
	if err := WriteTable(&buf, out, 20); err != nil {
		t.Fatalf("WriteTable: %v", err)
	}
	if !strings.Contains(buf.String(), "Batch Summary") {
		t.Fatalf("unexpected table output: %s", buf.String())
	}

	// NaN guard must reject non-finite numbers
	out.Results[0].Price.CleanPrice = math.NaN()
	if err := WriteJSON(&buf, out); err == nil {
		t.Fatal("expected ErrNonFiniteOutput for NaN CleanPrice")
	}
}
