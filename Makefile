VERSION ?= 0.1.0
BIN_DIR := bin
DIST_DIR := dist
LDFLAGS := -s -w -X main.Version=$(VERSION)

.PHONY: build test test-go test-service build-service release-binaries clean

build:
	@mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o $(BIN_DIR)/billingproof ./cmd/billingproof

test: test-go test-service

test-go:
	go test -race ./...

test-service:
	cd service && npm test && npm run typecheck

build-service:
	cd service && npm run build

release-binaries:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/billingproof-linux-amd64 ./cmd/billingproof
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/billingproof-darwin-arm64 ./cmd/billingproof
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/billingproof-darwin-amd64 ./cmd/billingproof
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(DIST_DIR)/billingproof-windows-amd64.exe ./cmd/billingproof
	cd $(DIST_DIR) && (command -v sha256sum >/dev/null 2>&1 && sha256sum billingproof-linux-amd64 billingproof-darwin-arm64 billingproof-darwin-amd64 billingproof-windows-amd64.exe || shasum -a 256 billingproof-linux-amd64 billingproof-darwin-arm64 billingproof-darwin-amd64 billingproof-windows-amd64.exe) > SHA256SUMS

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR) service/dist
