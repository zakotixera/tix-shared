set shell := ["sh", "-cu"]

golangci_lint_pkg := "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest"
staticcheck_pkg := "honnef.co/go/tools/cmd/staticcheck@latest"
govulncheck_pkg := "golang.org/x/vuln/cmd/govulncheck@latest"

default: check

# Format all Go sources (simplifying AST expressions)
fmt:
    gofmt -s -w .
    if command -v golangci-lint >/dev/null 2>&1; then golangci-lint fmt; fi

# Verify all Go sources are properly formatted
fmt-check:
    @unformatted="$(gofmt -s -l .)"; \
    if [ -n "$unformatted" ]; then \
        echo "Unformatted Go files (run 'just fmt'):"; \
        echo "$unformatted"; \
        exit 1; \
    fi

# Run standard Go vet static analyzer
vet:
    CGO_ENABLED=0 go vet ./...

# Enforce 5-layer dependency DAG, zero external deps, CGO-free purity, GoDoc, and DTO credential safety
arch:
    CGO_ENABLED=0 go test -v -count=1 -run '^TestArchitecture' .

# Verify go.mod cleanliness and pure-stdlib zero-dependency contract
tidy-check:
    go mod verify
    @if grep -Eq '^[[:space:]]*require([[:space:]]|\()' go.mod; then \
        echo "Error: go.mod contains external dependencies; tix-shared must remain pure stdlib."; \
        exit 1; \
    fi

# Run golangci-lint v2 (uses local binary if installed, else `go run`)
lint:
    @if command -v golangci-lint >/dev/null 2>&1; then \
        CGO_ENABLED=0 golangci-lint run ./...; \
    else \
        CGO_ENABLED=0 go run {{golangci_lint_pkg}} run ./...; \
    fi

# Run staticcheck analyzer (uses local binary if installed, else `go run`)
staticcheck:
    @if command -v staticcheck >/dev/null 2>&1; then \
        CGO_ENABLED=0 staticcheck ./...; \
    else \
        CGO_ENABLED=0 go run {{staticcheck_pkg}} ./...; \
    fi

# Run official Go vulnerability scanner (uses local binary if installed, else `go run`)
vuln:
    @if command -v govulncheck >/dev/null 2>&1; then \
        CGO_ENABLED=0 govulncheck ./...; \
    else \
        CGO_ENABLED=0 go run {{govulncheck_pkg}} ./...; \
    fi

# Run all unit and architectural tests with CGO disabled
test:
    CGO_ENABLED=0 go test -count=1 ./...

# Run all unit tests with verbose output
test-v:
    CGO_ENABLED=0 go test -v -count=1 ./...

# Run unit tests for a single package tree (e.g. `just test-pkg codec`)
test-pkg pkg:
    CGO_ENABLED=0 go test -v -count=1 ./{{pkg}}/...

# Run race detector tests (requires a local C toolchain such as gcc/clang)
test-race:
    @if command -v gcc >/dev/null 2>&1 || command -v clang >/dev/null 2>&1 || command -v cc >/dev/null 2>&1; then \
        CGO_ENABLED=1 go test -race -count=1 ./...; \
    else \
        echo "Skipping -race locally: no C compiler (gcc/clang) found on PATH; enforced on Linux/macOS CI."; \
    fi

# Generate statement coverage profile and HTML report
coverage:
    CGO_ENABLED=0 go test -count=1 -covermode=atomic -coverprofile=coverage.out ./...
    go tool cover -func=coverage.out | tail -n 1
    go tool cover -html=coverage.out -o coverage.html

# Cross-compile all packages with CGO_ENABLED=0 across desktop, server, and edge targets
build-matrix:
    @for target in windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/arm64 darwin/amd64; do \
        goos="${target%/*}"; \
        goarch="${target#*/}"; \
        echo "Building CGO_ENABLED=0 for ${goos}/${goarch}..."; \
        CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build ./...; \
    done

# Install modern Go linter and checker binaries into GOPATH/bin (or GOBIN) for instant local runs
tools:
    go install {{golangci_lint_pkg}}
    go install {{staticcheck_pkg}}
    go install {{govulncheck_pkg}}

# Remove generated coverage and test artifacts
clean:
    rm -f coverage.out coverage.html coverage.txt *.test

# Fast pre-commit verification gate
check: fmt-check tidy-check vet arch test lint

# Complete CI quality, security, and cross-compilation gate
ci: check staticcheck vuln build-matrix
