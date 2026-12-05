// Package report formats deterministic JSON, CSV, and concise CLI summary tables
// for bond valuations, Greeks, demand elasticity, and latency benchmarks.
package report

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"text/tabwriter"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
)

var ErrNonFiniteOutput = errors.New("report: non-finite float64 (NaN or Inf) in output")

func validateBatchFinite(out engine.BatchOutput) error {
	s := out.Summary
	if hasNonFinite(s.TotalElapsedMs, s.ThroughputBPS, s.P50Micros, s.P95Micros, s.P99Micros, s.P999Micros) {
		return ErrNonFiniteOutput
	}
	for _, cs := range s.CurrencySummaries {
		if hasNonFinite(cs.TotalClean, cs.TotalDirty, cs.WeightedModDur) {
			return ErrNonFiniteOutput
		}
	}
	for i := range out.Results {
		r := &out.Results[i]
		if r.Price != nil {
			p := r.Price
			if hasNonFinite(p.CleanPrice, p.DirtyPrice, p.PricePer100, p.AccruedInterest, p.YTM,
				p.MacaulayDuration, p.ModifiedDuration, p.DV01, p.Convexity) {
				return fmt.Errorf("%w in bond %s price", ErrNonFiniteOutput, r.BondID)
			}
			if p.ZSpread != nil && hasNonFinite(*p.ZSpread) {
				return fmt.Errorf("%w in bond %s z_spread", ErrNonFiniteOutput, r.BondID)
			}
		}
		if r.Elasticity != nil {
			e := r.Elasticity
			if hasNonFinite(e.OfferPrice, e.DemandAtOffer, e.TargetSupply, e.BidToCover,
				e.PriceElasticity, e.YieldElasticity, e.ClearingPrice, e.PostShockClearing,
				e.ExactPriceImpact, e.ApproxPriceImpact) {
				return fmt.Errorf("%w in bond %s elasticity", ErrNonFiniteOutput, r.BondID)
			}
		}
	}
	return nil
}

func hasNonFinite(vals ...float64) bool {
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return true
		}
	}
	return false
}

// WriteJSON serializes out as deterministic, NaN/Inf-guarded indented JSON.
func WriteJSON(w io.Writer, out engine.BatchOutput) error {
	if err := validateBatchFinite(out); err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// WriteCSV exports bond pricing, Greeks, and elasticity metrics to CSV.
func WriteCSV(w io.Writer, out engine.BatchOutput) error {
	if err := validateBatchFinite(out); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	header := []string{
		"index", "bond_id", "settlement_date", "clean_price", "dirty_price", "price_per_100",
		"accrued_interest", "is_ex_dividend", "ytm", "z_spread_bps", "mac_dur", "mod_dur",
		"dv01", "convexity", "price_elasticity", "yield_elasticity", "clearing_price", "error",
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range out.Results {
		row := make([]string, len(header))
		row[0] = strconv.Itoa(r.Index)
		row[1] = r.BondID
		if r.Err != nil {
			row[17] = r.Error
		} else if r.Price != nil {
			p := r.Price
			row[2] = p.SettlementDate.String()
			row[3] = fmt.Sprintf("%.6f", p.CleanPrice)
			row[4] = fmt.Sprintf("%.6f", p.DirtyPrice)
			row[5] = fmt.Sprintf("%.6f", p.PricePer100)
			row[6] = fmt.Sprintf("%.6f", p.AccruedInterest)
			row[7] = strconv.FormatBool(p.IsExDividend)
			row[8] = fmt.Sprintf("%.8f", p.YTM)
			if p.ZSpread != nil {
				row[9] = fmt.Sprintf("%.4f", *p.ZSpread*10000.0)
			}
			row[10] = fmt.Sprintf("%.6f", p.MacaulayDuration)
			row[11] = fmt.Sprintf("%.6f", p.ModifiedDuration)
			row[12] = fmt.Sprintf("%.6f", p.DV01)
			row[13] = fmt.Sprintf("%.6f", p.Convexity)
		}
		if r.Elasticity != nil {
			e := r.Elasticity
			row[14] = fmt.Sprintf("%.6f", e.PriceElasticity)
			row[15] = fmt.Sprintf("%.6f", e.YieldElasticity)
			row[16] = fmt.Sprintf("%.6f", e.ClearingPrice)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// WriteTable prints human-readable valuation, elasticity, and latency tables.
func WriteTable(w io.Writer, out engine.BatchOutput, maxRows int) error {
	if err := validateBatchFinite(out); err != nil {
		return err
	}

	fmt.Fprintln(w, "=== Bond Pricing & Greeks (Synthetic Demo Portfolio) ===")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "BOND ID\tCCY\tCURVE\tSETTLE\tCLEAN\tDIRTY\tAI\tYTM(%)\tZ-SPRD(bps)\tMOD.DUR\tDV01\tCONVEX\tITERS")
	shown := 0
	hasElasticity := false
	for _, r := range out.Results {
		if r.Elasticity != nil {
			hasElasticity = true
		}
		if maxRows > 0 && shown >= maxRows {
			continue
		}
		shown++
		if r.Err != nil {
			fmt.Fprintf(tw, "%s\t%s\t-\t-\tERROR: %s\t-\t-\t-\t-\t-\t-\t-\t-\n", r.BondID, r.Currency, r.Error)
			continue
		}
		p := r.Price
		zStr := "-"
		if p.ZSpread != nil {
			zStr = fmt.Sprintf("%.2f", *p.ZSpread*10000.0)
		}
		crvStr := r.CurveName
		if crvStr == "" {
			crvStr = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%.4f\t%.4f\t%.4f\t%.4f\t%s\t%.4f\t%.4f\t%.4f\t%d\n",
			r.BondID, r.Currency, crvStr, p.SettlementDate, p.CleanPrice, p.DirtyPrice, p.AccruedInterest,
			p.YTM*100.0, zStr, p.ModifiedDuration, p.DV01, p.Convexity, p.SolverIterations)
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	if hasElasticity {
		fmt.Fprintln(w, "\n=== Demand Elasticity & Primary Issuance Clearing (Synthetic Order Books) ===")
		ew := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(ew, "BOND ID\tMODEL\tOFFER(P/100)\tEd\tSE(Ed)\tEy\tBID/COVER\tCLEAR P*\tSUP.SHOCK(+10%) P*\tIMPACT(%)")
		shownE := 0
		for _, r := range out.Results {
			if r.Elasticity == nil {
				continue
			}
			if maxRows > 0 && shownE >= maxRows {
				break
			}
			shownE++
			e := r.Elasticity
			seStr := "-"
			if e.Fit != nil {
				seStr = fmt.Sprintf("%.3f", e.Fit.StdErrEpsilon)
			}
			fmt.Fprintf(ew, "%s\t%s\t%.4f\t%.4f\t%s\t%.4f\t%.2fx\t%.4f\t%.4f\t%.4f%%\n",
				r.BondID, e.Model, e.OfferPrice, e.PriceElasticity, seStr, e.YieldElasticity,
				e.BidToCover, e.ClearingPrice, e.PostShockClearing, e.ExactPriceImpact*100.0)
		}
		if err := ew.Flush(); err != nil {
			return err
		}
	}

	s := out.Summary
	fmt.Fprintf(w, "\n=== Batch Summary (workers=%d) ===\n", s.Workers)
	fmt.Fprintf(w, "Jobs: %d total (%d ok, %d err)\n", s.TotalJobs, s.SuccessCount, s.ErrorCount)
	if s.TotalJobs >= 20 {
		fmt.Fprintf(w, "Elapsed: %.2f ms | Throughput: %.0f bonds/sec | p50=%.2fus p95=%.2fus p99=%.2fus p99.9=%.2fus\n",
			s.TotalElapsedMs, s.ThroughputBPS, s.P50Micros, s.P95Micros, s.P99Micros, s.P999Micros)
	}
	if len(s.CurrencySummaries) > 0 {
		ccys := make([]string, 0, len(s.CurrencySummaries))
		for k := range s.CurrencySummaries {
			ccys = append(ccys, k)
		}
		sort.Strings(ccys)
		for _, ccy := range ccys {
			cs := s.CurrencySummaries[ccy]
			fmt.Fprintf(w, "Portfolio [%s] (%d bonds, 1M notional/bond): Clean=%.2f | Dirty=%.2f | Weighted ModDur=%.4f\n",
				cs.Currency, cs.BondCount, cs.TotalClean, cs.TotalDirty, cs.WeightedModDur)
		}
	}
	return nil
}
