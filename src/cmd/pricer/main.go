// Command pricer runs the deterministic high-precision bond pricing engine
// from the CLI, supporting unseen portfolio JSONs, synthetic stress batches,
// JSON/CSV/table exports, and an optional read-only HTTP report server.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/curve"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/daycount"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/instrument"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/report"
)

type portfolioBond struct {
	instrument.Bond
	CurveName      string        `json:"curve_name,omitempty"`
	SettlementDate calendar.Date `json:"settlement_date,omitempty"`
}

type portfolioFile struct {
	ValuationDate  calendar.Date         `json:"valuation_date"`
	SupplyShockPct float64               `json:"supply_shock_pct,omitempty"`
	Curves         map[string]curve.Spec `json:"curves,omitempty"`
	Bonds          []portfolioBond       `json:"bonds"`
}

func main() {
	inputPath := flag.String("input", "data/sample_portfolio.json", "Path to portfolio JSON file")
	holidaysPath := flag.String("holidays", "data/holidays_in_us.json", "Path to holiday calendars JSON file")
	curvePath := flag.String("curve", "", "Optional override yield curve JSON file")
	workers := flag.Int("workers", 0, "Number of concurrent worker goroutines (0 = GOMAXPROCS)")
	outputFmt := flag.String("output", "table", "Output format: table | json | csv")
	outFile := flag.String("out-file", "", "Optional file path to write output instead of stdout")
	benchBatch := flag.Int("bench-batch", 0, "Optional synthetic N-bond stress batch after portfolio run")
	serveAddr := flag.String("serve", "", "Optional read-only HTTP report server address (e.g. :8080)")
	flag.Parse()

	reg := calendar.NewRegistry()
	if *holidaysPath != "" {
		if hData, err := os.ReadFile(*holidaysPath); err == nil {
			if err := reg.LoadJSON(hData); err != nil {
				fatalf("load holidays %s: %v", *holidaysPath, err)
			}
		} else if !os.IsNotExist(err) {
			fatalf("read holidays %s: %v", *holidaysPath, err)
		}
	}

	pData, err := os.ReadFile(*inputPath)
	if err != nil {
		fatalf("read portfolio %s: %v", *inputPath, err)
	}
	var pf portfolioFile
	if err := json.Unmarshal(pData, &pf); err != nil {
		fatalf("parse portfolio JSON: %v", err)
	}

	curves := make(map[string]*curve.Curve, len(pf.Curves)+1)
	for name, spec := range pf.Curves {
		if spec.Name == "" {
			spec.Name = name
		}
		crv, err := curve.FromSpec(spec)
		if err != nil {
			fatalf("build curve %s: %v", name, err)
		}
		curves[name] = crv
	}

	var overrideCurve *curve.Curve
	if *curvePath != "" {
		cData, err := os.ReadFile(*curvePath)
		if err != nil {
			fatalf("read curve %s: %v", *curvePath, err)
		}
		overrideCurve, err = curve.LoadJSON(cData)
		if err != nil {
			fatalf("parse curve %s: %v", *curvePath, err)
		}
	}

	jobs := make([]engine.Job, len(pf.Bonds))
	for i, pb := range pf.Bonds {
		settle := pb.SettlementDate
		if settle.IsZero() {
			settle = pf.ValuationDate
		}
		crv := overrideCurve
		if crv == nil && pb.CurveName != "" {
			crv = curves[pb.CurveName]
		}
		jobs[i] = engine.Job{
			Index:          i,
			Bond:           pb.Bond,
			Curve:          crv,
			Settlement:     settle,
			SupplyShockPct: pf.SupplyShockPct,
		}
	}

	ctx := context.Background()
	out := engine.Run(ctx, jobs, reg, *workers)

	dest := os.Stdout
	if *outFile != "" {
		f, err := os.Create(*outFile)
		if err != nil {
			fatalf("create output file %s: %v", *outFile, err)
		}
		defer f.Close()
		dest = f
	}

	switch *outputFmt {
	case "json":
		if err := report.WriteJSON(dest, out); err != nil {
			fatalf("write json: %v", err)
		}
	case "csv":
		if err := report.WriteCSV(dest, out); err != nil {
			fatalf("write csv: %v", err)
		}
	case "table":
		if err := report.WriteTable(dest, out, 50); err != nil {
			fatalf("write table: %v", err)
		}
	default:
		fatalf("unsupported --output format %q", *outputFmt)
	}

	if *benchBatch > 0 {
		stressJobs := buildStressBatch(*benchBatch, pf.ValuationDate)
		stressOut := engine.Run(ctx, stressJobs, reg, *workers)
		fmt.Fprintf(os.Stderr, "\n=== Stress Batch (%d synthetic bonds, workers=%d) ===\n", *benchBatch, stressOut.Summary.Workers)
		fmt.Fprintf(os.Stderr, "Elapsed: %.2f ms | Throughput: %.0f bonds/sec | p50=%.2fus p95=%.2fus p99=%.2fus p99.9=%.2fus\n",
			stressOut.Summary.TotalElapsedMs, stressOut.Summary.ThroughputBPS,
			stressOut.Summary.P50Micros, stressOut.Summary.P95Micros, stressOut.Summary.P99Micros, stressOut.Summary.P999Micros)
	}

	if *serveAddr != "" {
		serveReport(*serveAddr, out)
	}
}

func buildStressBatch(n int, valDate calendar.Date) []engine.Job {
	if valDate.IsZero() {
		valDate = calendar.MustDate(2025, time.March, 15)
	}
	jobs := make([]engine.Job, n)
	for i := 0; i < n; i++ {
		y := 0.055 + float64(i%40)*0.001
		jobs[i] = engine.Job{
			Index:      i,
			Settlement: valDate,
			Bond: instrument.Bond{
				ID:              fmt.Sprintf("STRESS-%06d", i),
				Type:            instrument.Fixed,
				FaceValue:       1000,
				IssueDate:       calendar.MustDate(2024, time.January, 15),
				MaturityDate:    calendar.MustDate(2028+i%15, time.January, 15),
				CouponRate:      0.0675,
				Frequency:       2,
				DayCount:        daycount.ACTACT_ICMA,
				BusinessDayConv: calendar.ModifiedFollowing,
				Quote:           &instrument.MarketQuote{Yield: &y},
			},
		}
	}
	return jobs
}

func serveReport(addr string, out engine.BatchOutput) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/report", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = report.WriteJSON(w, out)
	})
	tmpl := template.Must(template.New("dash").Parse(`<!doctype html>
<html><head><meta charset="utf-8"><title>Yubi Bond Pricing Engine</title>
<style>body{font-family:system-ui,sans-serif;margin:2rem;background:#0f172a;color:#e2e8f0}
table{border-collapse:collapse;width:100%;margin-top:1rem}th,td{border:1px solid #334155;padding:8px;text-align:right}
th:first-child,td:first-child{text-align:left}th{background:#1e293b}</style></head>
<body><h1>High-Precision Bond Pricing Engine</h1>
<p>Jobs: {{.Summary.TotalJobs}} | Throughput: {{printf "%.0f" .Summary.ThroughputBPS}} bonds/sec | p99: {{printf "%.2f" .Summary.P99Micros}} us</p>
<table><tr><th>Bond ID</th><th>Clean</th><th>Dirty</th><th>AI</th><th>YTM (%)</th><th>ModDur</th><th>DV01</th><th>Convexity</th></tr>
{{range .Results}}{{if .Price}}<tr><td>{{.BondID}}</td><td>{{printf "%.4f" .Price.CleanPrice}}</td><td>{{printf "%.4f" .Price.DirtyPrice}}</td><td>{{printf "%.4f" .Price.AccruedInterest}}</td><td>{{printf "%.4f" .Price.YTM}}</td><td>{{printf "%.4f" .Price.ModifiedDuration}}</td><td>{{printf "%.4f" .Price.DV01}}</td><td>{{printf "%.4f" .Price.Convexity}}</td></tr>{{end}}{{end}}
</table></body></html>`))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = tmpl.Execute(w, out)
	})
	fmt.Fprintf(os.Stderr, "Serving read-only report at http://%s\n", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		fatalf("http server: %v", err)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "error: "+format+"\n", args...)
	os.Exit(1)
}
