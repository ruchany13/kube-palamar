TOOLS   := hfm kvm pgp bgm palamar
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/ruchany13/kube-palamar/internal/core/cli.Version=$(VERSION)

PORT    ?= 8770

.PHONY: build demo e2e site screenshots install test vet lint dist notes clean

build: ## Build all tools into bin/
	@mkdir -p bin
	@for t in $(TOOLS); do go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$$t ./cmd/$$t || exit 1; done
	@ls bin

demo: ## Run hfm, kvm and bgm on made-up data (no cluster or Azure needed)
	go run ./cmd/palamar-demo --port $(PORT)

install: ## go install all tools into $GOBIN
	@for t in $(TOOLS); do go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/$$t || exit 1; done

test:
	go test -race -count=1 ./...

e2e: ## Test the pages in a browser against the demo server (needs Node.js)
	cd e2e && npm ci && npx playwright install --only-shell chromium && npm test

site: ## Build the documentation website into site/dist (needs Node.js 24)
	cd site && npm ci && npm run build

screenshots: ## Take the screenshots in docs/images again, from the demo data
	go build -o bin/palamar-demo ./cmd/palamar-demo
	cd e2e && npm ci && npx playwright install --only-shell chromium && node screenshots.js

vet:
	go vet ./...

lint: vet
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)

dist: ## Release archives for linux/darwin/windows amd64/arm64 into dist/
	VERSION=$(VERSION) ./scripts/dist.sh

notes: ## Preview the release notes of unreleased commits
	git cliff --unreleased --strip header

clean:
	rm -rf bin dist
