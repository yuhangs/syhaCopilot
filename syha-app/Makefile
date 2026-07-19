.PHONY: build dev test test-go test-frontend clean install-frontend lint-go lint-frontend lint build-all build-frontend
.PHONY: go-mod-tidy install-wails ci help

# Application name
APP_NAME = syha

# Build output directory
BUILD_DIR = build

# Plugins directory (bundled runtime dependencies: Chromium, etc.)
PLUGINS_DIR = plugins

# ============================================================
# Mirror / Proxy Configuration
# ============================================================
export GOPROXY = https://mirrors.tencent.com/go/,direct

# ============================================================
# Build tags required by Wails v2 runtime
# ============================================================
WAILS_TAGS = desktop,production
WAILS_LDFLAGS = -s -w

# ============================================================
# OS detection
# ============================================================
OS := $(shell go env GOOS 2>/dev/null || echo "unknown")
ARCH := $(shell go env GOARCH 2>/dev/null || echo "amd64")

ifeq ($(OS),windows)
	EXE_EXT = .exe
	RM = cmd /c del /q /f
	RMDIR = cmd /c rmdir /s /q
	MKDIR = cmd /c mkdir
	CP = xcopy /e /y /q
	WAILS_LDFLAGS += -H windowsgui
else
	EXE_EXT =
	RM = rm -rf
	RMDIR = rm -rf
	MKDIR = mkdir -p
	CP = cp -r
endif

BINARY = $(BUILD_DIR)/$(APP_NAME)$(EXE_EXT)

# ============================================================
# Default target
# ============================================================
all: build

# ============================================================
# Install frontend dependencies
# ============================================================
install-frontend:
	@echo "Installing frontend dependencies..."
	cd frontend && npm install --prefer-offline

# ============================================================
# Build frontend only
# ============================================================
build-frontend:
	@echo "Building frontend (tsc + vite)..."
	cd frontend && npm run build

# ============================================================
# Sync frontend build output for cmd/syha embed path
# ============================================================
build-frontend-sync: build-frontend
	@echo "Syncing frontend dist to cmd/syha embed path..."
	$(RMDIR) cmd\syha\frontend\dist 2>/dev/null || true
	$(MKDIR) cmd\syha\frontend\dist
	$(CP) frontend\dist\* cmd\syha\frontend\dist\

# ============================================================
# Build for current platform (using wails build)
# ============================================================
build: install-frontend
	@echo "Building $(APP_NAME) for $(OS)/$(ARCH)..."
	@if command -v wails >/dev/null 2>&1; then \
		echo "  Using wails build..."; \
		wails build; \
		echo "  Copying binary to $(BINARY)..."; \
		cp build/bin/$(APP_NAME)$(EXE_EXT) $(BINARY) 2>/dev/null || true; \
	else \
		echo "  wails CLI not found, using go build with Wails tags..."; \
		$(MAKE) build-frontend-sync; \
		go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS)" -o $(BINARY) ./cmd/syha; \
	fi
	@if [ -d "$(PLUGINS_DIR)" ] && [ "$$(ls -A $(PLUGINS_DIR) 2>/dev/null)" ]; then \
		echo "  Bundling plugins..."; \
		PLUGIN_TARGET="build/bin/plugins"; \
		rm -rf "$$PLUGIN_TARGET" 2>/dev/null || true; \
		cp -r $(PLUGINS_DIR) "$$PLUGIN_TARGET"; \
		echo "  Plugins bundled to $$PLUGIN_TARGET"; \
	else \
		echo "  No plugins to bundle (run 'make download-plugins' first)"; \
	fi
	@echo "Build complete: $(BINARY)"

# ============================================================
# Cross-compile for all platforms
# ============================================================
build-all: install-frontend build-frontend-sync
	@echo "Building for all platforms..."
	@mkdir -p $(BUILD_DIR)
	@CGO_ENABLED=1 GOOS=darwin  GOARCH=amd64 go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS)" -o $(BUILD_DIR)/$(APP_NAME)-darwin-amd64  ./cmd/syha
	@CGO_ENABLED=1 GOOS=darwin  GOARCH=arm64 go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS)" -o $(BUILD_DIR)/$(APP_NAME)-darwin-arm64  ./cmd/syha
	@CGO_ENABLED=1 GOOS=windows GOARCH=amd64 go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS) -H windowsgui" -o $(BUILD_DIR)/$(APP_NAME)-windows-amd64.exe ./cmd/syha
	@CGO_ENABLED=1 GOOS=linux   GOARCH=amd64 go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS)" -o $(BUILD_DIR)/$(APP_NAME)-linux-amd64   ./cmd/syha
	@CGO_ENABLED=1 GOOS=linux   GOARCH=arm64 go build -tags "$(WAILS_TAGS)" -ldflags "$(WAILS_LDFLAGS)" -o $(BUILD_DIR)/$(APP_NAME)-linux-arm64   ./cmd/syha
	@echo "All platform builds complete"

# ============================================================
# Development mode (hot reload)
# ============================================================
dev:
	@echo "Starting development mode..."
	wails dev

# ============================================================
# Testing
# ============================================================
test-go:
	go test ./internal/... -v -cover

test-frontend:
	cd frontend && npm run test

test: test-go test-frontend

# ============================================================
# Linting
# ============================================================
lint-go:
	go vet ./...

lint-frontend:
	cd frontend && npx tsc --noEmit

lint: lint-go lint-frontend

# ============================================================
# Clean
# ============================================================
clean:
	$(RMDIR) $(BUILD_DIR) 2>/dev/null || true
	$(RMDIR) frontend\dist 2>/dev/null || true
	$(RMDIR) frontend\node_modules 2>/dev/null || true
	$(RMDIR) cmd\syha\frontend 2>/dev/null || true
	@echo "Note: plugins/ directory preserved (re-download with 'make download-plugins')"

# ============================================================
# Download runtime plugins (Chromium + Playwright driver)
# ============================================================
DRIVER_DIR = $(PLUGINS_DIR)/driver

# Playwright driver version (must match playwright-go version in go.mod).
# playwright-go v0.5700.1  -->  driver v1.57.0  -->  chromium-1200
PW_DRIVER_VER = 1.57.0

download-plugins:
	@echo "=== Step 1: Download Chromium browser (Playwright $(PW_DRIVER_VER)) ==="
	@$(MKDIR) $(PLUGINS_DIR)
	@# IMPORTANT: Must use the SAME Playwright version as the driver (v1.57.0),
	@# otherwise the browser version (e.g. chromium-1200 vs chromium-1228) won't match.
	@PLAYWRIGHT_BROWSERS_PATH=../$(PLUGINS_DIR) \
		PLAYWRIGHT_DOWNLOAD_MIRROR=https://npmmirror.com/mirrors/playwright \
		npx playwright@$(PW_DRIVER_VER) install chromium
	@echo "Chromium ($(PW_DRIVER_VER)) downloaded to $(PLUGINS_DIR)/"
	@echo ""
	@echo "=== Step 2: Download Playwright driver (Node.js + CLI) ==="
	@export PLAYWRIGHT_DOWNLOAD_HOST=https://npmmirror.com/mirrors/playwright && \
		export PLAYWRIGHT_DRIVER_PATH=$(DRIVER_DIR) && \
		$(MKDIR) $(DRIVER_DIR) && \
		cd $(PROJECT_DIR) && \
		go run github.com/playwright-community/playwright-go/cmd/playwright@v0.5700.1 --version
	@echo "Driver downloaded to $(DRIVER_DIR)/"
	@echo ""
	@echo "=== $(PLUGINS_DIR) contents ==="
	@du -sh $(PLUGINS_DIR)/
go-mod-tidy:
	@echo "Running go mod tidy..."
	go mod tidy

# ============================================================
# Install Wails CLI
# ============================================================
install-wails:
	@echo "Installing Wails v2 CLI..."
	go install github.com/wailsapp/wails/v2/cmd/wails@latest

# ============================================================
# CI pipeline
# ============================================================
ci: lint test build
	@echo "CI pipeline complete"

# ============================================================
# Help
# ============================================================
help:
	@echo "syha Desktop Application - Build System (langchaingo v4.0)"
	@echo ""
	@echo "Usage: make [target]"
	@echo ""
	@echo "Build Targets:"
	@echo "  build              Build desktop app (wails build)"
	@echo "  build-all          Cross-compile for all platforms"
	@echo "  build-frontend     Build frontend only"
	@echo ""
	@echo "Development:"
	@echo "  dev                Start in development mode (hot reload)"
	@echo ""
	@echo "Testing:"
	@echo "  test               Run all tests"
	@echo "  test-go            Run Go tests"
	@echo "  test-frontend      Run frontend tests"
	@echo ""
	@echo "Quality:"
	@echo "  lint               Run all linters"
	@echo "  ci                 Full CI pipeline"
	@echo ""
	@echo "Dependencies:"
	@echo "  install-frontend   Install npm dependencies"
	@echo "  install-wails      Install Wails v2 CLI"
	@echo "  go-mod-tidy        Run go mod tidy"
	@echo ""
	@echo "Utilities:"
	@echo "  clean              Remove all build artifacts"
