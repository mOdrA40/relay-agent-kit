SHELL := sh
.DEFAULT_GOAL := check
export GOTOOLCHAIN := go1.27.5

# Only the Windows checkout uses the local Docker Desktop cache. Run once
# per Make invocation, independently of fixture cleanup and live services.
ifeq ($(OS),Windows_NT)
.PHONY: relay-cache-maintenance
test-integration test-local test-internal test-internal-recovery test-laptop test-journal bench-laptop staging recovery release-laptop-windows: | relay-cache-maintenance
relay-cache-maintenance:
	@powershell.exe -NoProfile -NonInteractive -File deploy/laptop/build-cache.ps1 -Automatic -Apply
endif

.PHONY: check fmt-check generate generate-check lint test test-race test-integration test-fuzz vuln build smoke bench staging recovery monitoring-check release release-check

check: fmt-check generate-check lint test test-race vuln build
	go mod tidy -diff
	go mod verify
	go list -m all >/dev/null

fmt-check:
	@files=$$(gofmt -l cmd db internal examples tools) && { test -z "$$files" || { echo "$$files"; exit 1; }; }

generate:
	@test "$$(sqlc version)" = v1.31.1
	sqlc generate

generate-check:
	@test "$$(sqlc version)" = v1.31.1
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp -R db sqlc.yaml "$$tmp/"; (cd "$$tmp" && sqlc generate); \
	diff -ru internal/store/db "$$tmp/internal/store/db"

lint:
	go vet ./...
	@golangci-lint version | grep -F 'version 2.16.0 '
	golangci-lint run ./...

test:
	go test -count=1 ./...

test-race:
	go test -race -count=1 ./...

# Explicit local alternative. Keep the native test-race gate unchanged.
.PHONY: test-race-docker
test-race-docker:
	docker --context desktop-linux buildx build --no-cache-filter race --output=type=cacheonly --progress=plain -f tests/race.Dockerfile .
ifeq ($(OS),Windows_NT)
	go test -race -count=1 ./tools/laptop ./tools/observe
endif

test-integration:
	sh tests/integration/with-cleanup.sh go test -tags=integration -count=1 -timeout=3m ./...
	sh tests/integration/m0.sh "$(MAKE)"

test-fuzz:
	go test ./internal/webhook -run '^$$' -fuzz '^FuzzDestinationPolicy$$' -fuzztime=5s -parallel=2
	go test ./internal/webhook -run '^$$' -fuzz '^FuzzRetryAfterBounds$$' -fuzztime=5s -parallel=2
	go test ./internal/webhook -run '^$$' -fuzz '^FuzzSignatureReference$$' -fuzztime=5s -parallel=2

vuln:
	@govulncheck -version | grep -F 'Scanner: govulncheck@v1.11.0'
	govulncheck ./...

build:
	go build -trimpath -buildvcs=false -o bin/ ./cmd/...

smoke:
	docker compose exec -T api /bin/relay-api healthcheck
	docker compose exec -T worker /bin/relay-worker healthcheck

bench:
	sh bench/run.sh

staging:
	sh tests/integration/staging.sh

recovery:
	sh tests/integration/staging.sh recovery

monitoring-check:
	sh deploy/monitoring/check.sh

release:
	go run ./tools/release

release-check: release
	go run ./tools/release -check

.PHONY: release-smoke release-laptop-windows
release-laptop-windows: release-check
	bash tests/integration/laptop-windows.sh --kit

release-smoke: release-check
	sh tests/integration/release.sh

.PHONY: setup start stop restart doctor tenant key revoke backup test-local
setup start stop restart doctor tenant key revoke backup:
	@bash deploy/local/relay.sh $@

test-local:
	bash tests/integration/local.sh

INTERNAL_ACTIONS := internal-setup internal-start internal-stop internal-restart internal-doctor internal-tenant internal-key internal-revoke internal-backup internal-apply internal-list internal-cert
INTERNAL_ACTIONS += internal-backup-full internal-restore
INTERNAL_ACTIONS += internal-journal-init internal-journal-sync
INTERNAL_ACTIONS += internal-enable internal-disable internal-status internal-reconcile internal-scheduled-backup
.PHONY: test-laptop bench-laptop
.PHONY: test-journal
test-journal:
	bash tests/integration/journal.sh

bench-laptop:
	bash tests/integration/internal.sh capacity

test-laptop:
	bash tests/integration/laptop.sh
.PHONY: $(INTERNAL_ACTIONS) test-internal test-internal-recovery
$(INTERNAL_ACTIONS):
	@bash deploy/local/relay.sh $@

test-internal:
	bash tests/integration/internal.sh

test-internal-recovery:
	bash tests/integration/internal-recovery.sh
