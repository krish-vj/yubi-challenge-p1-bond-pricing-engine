**Submission Header:** Problem 1 – High-Precision Bond Pricing Engine  
**Candidate Name:** [Full Name]  
**Institution & Roll Identifier:** [College Name | Roll Number]  
**GitHub Repository Link:** https://github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine  
**Target Commit Hash:** [Run `git rev-parse HEAD` before freeze]  

---

### 1. Problem Definition
Fixed-income valuation requires bit-exact reproducibility across term-sheet conventions, day-count bases, holiday calendars, and yield curves. Naive float summation suffers cancellation drift, pure Newton-Raphson diverges on extreme yields, and issuance desks must connect Modified Duration to demand elasticity ($E_d, E_y$) and clearing prices under supply shocks.

### 2. Solution Approach with Usecase
A user supplies any portfolio JSON (`--input`), holiday JSON (`--holidays`), and optional curve (`--curve`). The engine:
1. Validates term sheets (`Fixed`, `ZeroCoupon`, `FRN`, `StepUp`, `Amortizing`).
2. Generates schedules with short/long front/back stub isolation.
3. Computes clean/dirty price, accrued interest (including negative ex-dividend AI), YTM, Z-spread (against the named benchmark curve), Duration, DV01, and Convexity.
4. Estimates demand elasticity from order-book ladders (`EmpiricalOLS` with $SE(E_d)$, $R^2$) or parametric/segmented books, outputting $E_d$, $E_y$, bid-to-cover, clearing $P^*$, and $+10\%$ supply-shock impact.
5. Aggregates portfolio totals **per currency** on an equal 1M-notional-per-bond basis and exports JSON/CSV/CLI tables or serves a local dashboard (`--serve`).

**Decision Trade-off:** Pure Go stdlib (zero external dependencies) was chosen over QuantLib/CGO to guarantee hermetic builds and zero C-boundary overhead.

### 3. User Interface Design
- **CLI (`cmd/pricer`):** Per-currency equal-notional summaries, curve attribution, `EmpiricalOLS` $SE(E_d)$, and `p50`/`p95`/`p99`/`p99.9` batch latency (omitted for $N<20$); `--output json|csv|table`.
- **Read-Only Web Dashboard (`--serve :8080`):** Optional local HTML table and `/api/report` JSON endpoint.

### 4. System Architecture & Technical Approach
- **Exact Math (`precision`, `daycount`, `calendar`):** `calendar.Date` uses integer JDN and an $O(1)$ `uint64` holiday bitset. `precision` combines `int64` ($10^8$) / `big.Rat` coupon accounting with Neumaier summation (`KahanSum`). `daycount` implements ISDA/ICMA Rule 251 (with long-stub decomposition), `ACT/360`, `ACT/365F`, `30/360 (US)`, and `30E/360`.
- **Curves (`curve`):** Immutable curves supporting `LogLinearDiscount` (positive forwards), `LinearZero`, and Fritsch-Carlson `MonotoneCubic` (PCHIP).
- **Hybrid Solver (`pricer`):** Analytical-derivative Newton-Raphson safeguarded by Brent's bracket $[a, b]$ using a stack-allocated `[64]pvTerm` array (`0 B/op` in `SolveYTM`).
- **Elasticity (`elasticity`):** Log-log OLS (`FitConstantElasticity` with $SE$, $R^2$), `Linear`, `Logistic`, and `SegmentedBook`; bridges to yield elasticity via $E_y = -E_d D_{\text{mod}} y$ (dirty price) and solves $Q(P^*)=S$ via Brent.
- **Concurrency (`engine`):** Bounded `GOMAXPROCS` workers pull jobs via `atomic.Int64`, reuse `[]schedule.CashFlow` via `sync.Pool`, and write into pre-allocated `results[idx]` slots.

### 5. Invariants, Concurrency & Edge Conditions
Verified in `tests/invariants/` and `tests/adversarial/` (zero timing assertions in any `go test`):
- **Accounting & AI Sign Identity:** $|P_{\text{dirty}} - (P_{\text{clean}} + AI)| \le 10^{-10}$; $AI \ge 0$ outside ex-dividend windows and $AI \le 0$ inside ex-dividend windows.
- **YTM Round-Trip:** $|y - \text{YTM}(P(y))| \le 10^{-10}$ across $y \in (-0.05, 1.00)$.
- **Monotonicity & Convexity:** $y_1 < y_2 \implies P(y_1) > P(y_2)$ and finite-difference convexity $> 0$.
- **Par-Bond Identity:** On coupon dates with $y=c$, $P_{\text{clean}} = \text{FaceValue}$ and $AI=0$.
- **Concurrency Determinism:** SHA-256 hash of serialized output is identical across `workers=1,2,4,8,16` under `-race` (host `make race` and Debian `make docker-race`).
- **Edge Cases:** 1-day T-bills, 100-year bonds, Feb 29 EOM, 500% coupons, $-10\%$ yields, inverted curves, and 179,073 native fuzz executions (`FuzzBondPricingAndRoundTrip`) with zero panics.

### 6. Empirical Benchmarks & Performance Metrics
10-run `go test -bench -count=10` inside `golang:1.23.4-alpine` (`linux/amd64`, Intel Core i5-12500H, 16 logical CPUs: 4 P-cores + 8 E-cores):
- `ScheduleGenerate`: `1.01 µs/op` (`0.97–1.03 µs`), `96 B/op`, `1 allocs/op`
- `PriceFromYield`: `4.14 µs/op` (`4.07–4.22 µs`), `208 B/op`, `3 allocs/op`
- `SolveYTM`: `9.22 µs/op` (`9.05–9.40 µs`), **`0 B/op`, `0 allocs/op`**
- `SolveZSpread`: `13.57 µs/op` (`13.30–13.79 µs`), `184 B/op`, `2 allocs/op`
- `Elasticity`: `1.17 µs/op` (`1.16–1.18 µs`), `176 B/op`, `4 allocs/op`
- `EngineScaling` ($N=10,000$): `W=1`: `155.6 ms` (`65.7k bonds/s`, `p99=37 µs`) | `W=4`: `42.5 ms` (`240k bonds/s`, `p99=44 µs`) | `W=8`: `31.1 ms` (`330k bonds/s`, `p99=73 µs`) | `W=16`: `23.5 ms` (`430k bonds/s`, `6.6×` speedup, `p99=83–191 µs`).

### 7. Trade-Off Analysis & Scalability Limits
- **Trade-off:** Using `float64` + Neumaier summation in the solver loop instead of `big.Rat` trades arbitrary-precision rational arithmetic for >100× speedup while keeping PV drift $<10^{-12}$. On hybrid P/E-core CPUs, `W=16` maximizes throughput (`430k bonds/s`) while `W=4` keeps `p99` tighter (`44 µs` vs `83–191 µs`) by avoiding E-core scheduling and preemption.
- **10× Scale Bottlenecks:** At 1M+ bonds, `encoding/json` reflection and `PriceResult`/`JobResult` heap allocations (`~305 B/bond`) drive GC pressure. **Remediation:** stream NDJSON in chunks and pool `PriceResult` structs.

### 8. AI Assistance Audit Log (Mandatory)
- **Tools Used:** Gemini (Antigravity coding assistant).
- **Bug Caught & Fixed:** Native fuzzing (`FuzzBondPricingAndRoundTrip`) caught `absTol = 1e-12 * max(1.0, targetDirty)` prematurely accepting `y = 2.0` for a 50-year 0%-coupon bond at `y = 1.98` ($P \approx 1.3\times 10^{-28} \ll 10^{-12}$). **Fix:** Changed `absTol` to strictly relative `1e-12 * targetDirty` in `src/pricer/pricer.go`, restoring exact convergence.
