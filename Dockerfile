# Multi-stage, hermetic build for the Yubi High-Precision Bond Pricing Engine.
FROM golang:1.23.4-alpine@sha256:c23339199a08b0e12032856908589a6d41a0dab141b8b3b21f156fc571a3f1d3 AS builder

WORKDIR /app
COPY go.mod ./
COPY src/ ./src/
COPY tests/ ./tests/
COPY data/ ./data/

# Verify unit, invariant, integration, and adversarial suites during image build
RUN go test -mod=readonly ./src/... ./tests/invariants ./tests/integration ./tests/adversarial

# Build static zero-dependency binary
RUN CGO_ENABLED=0 GOOS=linux go build -mod=readonly -trimpath -ldflags="-s -w" -o /pricer ./src/cmd/pricer

FROM alpine:3.20@sha256:d9e853e87e55526f6b2917df91a2115c36dd7c696a35be12163d44e6e2a4b6bc AS runtime

RUN adduser -D -u 10001 pricer
WORKDIR /app

COPY --from=builder /pricer /usr/local/bin/pricer
COPY --from=builder /app/data /app/data

USER pricer

ENTRYPOINT ["/usr/local/bin/pricer"]
CMD ["--input", "/app/data/sample_portfolio.json", "--holidays", "/app/data/holidays_in_us.json", "--bench-batch", "10000"]
