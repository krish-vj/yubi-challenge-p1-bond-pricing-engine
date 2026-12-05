# High-Precision Bond Pricing Engine (Yubi Challenge — Problem 1)

A deterministic, zero-external-dependency Go fixed-income valuation engine covering multi-convention day-count fractions, cash-flow schedule generation, yield-curve interpolation, hybrid Newton-Raphson + Brent YTM/Z-spread solvers, analytical Greeks, and primary-issuance price/yield elasticity of demand.

## Architecture Overview

```text
data/ (sample_portfolio.json, holidays_in_us.json)
  │
  ▼
cmd/pricer ──► engine (bounded goroutine pool, atomic work-stealing, sync.Pool, index-ordered results)
                  │
                  ├──► calendar   (integer JDN dates, O(1) bitset holidays, EOM, ModifiedFollowing)
                  ├──► daycount   (ACT/ACT ISDA & ICMA Rule 251, ACT/360, ACT/365F, 30/360 US & Euro)
                  ├──► instrument (Fixed, ZCB, FRN w/ cap/floor, Step-Up, Amortizing, strict validation)
                  ├──► schedule   (backward/forward rolling, short/long stubs, pooled CashFlow buffers)
                  ├──► curve      (LogLinearDiscount, LinearZero, Fritsch-Carlson MonotoneCubic PCHIP)
                  ├──► pricer     (Kahan PV, ex-dividend negative AI, hybrid Newton+Brent YTM/Z-spread, Greeks)
                  ├──► elasticity (ConstantElasticity, Linear, Logistic, SegmentedBook, clearing P*, shocks)
                  └──► report     (NaN/Inf-guarded JSON, CSV, per-currency summaries, CLI tables, HTTP view)
```

## One-Command Execution

### Local (`make run`)
Builds the static binary, runs all unit, invariant, integration, and adversarial tests, prices `data/sample_portfolio.json`, and executes a 10,000-bond stress batch:

```bash
make run
```

### Docker (`docker run`)
Multi-stage Alpine build and execution (portable across Linux, macOS, and Windows):

```bash
docker build -t yubi-bond-pricer . && docker run --rm yubi-bond-pricer
```

### Custom / Out-of-Sample Portfolios
```bash
./bin/pricer \
  --input data/sample_portfolio.json \
  --holidays data/holidays_in_us.json \
  --workers 0 \
  --output table \
  --bench-batch 10000
```

Additional flags:
- `--curve <path>`: override yield curve JSON.
- `--output table|json|csv`: select output format.
- `--out-file <path>`: write report to file.
- `--serve :8080`: start a read-only local HTML/JSON report server.

## Sample Data & Curve Attribution
`data/sample_portfolio.json` is a **synthetic** multi-currency, multi-convention demonstration portfolio:
- **Yield-quoted bonds** (`IN-GSEC-718-2033`, `ZCB-STRIPS-2031`, `STEPUP-INFRA-2030`, `AMORT-SINK-2029`, `GILT-EXDIV-2032`) are priced from their input `quote.yield`; where a `curve_name` is attached (`INR-GSEC`), the Z-spread is solved against that curve.
- **Price-quoted bond** (`YUBI-NCD-AAA-2029`) solves both YTM and Z-spread against `INR-GSEC`.
- **Z-spread-quoted bonds** (`UST-425-2035`, `FRN-SOFR-2028`) are discounted off `USD-SOFR` plus their input `quote.z_spread`, then solved for implied YTM.
- **Demand curves** (`ConstantElasticity`, `Logistic`, `SegmentedBook`) are synthetic order-book parametrizations for demonstrating $E_d$, $E_y$, clearing price $P^*$, and $+10\%$ supply-shock impact.

## Verification Suites

```bash
make race         # Full suite with Go race detector (-race) on host
make docker-race  # Debian (bookworm) container -race run (since Alpine lacks glibc -race)
make invariants   # Algebraic & financial invariant proofs
make adversarial  # Extreme inputs & malformed payloads
make integration  # Closed-form textbook parity & E2E portfolio
make fuzz         # Go native fuzzing (FuzzBondPricingAndRoundTrip)
make bench        # Multi-stage throughput, latency & allocs/op benchmarks
```
