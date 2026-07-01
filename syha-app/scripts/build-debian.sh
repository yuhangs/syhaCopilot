#!/bin/bash
# ============================================================
# syha Desktop App - Debian/Ubuntu Build Script
# 用法:
#   bash scripts/build-debian.sh              # clean + rebuild
#   bash scripts/build-debian.sh --no-clean   # 跳过 clean
#   bash scripts/build-debian.sh --skip-npm   # 跳过 npm install
#   bash scripts/build-debian.sh --cross      # macOS 上交叉编译 Linux
# ============================================================
set -euo pipefail

APP_NAME="syha"
CLEAN=true; SKIP_NPM=false; CROSS=false

while [[ $# -gt 0 ]]; do
    case "$1" in
        --no-clean) CLEAN=false; shift ;;
        --skip-npm) SKIP_NPM=true; shift ;;
        --cross)    CROSS=true; shift ;;
        -h|--help)
            echo "用法: bash scripts/build-debian.sh [选项]"
            echo "  --no-clean  跳过 clean"
            echo "  --skip-npm  跳过 npm install"
            echo "  --cross     交叉编译 (macOS -> Linux)"
            exit 0 ;;
        *) echo "未知选项: $1"; exit 1 ;;
    esac
done

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$(cd "$SCRIPT_DIR/.." && pwd)"

# 检测架构
ARCH=$(uname -m)
case "$ARCH" in
    x86_64)  GOARCH="amd64" ;;
    aarch64) GOARCH="arm64" ;;
    *)       GOARCH="$ARCH" ;;
esac

echo "============================================"
echo "  syha Desktop App - Debian Build Script"
echo "============================================"
echo "  Arch: $GOARCH"
$CROSS && echo "  Mode: cross-compile"
echo ""
START=$(date +%s)

# ========== Pre-check: system deps ==========
if ! $CROSS; then
    MISSING=""
    for pkg in libgtk-3-dev libwebkit2gtk-4.0-dev libappindicator3-dev librsvg2-dev; do
        dpkg -l | grep -q "$pkg" || MISSING="$MISSING $pkg"
    done
    if [ -n "$MISSING" ]; then
        echo "[!] Missing system packages:$MISSING"
        echo "    Install with: sudo apt-get update && sudo apt-get install -y$MISSING"
        read -p "    Install now? [y/N] " -n 1 -r; echo
        if [[ $REPLY =~ ^[Yy]$ ]]; then
            sudo apt-get update && sudo apt-get install -y $MISSING
        else
            echo "    WARNING: Build may fail without these libs." >&2
        fi
    else
        echo "[0/4] System dependencies OK."
    fi
fi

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
echo "[3/4] Building for Linux/$GOARCH..."
if $CROSS; then
    # 交叉编译: 先确保前端已构建，使用 embed 路径
    echo "  Cross-compiling from macOS..."
    mkdir -p build cmd/syha/frontend/dist
    cp -r frontend/dist/* cmd/syha/frontend/dist/ 2>/dev/null || true
    GOOS=linux GOARCH="$GOARCH" CGO_ENABLED=1 \
        go build -tags "desktop,production" -ldflags "-s -w" \
        -o "build/${APP_NAME}" ./cmd/syha
else
    # 本地 Linux 构建
    if command -v wails &>/dev/null; then
        echo "  Using wails build..."
        wails build
        mkdir -p build
        [ -f "build/bin/${APP_NAME}" ] && cp "build/bin/${APP_NAME}" "build/${APP_NAME}"
    else
        echo "  wails not found, using go build fallback..."
        mkdir -p build cmd/syha/frontend/dist
        cp -r frontend/dist/* cmd/syha/frontend/dist/ 2>/dev/null || true
        GOOS=linux GOARCH="$GOARCH" CGO_ENABLED=1 \
            go build -tags "desktop,production" -ldflags "-s -w" \
            -o "build/${APP_NAME}" ./cmd/syha
    fi
fi
echo "  Build complete."

# ========== Step 4: Verify & package ==========
echo "[4/4] Verifying & packaging..."
if [ ! -f "build/${APP_NAME}" ]; then
    echo "  ERROR: Binary not found!"; exit 1
fi
chmod +x "build/${APP_NAME}"
echo "  Binary: $(pwd)/build/${APP_NAME}  ($(du -sh build/${APP_NAME} | cut -f1))"

# 生成 .deb 包
if command -v dpkg-deb &>/dev/null && ! $CROSS; then
    echo "  Creating .deb package..."
    DEB_DIR="build/deb/${APP_NAME}_1.0.0_${GOARCH}"
    mkdir -p "$DEB_DIR/DEBIAN" "$DEB_DIR/usr/local/bin" "$DEB_DIR/usr/share/applications" "$DEB_DIR/usr/share/icons/hicolor/256x256/apps"

    cat > "$DEB_DIR/DEBIAN/control" << EOF
Package: ${APP_NAME}
Version: 1.0.0
Section: utils
Priority: optional
Architecture: ${GOARCH}
Maintainer: syha <syha@example.com>
Description: syha Desktop Application
 AI-powered desktop assistant with workflow automation.
EOF

    cp "build/${APP_NAME}" "$DEB_DIR/usr/local/bin/"
    cat > "$DEB_DIR/usr/share/applications/${APP_NAME}.desktop" << EOF
[Desktop Entry]
Name=syha
Comment=AI-powered Desktop Assistant
Exec=/usr/local/bin/${APP_NAME}
Type=Application
Categories=Utility;
EOF

    dpkg-deb --build "$DEB_DIR" "build/${APP_NAME}_1.0.0_${GOARCH}.deb"
    echo "  Package: build/${APP_NAME}_1.0.0_${GOARCH}.deb"
else
    echo "  Skipping .deb packaging (dpkg-deb not available on this host)."
fi

echo ""
echo "============================================"
echo "  BUILD SUCCESSFUL!  ($(($(date +%s) - START))s)"
echo "  Output: build/${APP_NAME}"
echo "============================================"
