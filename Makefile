SHELL := /bin/bash
.SHELLFLAGS := -euo pipefail -c

ifneq ($(origin GOTOOLCHAIN),undefined)
  ifneq ($(GOTOOLCHAIN),local)
    $(error Conflicting GOTOOLCHAIN setting '$(GOTOOLCHAIN)' rejected. GOTOOLCHAIN must be unset or 'local' to prevent compiler mismatch)
  endif
endif
override GOTOOLCHAIN := local
export GOTOOLCHAIN

REPO_ROOT := $(shell pwd)
BIN_DIR := $(REPO_ROOT)/bin
GOLANGCI_BIN := $(BIN_DIR)/golangci-lint
GOFUMPT_BIN := $(BIN_DIR)/gofumpt
GOVULN_BIN := $(BIN_DIR)/govulncheck
GORELEASER_BIN := $(BIN_DIR)/goreleaser
# Repository validators; their focused targets add their own tests, while check runs
# only these because test-python already runs every Python test.
REQUIRE_GO_GUARDS := python3 -m scripts.maintainability.gotests.results
VERIFY_SKILLS := python3 scripts/maintainability/skills/cli.py
VERIFY_ACCEPTANCE_OWNERSHIP := python3 scripts/maintainability/ownership/cli.py

.PHONY: tools tool-versions fmt fmt-check config-check vet lint verify-gates verify-tooling-regressions verify-skills verify-diagram-checksums verify-acceptance-ownership skill-package-check plugin-package-check test-race test-python test-native-harness test-evidence-tools build smoke-cli vuln check acceptance-protocol supervisor-fixtures acceptance-supervisor acceptance-private-cli acceptance-private-cli-default-stop acceptance-supervisor-handoff acceptance-supervisor-upgrade-recovery acceptance-workspaces acceptance-agy codex-acceptance-tools acceptance-codex acceptance-codex-timeout-resume acceptance-codex-review claude-acceptance-tools acceptance-claude acceptance-claude-interactive acceptance-pi acceptance-pi-guidance acceptance-opencode acceptance-native acceptance-native-lifetime

tools: tools-go
	python3 scripts/maintainability/static/tools.py install

.PHONY: tools-go tools-node check-platform check-platform-macos-base
.PHONY: test-race-macos-base test-race-macos-app
tools-go:
	./scripts/tooling/install.sh

tools-node:
	python3 -c 'from scripts.maintainability.static.node import node_tools; node_tools(install=True)'

.PHONY: static-tool-versions lint-static verify-static-gates diagnostic-tools diagnostics
static-tool-versions:
	python3 scripts/maintainability/static/tools.py verify

lint-static: static-tool-versions
	python3 scripts/maintainability/static/analysis.py all

verify-static-gates: static-tool-versions
	python3 scripts/maintainability/static/proof.py

diagnostic-tools:
	python3 scripts/maintainability/static/tools.py install --diagnostic

diagnostics:
	python3 scripts/maintainability/static/tools.py verify --diagnostic
	python3 scripts/maintainability/static/proof.py --diagnostic
	python3 scripts/maintainability/static/analysis.py diagnostics

tool-versions:
	./scripts/tooling/versions.sh

fmt: tool-versions
	@formatter_sources=$$(mktemp) || exit $$?; trap 'rm -f "$$formatter_sources"' EXIT; \
	go run ./cmd/source-inventory --kind go --allow-empty >"$$formatter_sources" || exit $$?; \
	if [ -s "$$formatter_sources" ]; then xargs -0 "$(GOFUMPT_BIN)" -w <"$$formatter_sources"; fi

fmt-check: tool-versions
	@formatter_sources=$$(mktemp) || exit $$?; trap 'rm -f "$$formatter_sources"' EXIT; \
	go run ./cmd/source-inventory --kind go --allow-empty >"$$formatter_sources" || exit $$?; \
	files=$$(if [ -s "$$formatter_sources" ]; then xargs -0 "$(GOFUMPT_BIN)" -l <"$$formatter_sources"; fi) || exit $$?; \
	if [ -n "$$files" ]; then \
		echo "ERROR: The following Go files are not formatted with gofumpt:" >&2; \
		echo "$$files" >&2; \
		echo "Action: Run 'make fmt' to format them." >&2; \
		exit 1; \
	fi

config-check: tool-versions
	"$(GOLANGCI_BIN)" config verify
	"$(GORELEASER_BIN)" check

vet: tool-versions
	go vet ./...

lint: tool-versions
	"$(GOLANGCI_BIN)" run ./...

verify-tooling-regressions: tool-versions
	./scripts/tooling/regressions.sh

verify-gates: tool-versions
	./scripts/tooling/lint.sh
	./scripts/tooling/regressions.sh

verify-skills:
	$(VERIFY_SKILLS)
	python3 -m unittest discover -s scripts/maintainability/skills/tests -t scripts -p 'test_*.py' -v

verify-diagram-checksums:
	@if command -v sha256sum >/dev/null 2>&1; then \
		cd diagrams && sha256sum -c SHA256SUMS; \
	elif command -v shasum >/dev/null 2>&1; then \
		cd diagrams && shasum -a 256 -c SHA256SUMS; \
	else \
		echo "ERROR: sha256sum or shasum is required to verify diagram integrity." >&2; \
		exit 1; \
	fi

verify-acceptance-ownership:
	$(VERIFY_ACCEPTANCE_OWNERSHIP)
	python3 -m unittest discover -s scripts/maintainability/ownership/tests -t scripts -p 'test_*.py' -v

skill-package-check:
	./scripts/installer_tests/package.sh

plugin-package-check:
	./scripts/plugin_tests/package.sh

.PHONY: check-docs check-organization
check-organization:
	go run ./cmd/check-organization

# Content validators use the project compiler, not the runtime tool/native matrix.
check-docs: check-organization
	$(VERIFY_SKILLS)
	$(MAKE) verify-diagram-checksums plugin-package-check
	python3 -m unittest discover -s scripts/maintainability/skills/tests -t scripts -p 'test_*.py' -v
	python3 -m unittest discover -s scripts/acceptance/skill_routing/tests/contracts -t scripts -p 'test_*.py' -v
	python3 -m unittest discover -s scripts/acceptance/native/tests -t scripts -p 'test_aggregate.py' -k test_public_option_docs_cover_ccr_required_model_and_effort -v
	go test -count=1 ./internal/app/nativecatalog -run '^TestProviderGuideMatchesNativeCatalog$$'

# -timeout is the per-test-binary aggregate hang watchdog, not a latency requirement;
# functional and cleanup deadlines stay inside each test.
# Process-heavy tests also live in app subpackages. On macOS keep them off
# the other suites and run one app test binary at a time under the longer watchdog.
# CI publishes the same partition of package names under each group's own key.
# GNU Make 3.81 ignores .SHELLFLAGS. Preserve failures from both stages of each pipeline.
test-race test-race-macos-base test-race-macos-app: tool-versions
	@set -o pipefail || exit $$?; \
	host=$$(uname -s) || exit $$?; \
	if [[ "$$host" != Darwin ]]; then \
	    [[ "$@" == test-race ]] || { echo "ERROR: $@ requires macOS" >&2; exit 1; }; \
	    echo "Running Go race tests (30m package watchdog)"; \
	    go test -race -json -count=1 -timeout=30m ./... | $(REQUIRE_GO_GUARDS); exit $$?; \
	fi; \
	app=$$(go list -race ./internal/app) || exit $$?; \
	packages=$$(go list -race ./...) || exit $$?; \
	other=(); application=(); found_app=false; \
	while IFS= read -r package; do \
	    if [[ "$$package" == "$$app" ]]; then found_app=true; application+=("$$package"); \
	    elif [[ "$$package" == "$$app/"* ]]; then application+=("$$package"); \
	    else other+=("$$package"); fi; \
	done <<< "$$packages"; \
	if [[ "$$found_app" != true || -z "$${other[0]:-}" ]]; then \
	    echo "ERROR: could not partition the app race suite from other Go packages" >&2; exit 1; \
	fi; \
	if [[ "$@" != test-race-macos-app ]]; then \
	    echo "Running Go race tests for other packages (30m package watchdog)"; \
	    go test -race -json -count=1 -timeout=30m "$${other[@]}" | $(REQUIRE_GO_GUARDS) base || exit $$?; \
	    group=base; \
	fi; \
	if [[ "$@" != test-race-macos-base ]]; then \
	    echo "Running internal/app race tests (45m package watchdog)"; \
	    go test -race -json -count=1 -p 1 -timeout=45m "$${application[@]}" | $(REQUIRE_GO_GUARDS) app || exit $$?; \
	    group=app; \
	fi; \
	if [[ "$@" != test-race && -n "$${GITHUB_OUTPUT:-}" ]]; then \
	    if command -v sha256sum >/dev/null 2>&1; then checksum=(sha256sum); else checksum=(shasum -a 256); fi; \
	    digest=$$({ printf 'base %s\n' "$${other[@]}"; printf 'app %s\n' "$${application[@]}"; } | LC_ALL=C sort | "$${checksum[@]}") || exit $$?; \
	    printf '%s=%s\n' "$$group" "$${digest%% *}" >> "$$GITHUB_OUTPUT" || exit $$?; \
	fi

# Every Python test below scripts, found once by standard discovery; check runs Python tests only here.
# The focused targets below stay for direct contributor and acceptance use.
test-python:
	python3 scripts/parallel_tests/cli.py

test-native-harness:
	python3 -m unittest discover -s scripts/acceptance -t scripts -p 'test_*.py' -v

test-evidence-tools:
	python3 -m unittest discover -s scripts/acceptance/native_evidence/tests -t scripts -p 'test_*.py' -v
	python3 -m unittest discover -s scripts/release_tests -t scripts -p 'test_*.py' -v
	python3 -m unittest discover -s scripts/maintainability/workflow -t scripts -p 'test_discovery.py' -v
	python3 -m unittest discover -s scripts/acceptance/skill_routing/tests/candidate -t scripts -p 'test_*.py' -v

build: tool-versions
	@mkdir -p bin dist/delegate-darwin-amd64 dist/delegate-darwin-arm64 dist/delegate-linux-amd64 dist/delegate-linux-arm64
	CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o bin/delegate ./cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o bin/delegate-run ./cmd/delegate-run
	CGO_ENABLED=0 go build -buildvcs=false -o bin/protocolfixture ./internal/testutil/protocolfixture
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-darwin-amd64/delegate ./cmd/delegate
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-darwin-amd64/delegate-run ./cmd/delegate-run
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-darwin-arm64/delegate ./cmd/delegate
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-darwin-arm64/delegate-run ./cmd/delegate-run
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-linux-amd64/delegate ./cmd/delegate
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-linux-amd64/delegate-run ./cmd/delegate-run
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-linux-arm64/delegate ./cmd/delegate
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -buildvcs=false -ldflags "-X main.version=dev" -o dist/delegate-linux-arm64/delegate-run ./cmd/delegate-run

smoke-cli: build
	./scripts/smoke-cli.sh
	@if [ -x /bin/bash ]; then \
		echo "Executing smoke test under /bin/bash..."; \
		/bin/bash ./scripts/smoke-cli.sh; \
	fi

.PHONY: tui-fixtures acceptance-tui
# Test-only CLIs retain the real application/TUI/lifecycle owners and replace
# only the provider boundary. The lifetime test binary owns native PTY signals.
tui-fixtures: tool-versions
	@mkdir -p bin/tui-task
	CGO_ENABLED=0 go build -buildvcs=false -o bin/tui-task/delegate ./internal/testutil/tuiprovider/cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -o bin/tui-task/delegate-run ./internal/testutil/tuiprovider/cmd/delegate-run
	CGO_ENABLED=0 go build -buildvcs=false -o bin/tui-task/provider ./internal/testutil/tuiprovider/cmd/provider
	CGO_ENABLED=0 go test -c -buildvcs=false -o bin/tui-native ./internal/lifetime

acceptance-tui: build tui-fixtures
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/tui-acceptance.XXXXXX") || exit $$?; \
	receipt_dir="$$receipt_dir/proof"; \
	echo "Native TUI acceptance evidence: $$receipt_dir/receipt.json"; \
	python3 -m scripts.acceptance.tui.cli \
		--binary "$(BIN_DIR)/delegate" --control-helper "$(BIN_DIR)/tui-native" \
		--task-binary "$(BIN_DIR)/tui-task/delegate" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--output "$$receipt_dir"

acceptance-protocol: build
	./scripts/acceptance/protocol/run.sh

supervisor-fixtures: tool-versions
	@mkdir -p bin/harness-tools
	CGO_ENABLED=0 go build -buildvcs=false -o bin/harness-tools/delegate ./internal/testutil/harnesscli/cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -o bin/harness-tools/delegate-run ./internal/testutil/harnesscli/cmd/delegate-run
	CGO_ENABLED=0 go build -buildvcs=false -o bin/harness-tools/provider ./internal/testutil/fakeprovider/cmd/provider
	CGO_ENABLED=0 go build -buildvcs=false -o bin/harness-tools/pueue-fake ./internal/testutil/fakesupervisor/cmd/pueue
	CGO_ENABLED=0 go build -buildvcs=false -o bin/harness-tools/harnessprobe ./internal/testutil/harnessprobe
	CGO_ENABLED=0 go test -c -buildvcs=false -o bin/harness-tools/scheduler-fixture ./internal/scheduler

acceptance-supervisor: tool-versions
	./scripts/acceptance/supervisor/run.sh

acceptance-private-cli: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/private-cli-acceptance.XXXXXX") || exit $$?; \
	echo "Private CLI acceptance evidence: $$receipt_dir/receipt.json"; \
	python3 scripts/acceptance/private_cli/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--parallel-tasks 200 \
		--dispatch-workers 4 \
		--output "$$receipt_dir/receipt.json"

.PHONY: acceptance-scheduler acceptance-scheduler-upgrade acceptance-upgrade-chain
acceptance-scheduler: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/scheduler-acceptance.XXXXXX") || exit $$?; \
	echo "Scheduler acceptance output: $$receipt_dir/results"; \
	python3 scripts/acceptance/private_cli/scheduler/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--output "$$receipt_dir/results"

acceptance-scheduler-upgrade: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/scheduler-upgrade.XXXXXX") || exit $$?; \
	python3 -m scripts.acceptance.private_cli.scheduler.upgrade \
		--source-root "$(CURDIR)" --baseline all \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--output "$$receipt_dir/results"

acceptance-upgrade-chain: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/upgrade-chain.XXXXXX") || exit $$?; \
	python3 -m scripts.acceptance.private_cli.scheduler.recovery_chain \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--output "$$receipt_dir/results"

acceptance-private-cli-default-stop: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/private-cli-acceptance.XXXXXX") || exit $$?; \
	echo "Default stop acceptance evidence: $$receipt_dir/receipt.json"; \
	python3 scripts/acceptance/private_cli/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--scenario default-stop \
		--parallel-tasks 3 \
		--runtime-only \
		--output "$$receipt_dir/receipt.json"

.PHONY: task-inventory-fixture
task-inventory-fixture: tool-versions
	go test -c -o "$(BIN_DIR)/task-inventory-fixture" ./internal/taskdir

.PHONY: nested-survival-fixture acceptance-nested-survival
nested-survival-fixture: tool-versions
	go test -c -o "$(BIN_DIR)/nested-lifetime-fixture" ./internal/lifetime

# The expectation is an assertion, never a backend selector. Exact Linux proof
# is requested explicitly; normal CI hosts assert their cooperative backend.
acceptance-nested-survival: nested-survival-fixture
	@for topology in shared-warm other-warm other-cold; do \
		receipt_dir=$$(mktemp -d "$(BIN_DIR)/nested-survival.XXXXXX") || exit $$?; \
		echo "Nested survival $$topology evidence: $$receipt_dir/receipt.json"; \
		python3 scripts/acceptance/private_cli/cli.py \
			--source-root "$(CURDIR)" \
			--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
			--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
			--scenario nested-survival --nested-topology "$$topology" \
			--nested-cpu-guard "$${DELEGATE_NESTED_CPU_GUARD:-true}" \
			--expected-backend "$${DELEGATE_NESTED_EXPECTED_BACKEND:-process-group}" \
			--native-fixture "$(BIN_DIR)/nested-lifetime-fixture" \
			--parallel-tasks 3 --dispatch-workers 1 --runtime-only \
			--output "$$receipt_dir/receipt.json" || exit $$?; \
	done
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/nested-survival.XXXXXX") || exit $$?; \
	echo "Nested refused leader evidence: $$receipt_dir/receipt.json"; \
	python3 scripts/acceptance/private_cli/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--scenario nested-refused-leader --nested-topology shared-warm \
		--nested-cpu-guard "$${DELEGATE_NESTED_CPU_GUARD:-true}" \
		--expected-backend "$${DELEGATE_NESTED_EXPECTED_BACKEND:-process-group}" \
		--native-fixture "$(BIN_DIR)/nested-lifetime-fixture" \
		--parallel-tasks 3 --dispatch-workers 1 --runtime-only \
		--output "$$receipt_dir/receipt.json"

acceptance-supervisor-handoff: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/private-cli-acceptance.XXXXXX") || exit $$?; \
	echo "Supervisor handoff acceptance evidence: $$receipt_dir/receipt.json"; \
	python3 scripts/acceptance/private_cli/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--scenario external-inspection-handoff \
		--parallel-tasks 2 \
		--dispatch-workers 2 \
		--output "$$receipt_dir/receipt.json"

acceptance-supervisor-upgrade-recovery: tool-versions
	@receipt_dir=$$(mktemp -d "$(BIN_DIR)/private-cli-acceptance.XXXXXX") || exit $$?; \
	echo "Supervisor upgrade recovery evidence: $$receipt_dir/receipt.json"; \
	python3 scripts/acceptance/private_cli/cli.py \
		--source-root "$(CURDIR)" \
		--pueue "$${DELEGATE_TEST_PUEUE:-$(BIN_DIR)/test-supervisor/pueue}" \
		--pueued "$${DELEGATE_TEST_PUEUED:-$(BIN_DIR)/test-supervisor/pueued}" \
		--scenario supervisor-upgrade-recovery --parallel-tasks 2 \
		--output "$$receipt_dir/receipt.json"

# Fixture-only managed workspace regressions (lifecycle, lineage, checkpoint); not real provider acceptance.
# Each scenario writes its own receipt under bin/managed-workspace-acceptance.XXXXXX; the script owns cleanup.
acceptance-workspaces: tool-versions
	@for scenario in lifecycle lineage checkpoint; do \
		receipt_dir=$$(mktemp -d "$(BIN_DIR)/managed-workspace-acceptance.XXXXXX") || exit $$?; \
		echo "Managed workspace $$scenario acceptance evidence: $$receipt_dir/receipt.json"; \
		python3 scripts/acceptance/workspaces/cli.py \
			--source-root "$(CURDIR)" \
			--scenario "$$scenario" \
			--output "$$receipt_dir/receipt.json" || exit $$?; \
	done

acceptance-agy: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh antigravity:print

codex-acceptance-tools: tool-versions
	@mkdir -p bin/codex-acceptance
	CGO_ENABLED=0 go build -buildvcs=false -o bin/codex-acceptance/delegate ./internal/testutil/codexacceptance/cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -o bin/codex-acceptance/delegate-run ./internal/testutil/codexacceptance/cmd/delegate-run

acceptance-codex: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh codex:exec

acceptance-codex-timeout-resume: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh codex:exec --permission workspace-write --scenario timeout-resume

acceptance-codex-review: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh codex:review

claude-acceptance-tools: tool-versions
	@mkdir -p bin/claude-acceptance
	CGO_ENABLED=0 go build -buildvcs=false -o bin/claude-acceptance/delegate ./internal/testutil/claudeacceptance/cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -o bin/claude-acceptance/delegate-run ./internal/testutil/claudeacceptance/cmd/delegate-run

acceptance-claude: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh claude:print

acceptance-claude-interactive: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh claude:print --permission read-only --scenario interactive

acceptance-pi: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh pi:json

acceptance-pi-guidance: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh pi:json --permission workspace-write --scenario guidance

acceptance-opencode: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/run.sh opencode:run

# Individual native gates return 2 when the executable, supervisor, or native
# login prerequisite is unavailable. The aggregate keeps that explicit state
# neutral while still failing on a real acceptance failure (exit 1).
acceptance-native: build test-native-harness nested-survival-fixture task-inventory-fixture
	./scripts/acceptance/native/aggregate.sh

.PHONY: acceptance-independent-startup acceptance-independent-startup-prepared
acceptance-independent-startup: tool-versions
	./scripts/pueue_assets/install.sh
	$(MAKE) acceptance-independent-startup-prepared

acceptance-independent-startup-prepared: tool-versions
	DELEGATE_INDEPENDENT_EXPECTED_BACKEND="$${DELEGATE_INDEPENDENT_EXPECTED_BACKEND:?set the expected native backend}" \
	DELEGATE_TEST_PUEUE="$(BIN_DIR)/test-supervisor/pueue" \
	DELEGATE_TEST_PUEUED="$(BIN_DIR)/test-supervisor/pueued" \
	go test -race -count=1 -timeout=4m -v \
		-run '^TestIndependentStartup(NativeProof|PeerProof)$$' \
		./internal/lifetime ./internal/scheduler/host
	# Check native identity and shutdown leases before resident fixtures.
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(SameProcess|NewProcessRefRejectsMalformedRecognizedDarwinTokens|DarwinProcessPresent|ProcessGroupObservesStartedZombieBeforeWait|NestedNativeObservationPreservesCallerContext)' ./internal/lifetime ./internal/lifetime/process ./internal/lifetime/processwatch
	DELEGATE_SHUTDOWN_LEASE_PROOF=1 \
	DELEGATE_SHUTDOWN_LEASE_PUEUE="$(BIN_DIR)/test-supervisor/pueue" \
	go test -race -count=1 -timeout=4m -v -run '^TestShutdownLease' ./internal/lifetime ./internal/lifetime/testsupport/descriptors ./internal/lifetime/testsupport/exitwatch ./internal/lifetime/testsupport/leasefixture ./internal/lifetime/testsupport/pueuefixture
	go build -buildvcs=false -o "$(BIN_DIR)/test-supervisor/delegate-run" ./cmd/delegate-run
	go test -c -race -o "$(BIN_DIR)/test-supervisor/private-control-fixture.test" ./internal/pueue
	DELEGATE_SHUTDOWN_LEASE_PROOF=1 \
	DELEGATE_SHUTDOWN_LEASE_PUEUE="$(BIN_DIR)/test-supervisor/pueue" \
	DELEGATE_SHUTDOWN_LEASE_CONTROL_FIXTURE="$(BIN_DIR)/test-supervisor/private-control-fixture.test" \
	DELEGATE_SHUTDOWN_LEASE_CONTROL_OWNER="$(BIN_DIR)/test-supervisor/delegate-run" \
	go test -race -count=1 -timeout=4m -v -run '^TestManagedShutdownLease' ./internal/lifetime
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(Infrastructure|Lease|Adopt|CloseSerializesWithBorrower|Origin|ReadOrigin|Startup|OwnerPublication|OwnerJournal|RootPin|IntentJournal|Context|IntentRequires|Endpoint|DecodeStrictByteSlice|WithoutProcessScopeMarker|ConfigureProcessScopeEnvironment)' \
		./internal/taskdir ./internal/controlrecord ./internal/task/prooferr ./internal/lifetime/scopeenv ./internal/supervisor/control ./internal/supervisor/control/internal/launchcontext ./internal/taskdir/internal/rootidentity ./internal/taskdir/origininventory
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(ContinuationPair|ResolveSavedSupervisorClient|AcceptedSupervisorPair|ControlContinuation|ControlRuntimeSaved|RecoveryCandidate|PrepareAdmissionSupervisorAcceptsCompatibleDaemonBeforeScheduling|PrivateAdmissionRuntimeRefusesDifferentLogicalGenerationWithoutAuthorization|PrepareTaskSupervisorDefersCompatibleRuntimeMaintenance|ReadTaskMetadataSupervisor|RoutedCleanup)' \
		./internal/supervisor/installation ./internal/supervisor/selection ./internal/supervisor/control ./internal/supervisor/binding ./internal/supervisor/binding/recovery ./internal/tasklifecycle/admissioncleanup
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(PublicContinuation|InfrastructureEstablishmentHost|InfrastructureRouting|ModelDiscoveryPrivatePreparationUsesCapturedRoutingFault|ModelDiscoveryCleanupRetainsRoutingStore|SchedulerObservationCleanupRetainsRoutingStore|SchedulerCleanup|SchedulerObserveRetains|SchedulerDispatchRetains|RoutedManualMigration|ManualMigrationReport)' ./internal/app ./internal/app/infrastructurehost ./internal/app/infrastructurehost/outsidehost ./internal/app/infrastructurehost/ownercontact ./internal/app/infrastructurehost/helperrefresh ./internal/app/supervisormigration ./internal/app/schedulerloop ./internal/app/modeldiscovery ./internal/app/schedulercleanup
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(Scheduler(CleanupUnresolved|TaskCleanupMarker|SelectedResult|RunJoinsRemainingWorker)|Host(PermanentChildFault|CleanupFrame|UnverifiedCleanup|ReportsOneCleanup))' \
		./internal/scheduler/runtime ./internal/scheduler/host
	go test -race -count=1 -timeout=4m -v \
		-run '^Test(ObservePrivateRestore|PrivateRestore|ProbeSavedPrivateCompatible|ProbeSavedPrivateTaskObservation|ExactPrivatePairComparisonReadFaultStaysHard|PrivateAdmissionRuntime|CheckPrivateAdmissionRuntime|PrivateBootstrap|ManagedShutdown|LegacyUnscopedShutdown|StopRecoveredWithinBootstrap|BootstrapCleanup|FinishPrivateBootstrap|RetainBootstrapLock)' ./internal/pueue ./internal/pueue/internal/restorearchive ./internal/pueue/internal/restorestream ./internal/pueue/internal/generationphase
	# Bound each serial infrastructure test binary without changing native deadlines.
	# Keep subtests with their parent. The final complement also runs new names.
	go test -race -count=1 -timeout=4m -v -run '^TestOwner[A-M]' ./internal/supervisor/infrastructure/...
	go test -race -count=1 -timeout=4m -v -run '^TestOwner([^A-M]|$$)' ./internal/supervisor/infrastructure/...
	go test -race -count=1 -timeout=4m -v -run '^Test[RS]' ./internal/supervisor/infrastructure/...
	go test -race -count=1 -timeout=4m -v -skip '^Test(Owner|[RS])' ./internal/supervisor/infrastructure/...

acceptance-native-lifetime: tool-versions
	python3 -m unittest discover -s scripts/acceptance/native_lifetime/tests -t scripts -p 'test_*.py' -v
	python3 scripts/acceptance/native_lifetime/cli.py --output "$${DELEGATE_NATIVE_LIFETIME_RECEIPT:-bin/native-lifetime-proof/receipt.json}"

# Note: vuln requires access to the public vulnerability database (https://vuln.go.dev);
# the mandatory behavioral and unit tests remain hermetic.
vuln: tool-versions
	"$(GOVULN_BIN)" ./...

check:
	$(MAKE) lint-static verify-static-gates
	$(MAKE) check-platform

check-platform check-platform-macos-base:
	$(MAKE) tool-versions
	$(MAKE) check-organization
	$(VERIFY_SKILLS)
	$(MAKE) verify-diagram-checksums
	$(VERIFY_ACCEPTANCE_OWNERSHIP)
	$(MAKE) plugin-package-check
	$(MAKE) skill-package-check
	$(MAKE) fmt-check
	$(MAKE) config-check
	$(MAKE) vet
	$(MAKE) lint
	$(MAKE) verify-gates
	$(MAKE) $(if $(filter check-platform,$@),test-race,test-race-macos-base)
	$(MAKE) test-python
	$(MAKE) smoke-cli acceptance-tui
	$(MAKE) vuln

.PHONY: inspection-fixtures acceptance-inspection
inspection-fixtures: tool-versions
	@mkdir -p bin/inspection-fixture
	CGO_ENABLED=0 go build -buildvcs=false -o bin/inspection-fixture/delegate ./internal/testutil/inspectionfixture/cmd/delegate
	CGO_ENABLED=0 go build -buildvcs=false -o bin/inspection-fixture/delegate-run ./internal/testutil/inspectionfixture/cmd/delegate-run
	CGO_ENABLED=0 go build -buildvcs=false -o bin/inspection-fixture/inspection-helper ./internal/testutil/inspectionfixture/cmd/inspection-helper
	CGO_ENABLED=0 go build -buildvcs=false -o bin/inspection-fixture/provider ./internal/testutil/fakeprovider/cmd/provider

acceptance-inspection: tool-versions test-native-harness
	./scripts/acceptance/inspections/run.sh

.PHONY: acceptance-remote acceptance-remote-prepared
acceptance-remote: tool-versions
	./scripts/pueue_assets/install.sh
	$(MAKE) acceptance-remote-prepared

acceptance-remote-prepared: tool-versions
	@mkdir -p "$(BIN_DIR)/remote-acceptance"
	@run_directory=$$(mktemp -d "$(BIN_DIR)/remote-acceptance/run.XXXXXXXX") || exit $$?; \
	python3 scripts/acceptance/remote/cli.py --build \
		--candidate "$$run_directory/installation" \
		--supervisor "$(BIN_DIR)/test-supervisor/pueue" \
		--output "$$run_directory/evidence"
