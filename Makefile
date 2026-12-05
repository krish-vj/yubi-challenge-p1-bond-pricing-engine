APP_NAME := yubi-bond-pricer
BIN_DIR  := bin
BIN      := $(BIN_DIR)/pricer

.PHONY: all build run test invariants adversarial integration bench race docker-race fuzz docker-build docker-run clean

all: run

build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags="-s -w" -o $(BIN) ./src/cmd/pricer

run: build
	go test -mod=readonly ./src/... ./tests/invariants ./tests/integration ./tests/adversarial
	./$(BIN) --input data/sample_portfolio.json --holidays data/holidays_in_us.json --bench-batch 10000

test:
	go test -mod=readonly -v ./src/... ./tests/...

race:
	go test -mod=readonly -race ./src/... ./tests/...

docker-race:
	docker run --rm -v "$$(pwd)":/app -w /app golang:1.23.4-bookworm go test -mod=readonly -race ./src/... ./tests/...

invariants:
	go test -mod=readonly -v ./tests/invariants/...

adversarial:
	go test -mod=readonly -v ./tests/adversarial/...

integration:
	go test -mod=readonly -v ./tests/integration/...

fuzz:
	go test -mod=readonly -fuzz=FuzzBondPricingAndRoundTrip -fuzztime=15s ./tests/adversarial

bench:
	go test -mod=readonly -bench=. -benchmem ./tests/benchmarks/...

docker-build:
	docker build -t $(APP_NAME) .

docker-run: docker-build
	docker run --rm $(APP_NAME)

clean:
	rm -rf $(BIN_DIR)
