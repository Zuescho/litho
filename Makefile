.PHONY: help
help: ## Show the help
	@grep -hE '^[A-Za-z0-9_ \-]*?:.*##.*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

# golangci-lint runs at a pinned version, so a Homebrew upgrade cannot move the
# findings under the zero-warnings policy. An env var of the same name overrides
# it.
GOLANGCI_LINT_VERSION ?= v2.15.0
GOLANGCI_LINT = go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

.PHONY: fmt
fmt: ## Format Golang codebase and "optimize" the dependencies
	go fix ./...
	$(GOLANGCI_LINT) fmt
	go mod tidy

.PHONY: prettify
prettify: ## Format non-Golang codebase
	npx prettier --write .

.PHONY: lint
lint: ## Lint Golang codebase with the pinned golangci-lint (GOLANGCI_LINT_VERSION)
	$(GOLANGCI_LINT) run

.PHONY: lint-todo
lint-todo: ## Find TODOs in Golang codebase
	$(GOLANGCI_LINT) run --no-config --default=none --enable godox

# unparam publishes no releases, so the pin is a module pseudo-version. The
# 2025-10-27 commit, built on golang.org/x/tools v0.38.0, aborts on Go 1.27 with
# "package ... without types was imported"; the pinned one builds on v0.52.0.
# An env var of the same name overrides it.
UNPARAM_VERSION ?= v0.0.0-20261011093844-7a2c2c0b7aa6

.PHONY: lint-unparam
lint-unparam: ## Find unused parameters and results with the pinned unparam (UNPARAM_VERSION)
	go run mvdan.cc/unparam@$(UNPARAM_VERSION) ./...

.PHONY: lint-prettier
lint-prettier: ## Lint non-Golang codebase
	npx prettier --check .

# go install golang.org/x/tools/cmd/godoc@latest
.PHONY: godoc
godoc: ## Run a webserver with litho godoc
	$(info http://localhost:6060/pkg/github.com/gotenberg/litho)
	godoc -http=:6060

.PHONY: test-unit
test-unit: ## Run unit tests
	go test -race ./...

# Runs natively on linux/amd64 only; elsewhere a 386 binary needs emulation.
.PHONY: test-unit-386
test-unit-386: ## Run unit tests on linux/386, where int is 32 bits
	CGO_ENABLED=0 GOOS=linux GOARCH=386 go test ./...

.PHONY: bench
bench: ## Run all benchmarks
	go test -run=^$$ -bench=. -benchmem ./...

# The Python the golden environments start from: 3.11 or later, which the
# pinned fontTools and Pillow releases need.
PYTHON ?= python3

OUTLINE_GOLDENS := pkg/internal/typography/truetype/testdata pkg/internal/typography/cff/testdata pkg/internal/typography/varfont/testdata

.PHONY: outline-goldens
outline-goldens: ## Regenerate the TrueType, CFF and variable font instance goldens with the fontTools release test/integration/corpus/versions.env pins (an env var of the same name overrides it)
	@set -e; \
	version="$${FONTTOOLS_VERSION:-$$(sed -n 's/^FONTTOOLS_VERSION=//p' test/integration/corpus/versions.env)}"; \
	venv="$$(mktemp -d)"; trap 'rm -rf "$$venv"' EXIT; \
	$(PYTHON) -m venv "$$venv"; \
	"$$venv/bin/pip" install --quiet --disable-pip-version-check "fonttools==$$version"; \
	for dir in $(OUTLINE_GOLDENS); do "$$venv/bin/python" -I "$$dir/gen_outlines_golden.py"; done; \
	npx prettier --write $(addsuffix /outlines_golden.json,$(OUTLINE_GOLDENS)) pkg/internal/typography/varfont/testdata/cff2_golden.json

ICC_GOLDENS := pkg/internal/graphics/icc/testdata

.PHONY: icc-goldens
icc-goldens: ## Regenerate the ICC transform goldens with the Pillow (littleCMS) release test/integration/corpus/versions.env pins (an env var of the same name overrides it)
	@set -e; \
	version="$${PILLOW_VERSION:-$$(sed -n 's/^PILLOW_VERSION=//p' test/integration/corpus/versions.env)}"; \
	venv="$$(mktemp -d)"; trap 'rm -rf "$$venv"' EXIT; \
	$(PYTHON) -m venv "$$venv"; \
	"$$venv/bin/pip" install --quiet --disable-pip-version-check "pillow==$$version"; \
	"$$venv/bin/python" -I $(ICC_GOLDENS)/gen_transform_golden.py; \
	npx prettier --write $(ICC_GOLDENS)/transform_golden.json

# The corpus CLI. A corpus goes through four steps before it is scored, each
# skipping what is already done; corpus-prepare runs every one it needs, and
# corpus, corpus-check and corpus-baseline run corpus-prepare first:
#
#   fetch -> build -> references -> goldens -> score
#
# Every target takes CORPUS, comma-separated corpus names, globs or sources
# (CORPUS=litho/docx,*/xlsx,poi; empty = all). Versions come from
# test/integration/corpus/versions.env; an env var of the same name overrides one.
CORPUS_CLI := go run ./test/integration/cmd/corpus
CORPUS_SELECT = $(if $(CORPUS),--corpus=$(CORPUS))
CORPUS_SCORE_FLAGS = $(CORPUS_SELECT) $(if $(FEATURE),--feature=$(FEATURE)) $(if $(PROFILE),--profile=$(PROFILE)) \
	$(if $(WORKERS),--workers=$(WORKERS)) $(if $(FORMAT),--format=$(FORMAT)) $(if $(ALLOW_VERSION_DRIFT),--allow-version-drift) \
	$(if $(ORACLE_SAMPLE),--oracle-sample=$(ORACLE_SAMPLE))

.PHONY: corpus
corpus: corpus-prepare ## Score litho across the (corpus, feature) matrix. Vars: CORPUS, FEATURE, PROFILE, WORKERS, FORMAT (text|json), ALLOW_VERSION_DRIFT, ORACLE_SAMPLE
	$(CORPUS_CLI) run $(CORPUS_SCORE_FLAGS)

.PHONY: corpus-check
corpus-check: corpus-prepare ## Score, and fail if any cell regressed against test/integration/baseline.json. Vars: as corpus
	$(CORPUS_CLI) check $(CORPUS_SCORE_FLAGS)

.PHONY: corpus-baseline
corpus-baseline: corpus-prepare ## Score, and write the scores to test/integration/baseline.json. Vars: as corpus
	$(CORPUS_CLI) baseline $(CORPUS_SCORE_FLAGS)

.PHONY: corpus-prepare
corpus-prepare: ## Run every corpus step that is missing or stale: fetch, build (into the testdata only), references, goldens (needs Docker). Vars: CORPUS
	$(CORPUS_CLI) prepare $(CORPUS_SELECT)

.PHONY: corpus-fetch
corpus-fetch: ## Step 1: download the fixture fonts and the fetched corpora's files, hash-checked. Vars: CORPUS (or fonts), JOBS
	$(CORPUS_CLI) fetch $(CORPUS_SELECT) $(if $(JOBS),--jobs=$(JOBS))

.PHONY: corpus-build
corpus-build: ## Step 2: generate the inputs kept as sources in git: Office and hostile documents into the testdata, the committed litho/pdf and litho/text PDFs. Vars: CORPUS
	$(CORPUS_CLI) build $(CORPUS_SELECT)

.PHONY: corpus-references
corpus-references: ## Step 3: convert the sources into the reference PDFs: Chromium and LibreOffice with the pinned Gotenberg image (needs Docker), Microsoft through Graph (needs LITHO_CORPUS_MSGRAPH_TOKEN or LITHO_CORPUS_MSGRAPH_CLIENT_ID). Vars: CORPUS, FIXTURES
	$(CORPUS_CLI) references $(CORPUS_SELECT) $(if $(FIXTURES),--fixtures=$(FIXTURES))

.PHONY: corpus-goldens
corpus-goldens: ## Step 4: derive the goldens the corpora lack in the provisioning image (needs Docker). Vars: CORPUS
	$(CORPUS_CLI) goldens $(CORPUS_SELECT)

.PHONY: corpus-update
corpus-update: ## Maintainers: rewrite one corpus's committed lists from its source at its pin, then format them. Vars: CORPUS (one corpus), CHECKOUT (none for govdocs and weasyprint)
	$(CORPUS_CLI) update --corpus=$(CORPUS) $(if $(CHECKOUT),--checkout=$(CHECKOUT))
	npx prettier --write test/integration/corpus/$(CORPUS)/*.json $(if $(filter weasyprint,$(CORPUS)),test/integration/corpus/weasyprint/fixtures)

.PHONY: corpus-cost
corpus-cost: ## Measure what each conversion and PDF operation costs, one process a run; decides nothing. Vars: ROWS, RUNS, COPIES, FORMAT (text|json), COST_OUT, COST_PROFILE, COST_INPUTS
	$(CORPUS_CLI) cost $(if $(ROWS),--rows=$(ROWS)) $(if $(RUNS),--runs=$(RUNS)) $(if $(COPIES),--copies=$(COPIES)) $(if $(FORMAT),--format=$(FORMAT)) \
		$(if $(COST_OUT),--out=$(COST_OUT)) $(if $(COST_PROFILE),--profile=$(COST_PROFILE)) $(if $(COST_INPUTS),--inputs=$(COST_INPUTS))

.PHONY: corpus-cost-compare
corpus-cost-compare: ## Compare two cost readings row by row, with the change in each column; fail past MAX_GROWTH. Vars: BEFORE, AFTER, MAX_GROWTH
	$(CORPUS_CLI) cost --compare $(if $(MAX_GROWTH),--max-growth=$(MAX_GROWTH)) $(BEFORE) $(AFTER)

# The recorded cost reading: the conversion rows under GOGC=10 and no
# memory limit, five runs each, their allocations from three more runs with
# the collector off and one processor, and the growth a new reading may show
# against it. Readings of one binary on an idle machine lie at most 0.13 %
# apart in allocated bytes, 0.011 % in objects and 5.8 % in heap, and the
# budget's peak not at all: a growth of half a percent in what a conversion
# allocates fails the check, and an unchanged binary passes it.
COST_READING := test/integration/cost-reading.json
COST_READING_ROWS := text-*,html-*,md-*,docx-*,odt-*,xlsx-*,ods-*,csv-*,pptx-*,odp-*
COST_READING_RUNS := --runs=5 --alloc-runs=3
COST_READING_GROWTH := alloc_bytes:0.3,alloc_objects:0.05,heap_peak_bytes:7,budget_peak_bytes:0
COST_CHECK_OUT = $(or $(COST_OUT),test/integration/testdata/cost-check.json)

.PHONY: corpus-cost-check
corpus-cost-check: ## Take a new reading of the conversion rows (GOGC=10, five runs; allocations with the collector off, three runs) and fail on growth past COST_READING_GROWTH against test/integration/cost-reading.json. Vars: COST_OUT, COST_INPUTS
	GOGC=10 GOMEMLIMIT= $(CORPUS_CLI) cost --rows='$(COST_READING_ROWS)' $(COST_READING_RUNS) --out=$(COST_CHECK_OUT) $(if $(COST_INPUTS),--inputs=$(COST_INPUTS))
	$(CORPUS_CLI) cost --compare --max-growth=$(COST_READING_GROWTH) $(COST_READING) $(COST_CHECK_OUT)

.PHONY: corpus-cost-record
corpus-cost-record: ## Record test/integration/cost-reading.json: the conversion rows, GOGC=10, five runs, allocations with the collector off, three runs; on a machine with nothing else running. Vars: COST_INPUTS
	GOGC=10 GOMEMLIMIT= $(CORPUS_CLI) cost --rows='$(COST_READING_ROWS)' $(COST_READING_RUNS) --out=$(COST_READING) $(if $(COST_INPUTS),--inputs=$(COST_INPUTS))
	npx prettier --write $(COST_READING)

.PHONY: corpus-tools
corpus-tools: ## Compare the local verapdf, node, java, qpdf, pdfsig, fontTools and Pillow with the pinned versions
	$(CORPUS_CLI) tools

.PHONY: corpus-clean
corpus-clean: ## Remove all corpus testdata; the next corpus-prepare starts over
	rm -rf test/integration/testdata
