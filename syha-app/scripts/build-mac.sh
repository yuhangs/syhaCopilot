#!/bin/bash
# ============================================================
# syha Desktop App - macOS Build Script
# 用法:
#   bash scripts/build-mac.sh              # clean + rebuild
#   bash scripts/build-mac.sh --no-clean   # 跳过 clean
#   bash scripts/build-mac.sh --skip-npm   # 跳过 npm install
#   bash scripts/build-mac.sh --universal  # Universal binary (amd64+arm64)
# ============================================================
set -euo pipefail

APP_NAME="syha"
CLEAN=true; SKIP_NPM=false; UNIVERSAL=false

while [[ $# -gt 0 ]]; do
    case "$1" in
        --no-clean)  CLEAN=false; shift ;;
        --skip-npm)  SKIP_NPM=true; shift ;;
        --universal) UNIVERSAL=true; shift ;;
        -h|--help)
            echo "用法: bash scripts/build-mac.sh [选项]"
            echo "  --no-clean   跳过 clean"
            echo "  --skip-npm   跳过 npm install"
            echo "  --universal  构建 Universal Binary"
            exit 0 ;;
        *) echo "未知选项: $1"; exit 1 ;;
    esac
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$(cd "$SCRIPT_DIR/.." && pwd)"

echo "============================================"
echo "  syha Desktop App - macOS Build Script"
echo "============================================"
START=$(date +%s)

# ========== Step 1: Clean ==========
if $CLEAN; then
    echo "[1/4] Cleaning build artifacts..."
    for t in build frontend/dist cmd/syha/frontend; do
        if [ -e "$t" ]; then echo "  Removing: $t"; rm -rf "$t"; fi
    done
    echo "  Cleaning Go build cache..."
    go clean -cache -modcache 2>/dev/null || true
    echo "  Clean complete."
else
    echo "[1/4] Skipping clean."
fi

# ========== Step 2: npm install ==========
if ! $SKIP_NPM; then
    echo "[2/4] Installing frontend dependencies..."
    (cd frontend && npm install)
    echo "  npm install complete."
else
    echo "[2/4] Skipping npm install."
fi

# ========== Step 3: Build ==========
if $UNIVERSAL; then
    echo "[3/4] Building Universal Binary (amd64 + arm64)..."
    mkdir -p build
    echo "  Building amd64..."
    GOOS=darwin GOARCH=amd64 CGO_ENABLED=1 \
        go build -tags "desktop,production" -ldflags "-s -w" \
        -o "build/${APP_NAME}-amd64" ./cmd/syha
    echo "  Building arm64..."
    GOOS=darwin GOARCH=arm64 CGO_ENABLED=1 \
        go build -tags "desktop,production" -ldflags "-s -w" \
        -o "build/${APP_NAME}-arm64" ./cmd/syha
    echo "  Creating Universal Binary..."
    lipo -create "build/${APP_NAME}-amd64" "build/${APP_NAME}-arm64" \
        -output "build/${APP_NAME}"
    rm -f "build/${APP_NAME}-amd64" "build/${APP_NAME}-arm64"
    echo "  Universal binary: build/${APP_NAME}"
else
    echo "[3/4] Building with Wails..."
    if command -v wails &>/dev/null; then
        wails build
        mkdir -p build
        [ -f "build/bin/${APP_NAME}" ] && cp "build/bin/${APP_NAME}" "build/${APP_NAME}"
        echo "  Wails build complete."
    else
        echo "  wails not found, using go build fallback..."
        mkdir -p build cmd/syha/frontend/dist
        cp -r frontend/dist/* cmd/syha/frontend/dist/ 2>/dev/null || true
        GOOS=darwin CGO_ENABLED=1 \
            go build -tags "desktop,production" -ldflags "-s -w" \
            -o "build/${APP_NAME}" ./cmd/syha
        echo "  Fallback build complete."
    fi
fi

# ========== Step 4: Verify ==========
echo "[4/4] Verifying output..."
if [ -f "build/${APP_NAME}" ]; then
    chmod +x "build/${APP_NAME}"
    echo "  Binary: $(pwd)/build/${APP_NAME}  ($(du -sh build/${APP_NAME} | cut -f1))"
    # Optional code signing
    if [ -n "${APPLE_DEVELOPER_ID:-}" ] && command -v codesign &>/dev/null; then
        echo "  Signing with: $APPLE_DEVELOPER_ID"
        codesign --deep --force --verify --sign "$APPLE_DEVELOPER_ID" \
            --options runtime "build/${APP_NAME}"
    fi
else
    echo "  ERROR: Binary not found!"; exit 1
fi

echo ""
echo "============================================"
echo "  BUILD SUCCESSFUL!  ($(($(date +%s) - START))s)"
echo "  Output: build/${APP_NAME}"
echo "============================================"
