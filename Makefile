default: help

.PHONY: help
help: ## Show this help.
	@fgrep -h "##" $(MAKEFILE_LIST)  | fgrep -v fgrep | sed -e 's/:.*##/:##/' | awk -F':##' '{printf "%-12s %s\n",$$1, $$2}'

.PHONY: build
build: ## Build the dram executable, its version the commit it was built from
	go build -ldflags "-X github.com/infracost/dram/version.Version=$$(git describe --tags --always --dirty 2>/dev/null || echo dev)" -o bin/dram ./cmd/dram

.PHONY: dram
dram: build ## Alias for build

.PHONY: test
test: ## Run tests
	go test ./...

.PHONY: plugin-test
plugin-test: ## Run the Claude Code plugin's tests (needs the claude CLI)
	claude plugin test plugin

.PHONY: plugin-run
plugin-run: build ## Start Claude Code with this checkout's plugin and dram for one session
	@set -e; \
	dir=$$(mktemp -d "$${TMPDIR:-/tmp}/dram-plugin.XXXXXXXX"); \
	trap 'rm -rf "$$dir"' EXIT; \
	sh scripts/stage_release.sh bin/dram "$$dir/dram"; \
	test -f "$$dir/dram/plugin/hooks/register.tsx"; \
	claude --plugin-dir "$$dir/dram/plugin"

.PHONY: stage
stage: build ## Lay out dist/dram as an organization installs it: the plugin with its executable, and the marketplace
	rm -rf dist/dram
	sh scripts/stage_release.sh bin/dram dist/dram

.PHONY: demo
demo: ## Rebuild the demo workspace and record docs/recording/dram.gif (needs vhs; asks you to log in the first time; see docs/recording/README.md)
	docs/recording/build.sh
	docs/recording/login.sh
	python3 -I docs/recording/tools/tape.py docs/recording/dram.tape dist/demo/dram.tape
	vhs dist/demo/dram.tape

.PHONY: demo-packs
demo-packs: ## Record docs/recording/packs.gif: add a pack and see what it recommends (needs vhs)
	docs/recording/build.sh dist/demo-packs
	vhs docs/recording/packs.tape

.PHONY: demo-recs
demo-recs: ## Record docs/recording/recs.gif: browse recommendations in the terminal (needs vhs)
	docs/recording/build.sh dist/demo-recs
	vhs docs/recording/recs.tape

.PHONY: lint-install
lint-install: ## Install golangci-lint
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

.PHONY: lint
lint: lint-install ## Run linting operations
	golangci-lint run ./...

.PHONY: fmt
fmt: ## Format the code
	@gofmt -l . | while read -r f; do \
	echo "The following files are not formatted correctly:"; \
	gofmt -l .; \
	exit 1; \
	done

.PHONY: benchmark
benchmark: ## Run the benchmarks.
	go test -run=^$$ -bench=. -benchmem ./...

.PHONY: spelling
spelling: ## Run spelling checks
	codespell . --quiet-level=2 --skip="vendor,.codespell,.git,*.json,go.sum,go.mod" -L cancelled --check-hidden --builtin en-GB_to_en-US

.PHONY: install
install: build ## Link the binary into $GOPATH/bin, so setup finds the plugin in this clone
	@if [ -z "$$GOPATH" ]; then \
	echo "Error: GOPATH is not set. Please set GOPATH to the Go workspace directory."; \
	exit 1; \
	fi
	rm ${GOPATH}/bin/dram || true
	ln -s "$(CURDIR)/bin/dram" ${GOPATH}/bin/dram

