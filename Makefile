BUILD_DIR  ?= build
BUILD_TARGET ?= $(BUILD_DIR)/mibee-nvr

RPi_HOST ?= user@your-rpi-host
RPi_BIN  := /mnt/data/nvr/bin/mibee-nvr
RPi_SRV  := mibee-nvr

# Docker image registry
DOCKER_REGISTRY ?= ghcr.io/mi-bee-studio/mibee-nvr
# Binary version: tag if on tag, else <tag>-<n>-g<hash>[-dirty]; 'dev' outside git.
VERSION := $(shell git describe --tags --always --dirty --match "v[0-9]*" 2>/dev/null || echo "dev")
# Linker flags shared by all build targets. Release workflow overrides appVersion via github.ref_name.
LDFLAGS := -s -w -X main.appVersion=$(VERSION)
# -trimpath is a go-build flag (NOT a linker flag) — drops absolute paths from the binary for reproducible builds.
GO_BUILD_FLAGS := -trimpath
CONTAINER_RUNTIME := $(shell command -v docker 2>/dev/null || command -v podman 2>/dev/null)


frontend:
	cd web && npm run build
	# Wipe ALL generated frontend output (not just assets/) so stale hashed
	# files from previous builds can't accumulate. embed.go re-includes the
	# directory at compile time, so an empty-then-refill is safe.
	rm -rf internal/ui/static/assets internal/ui/static/ort internal/ui/static/ort.min.js \
	       internal/ui/static/index.html internal/ui/static/manifest.json \
	       internal/ui/static/favicon.svg internal/ui/static/icons.svg internal/ui/static/sw.js
	cp -r web/dist/* internal/ui/static/

build: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(BUILD_TARGET) ./cmd/mibee-nvr/



test:
	go test -race ./...

test-verbose:
	go test -race -v ./...

test-short:
	go test -race -short ./...

cross: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(BUILD_DIR)/mibee-nvr-arm64 ./cmd/mibee-nvr/


cross-armv7: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(BUILD_DIR)/mibee-nvr-armv7 ./cmd/mibee-nvr/

# Desktop targets (windows/darwin): pure-Go builds for running the NVR on a
# PC — the web SPA is the UI (user-ruled 2026-09-18: no native desktop app).
# windowsgui: tray app without a console — desktop launches never get a cmd
# window (terminal output via AttachConsole, internal/install/console_windows.go).
cross-windows: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS) -H windowsgui" -o $(BUILD_DIR)/mibee-nvr-windows-amd64.exe ./cmd/mibee-nvr/

cross-darwin-arm64: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(BUILD_DIR)/mibee-nvr-darwin-arm64 ./cmd/mibee-nvr/

cross-darwin-amd64: frontend
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build $(GO_BUILD_FLAGS) -ldflags="$(LDFLAGS)" -o $(BUILD_DIR)/mibee-nvr-darwin-amd64 ./cmd/mibee-nvr/

cross-desktop: cross-windows cross-darwin-arm64 cross-darwin-amd64

lint:
	golangci-lint run

lint-install:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

clean:
	rm -rf $(BUILD_DIR) web/dist .build-tmp
install: build
	mkdir -p /mnt/data/nvr/bin
	cp $(BUILD_TARGET) /mnt/data/nvr/bin/

install-service: install
	cp deploy/mibee-nvr.service /etc/systemd/system/
	systemctl daemon-reload
	systemctl enable mibee-nvr

uninstall-service:
	systemctl stop mibee-nvr || true
	systemctl disable mibee-nvr || true
	rm -f /etc/systemd/system/mibee-nvr.service
	systemctl daemon-reload

# ---- Docker / Container Image ----

# Build native-arch container image (multi-stage, requires network for base image pulls)
docker-build:
	$(CONTAINER_RUNTIME) build -t $(DOCKER_REGISTRY):$(VERSION) -f deploy/docker/Dockerfile .

# Build arm64 container image (cross-compiled inside Docker, no QEMU needed).
# The multi-arch Dockerfile cross-compiles the Go binary on the host arch and
# pulls the prebuilt multi-arch base image — no QEMU emulation required.
docker-build-arm64:
	$(CONTAINER_RUNTIME) build --platform linux/arm64 -f deploy/docker/Dockerfile \
		-t $(DOCKER_REGISTRY):$(VERSION)-arm64 .

# Build both amd64 and arm64 images
docker-build-all: docker-build docker-build-arm64

# Push images to registry
docker-push:
	$(CONTAINER_RUNTIME) push $(DOCKER_REGISTRY):$(VERSION)

docker-push-arm64:
	$(CONTAINER_RUNTIME) push $(DOCKER_REGISTRY):$(VERSION)-arm64

docker-push-all: docker-push docker-push-arm64

# Build and push in one shot
docker-release: docker-build-all docker-push-all

# ---- Deploy to RPi ----

deploy: cross
	@echo "=== Deploying to $(RPi_HOST) ==="
	ssh $(RPi_HOST) "sudo systemctl stop $(RPi_SRV) || true"
	ssh $(RPi_HOST) "cp $(RPi_BIN) $(RPi_BIN).bak || true"
	scp $(BUILD_DIR)/mibee-nvr-arm64 $(RPi_HOST):/tmp/mibee-nvr-new
	ssh $(RPi_HOST) "mv /tmp/mibee-nvr-new $(RPi_BIN) && chmod +x $(RPi_BIN)"
	ssh $(RPi_HOST) "sudo systemctl start $(RPi_SRV)"
	@echo "=== Deploy complete. Checking... ==="
	@sleep 2
	$(MAKE) deploy-check

rollback:
	@echo "=== Rolling back on $(RPi_HOST) ==="
	ssh $(RPi_HOST) "sudo systemctl stop $(RPi_SRV) || true"
	ssh $(RPi_HOST) "cp $(RPi_BIN).bak $(RPi_BIN) && chmod +x $(RPi_BIN)"
	ssh $(RPi_HOST) "sudo systemctl start $(RPi_SRV)"
	@echo "=== Rollback complete ==="

deploy-check:
	@ssh $(RPi_HOST) "sudo systemctl is-active $(RPi_SRV)" && echo "✅ Service active" || echo "❌ Service not active"
	@curl -sf http://$(RPi_HOST)/api/health && echo "✅ Health check passed" || echo "❌ Health check failed"

# ---- Model Download ----

download-model-local: build
	@echo "=== Downloading AI model locally ==="
	$(BUILD_TARGET) download-model -config mibee-nvr.yaml

download-model: cross
	@echo "=== Downloading AI model on $(RPi_HOST) ===
	ssh $(RPi_HOST) "sudo systemctl stop $(RPi_SRV) || true"
	$(MAKE) download-model-local
	scp $(BUILD_DIR)/mibee-nvr-arm64 $(RPi_HOST):/tmp/mibee-nvr-new
	ssh $(RPi_HOST) "sudo mkdir -p /mnt/data/nvr/models"
	ssh $(RPi_HOST) "mv /tmp/mibee-nvr-new $(RPi_BIN) && chmod +x $(RPi_BIN)"
	ssh $(RPi_HOST) "$(RPi_BIN) download-model -config /mnt/data/nvr/mibee-nvr.yaml"
	ssh $(RPi_HOST) "sudo systemctl start $(RPi_SRV)"


.PHONY: frontend build test test-verbose test-short cross cross-armv7 cross-windows cross-darwin-arm64 cross-darwin-amd64 cross-desktop lint clean install install-service uninstall-service
.PHONY: docker-build docker-build-arm64 docker-build-all docker-push docker-push-arm64 docker-push-all docker-release
.PHONY: download-model download-model-local deploy rollback deploy-check
.PHONY: bench bench-install bench-compare
# --- Performance baselines (#1232) ------------------------------------------
# Numbers are machine-specific: keep one baseline per host and never commit it.
# Compare only runs from the same machine (and ideally the same Go version).
BENCH_PKGS   := ./internal/merge ./internal/storage ./internal/muxer ./internal/recorder
BENCH_BASE   ?= benchmarks/base.txt
BENCH_LATEST ?= benchmarks/latest.txt
BENCH_COUNT  ?= 3

bench:
	@mkdir -p benchmarks
	go test -run '^$$' -bench . -benchmem -count=$(BENCH_COUNT) -timeout 30m $(BENCH_PKGS) | tee $(BENCH_LATEST)

bench-install:
	go install golang.org/x/perf/cmd/benchstat@latest

bench-compare:
	@test -f $(BENCH_BASE) || { echo "missing $(BENCH_BASE): run 'make bench', review $(BENCH_LATEST), then copy it to $(BENCH_BASE)"; exit 1; }
	benchstat $(BENCH_BASE) $(BENCH_LATEST)
