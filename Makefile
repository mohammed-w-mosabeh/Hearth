# Hearth — build, lint, test and packaging entry points.
# Targets marked "stub" are filled in by the ROADMAP task named in their message.

SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

MODULE    := github.com/mohammed-w-mosabeh/hearth
GO        ?= go
GO_VERSION := 1.27.5

# Pinned dev tools, installed into .tools/bin by `make tools`.
# Bump deliberately: update the version here and re-run `make tools`.
GOLANGCI_LINT_VERSION := v2.15.0
GOVULNCHECK_VERSION   := v1.9.0
GOSEC_VERSION         := v2.30.0
NFPM_VERSION          := v2.48.0

TOOLS_BIN     := $(CURDIR)/.tools/bin
GOLANGCI_LINT := $(TOOLS_BIN)/golangci-lint
GOVULNCHECK   := $(TOOLS_BIN)/govulncheck
GOSEC         := $(TOOLS_BIN)/gosec
NFPM          := $(TOOLS_BIN)/nfpm

# From git describe: 1.0.0 on the tag, 1.0.0+git1.505fb84 after it.
VERSION ?= $(shell ./scripts/version.sh)
DEB      = dist/hearth_$(VERSION)_amd64.deb

# Reproducible, static builds (SECURITY S25).
export CGO_ENABLED := 0
GO_BUILD_FLAGS = -trimpath -buildvcs=true -ldflags '-s -w -buildid= -X main.buildVersion=$(VERSION)'

GO_PKGS = $(shell $(GO) list ./... 2>/dev/null)

WEB_SRC = $(shell find web/src web/index.html web/vite.config.ts web/svelte.config.js -type f 2>/dev/null)

stub = @echo "make $@: not implemented yet ($(1))"

.PHONY: help
help: ## List targets
	@grep -E '^[a-z][a-z-]*:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

.PHONY: tools
tools: ## Install pinned dev tools into .tools/bin
	@$(GO) version | grep -q 'go$(GO_VERSION) ' || { echo "expected go$(GO_VERSION), got: $$($(GO) version)"; exit 1; }
	GOBIN=$(TOOLS_BIN) $(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	GOBIN=$(TOOLS_BIN) $(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	GOBIN=$(TOOLS_BIN) $(GO) install github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION)
	GOBIN=$(TOOLS_BIN) $(GO) install github.com/goreleaser/nfpm/v2/cmd/nfpm@$(NFPM_VERSION)

# The Go build embeds web/dist, so every Go step needs the UI built first.
web/node_modules/.package-lock.json: web/package.json web/package-lock.json
	cd web && npm ci

web/dist/index.html: web/node_modules/.package-lock.json $(WEB_SRC)
	cd web && npm run build

.PHONY: web
web: web/dist/index.html ## Build the UI into web/dist

DEV_PORT ?= 7381
DEV_ENV   = XDG_CONFIG_HOME=$(CURDIR)/.dev/config XDG_DATA_HOME=$(CURDIR)/.dev/data

.PHONY: dev
dev: web ## Run hearthd (isolated .dev/ config) + Vite dev server, both on 127.0.0.1
	@mkdir -p -m 700 .dev/config/hearth .dev/data
	@test -f .dev/config/hearth/config.json || echo '{"port": $(DEV_PORT)}' > .dev/config/hearth/config.json
	@echo "open: http://127.0.0.1:5173/auth?t=$$(cat .dev/config/hearth/token 2>/dev/null || echo '<token appears after start>')"
	@trap 'kill 0' EXIT; \
		$(DEV_ENV) $(GO) run ./cmd/hearthd & \
		cd web && HEARTH_PORT=$(DEV_PORT) npx vite --port 5173

.PHONY: build
build: web ## Build web + binaries into bin/
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearthd ./cmd/hearthd
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-broker ./cmd/hearth-broker
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth ./cmd/hearth
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-netd ./cmd/hearth-netd
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-fixd ./cmd/hearth-fixd
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-helperctl ./cmd/hearth-helperctl
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-tabib ./cmd/hearth-tabib
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-rescue ./cmd/hearth-rescue

.PHONY: test
test: web ## go test + vitest
	$(GO) test ./...
	cd web && npm run -s test

FUZZTIME ?= 60s
# Minimizing a new input does not count as fuzzing and reads as "0/sec";
# Go allows it 60 s per input by default, which ate most of a 60 s run.
FUZZMINIMIZE ?= 5s

.PHONY: fuzz
fuzz: web ## Run every Fuzz* target for FUZZTIME each (default 60s)
	@for pkg in $(GO_PKGS); do \
		for f in $$($(GO) test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "== $$pkg $$f"; \
			$(GO) test -run '^$$' -fuzz "^$$f$$" -fuzztime $(FUZZTIME) -fuzzminimizetime $(FUZZMINIMIZE) $$pkg || exit 1; \
		done; \
	done

.PHONY: lint
lint: web ## golangci-lint (incl. gosec, depguard), gosec, forbidden and private patterns, svelte-check, eslint
	@out=$$(git ls-files -z '*.go' | xargs -0 -r gofmt -l); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	./scripts/check-forbidden.sh
	./scripts/check-private.sh
	./scripts/check-links.sh
	node scripts/bundle-size.mjs
	./scripts/third-party-notices.sh --check
	desktop-file-validate packaging/desktop/hearth.desktop
	$(GO) vet ./...
	$(GOLANGCI_LINT) run ./...
	$(GOSEC) -quiet -exclude-dir=web/node_modules ./...
	cd web && npm run -s check && npm run -s lint

.PHONY: screenshots
screenshots: web ## Regenerate docs/design/screens from invented fixtures and strip image metadata
	./scripts/screenshots.sh

.PHONY: notices
notices: web ## Regenerate THIRD_PARTY_NOTICES.md from the module cache and node_modules
	./scripts/third-party-notices.sh

.PHONY: vuln
vuln: web ## govulncheck + npm audit
	$(GOVULNCHECK) ./...
	cd web && npm audit --audit-level=high

.PHONY: check
check: lint test vuln ## lint + test + vuln

# The real Tailscale and Headscale, once per pinned version (needs 2 GB for
# Go's caches the first time).
dist/itest-tailnet/headscale: test/itest/tailnet/go.sum
	@mkdir -p $(@D)
	cd test/itest/tailnet && CGO_ENABLED=0 GOFLAGS=-mod=readonly $(GO) build -trimpath -ldflags='-s -w' -o $(CURDIR)/$(@D)/ tool

.PHONY: itest
itest: deb dist/itest-tailnet/headscale ## Install/uninstall the .deb in a Debian 13 container with systemd
	CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -o dist/itest-fakedocker ./test/itest/fakedocker
	CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -o dist/brokerprobe ./test/pentest/brokerprobe
	CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -o dist/itest-termprobe ./test/itest/termprobe
	CGO_ENABLED=0 $(GO) build $(GO_BUILD_FLAGS) -o dist/itest-fakeportal ./test/itest/fakeportal
	./test/itest/run.sh $(DEB) dist/itest-fakedocker dist/brokerprobe dist/itest-termprobe dist/itest-fakeportal dist/itest-tailnet

.PHONY: bench
bench: build ## Measure hearthd idle RSS/CPU over BENCH_SECONDS (default 60) against the budget, then again with 20 automations on
	./scripts/bench.sh bin/hearthd
	BENCH_AUTOMATIONS=20 ./scripts/bench.sh bin/hearthd
	./scripts/helper-bench.sh bin/hearth-netd bin/hearth-helperctl

.PHONY: helpers
helpers: ## Build only hearth-netd, hearth-fixd, hearth-helperctl and hearth-tabib (no web build)
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-netd ./cmd/hearth-netd
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-fixd ./cmd/hearth-fixd
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-helperctl ./cmd/hearth-helperctl
	$(GO) build $(GO_BUILD_FLAGS) -o bin/hearth-tabib ./cmd/hearth-tabib

.PHONY: bench-helpers
bench-helpers: helpers ## hearth-netd idle budget: RSS < 15 MB, 0% CPU over BENCH_SECONDS (default 60)
	./scripts/helper-bench.sh bin/hearth-netd bin/hearth-helperctl

.PHONY: bench-fusha
bench-fusha: build ## Fusha's scanner on 400,000 files: under 20 s and 200 MB, within 1% of du
	./scripts/fusha-bench.sh bin/hearthd

.PHONY: bench-fusha-1m
bench-fusha-1m: build ## The same on 1,000,000 files: under 300 MB (needs 5 GB of disk)
	FILES=1000000 MAX_SECONDS=60 MAX_MB=300 ./scripts/fusha-bench.sh bin/hearthd

# Needs root (CI's sudo job, or a throwaway VM): sudo test/helpers/root.sh bin
.PHONY: itest-helpers
itest-helpers: helpers ## Root-only helper checks (socket modes, peer uid, audit, fixd idle exit, nftables in namespaces); run as root
	./test/helpers/root.sh bin
	CGO_ENABLED=0 $(GO) test -c -tags netns -o bin/netd-netns.test ./internal/helper/netd
	./test/helpers/netns.sh bin/netd-netns.test
	./test/helpers/coexist.sh bin/netd-netns.test

.PHONY: itest-docker
itest-docker: ## Disk space and the Launcher on a real Docker, in a throwaway privileged container of its own
	@mkdir -p dist/realdocker
	CGO_ENABLED=0 $(GO) test -c -tags realdocker -o dist/realdocker/fusha.test ./internal/fusha
	CGO_ENABLED=0 $(GO) test -c -tags realdocker -o dist/realdocker/launcher.test ./internal/homepage
	./test/docker/run.sh dist/realdocker

.PHONY: itest-clean
itest-clean: deb ## Install the package in a fresh Debian 13, then scan, plan, hold and restore with Disk space
	./test/release/clean.sh $(DEB)

.PHONY: deb
deb: build ## Build dist/hearth_<version>_amd64.deb with nfpm (unsigned for now)
	@mkdir -p dist
	VERSION='$(VERSION)' $(NFPM) package --config packaging/nfpm.yaml --packager deb --target $(DEB)

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist .dev web/dist web/node_modules *.deb
