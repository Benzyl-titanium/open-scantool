#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${VERSION:-1.2.0}"
DIST_DIR="$ROOT_DIR/dist"
LDFLAGS="-s -w -X main.Version=${VERSION}"

rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

echo "==> [1/4] Running Go tests..."
go test ./...

echo "==> [2/4] Building Native Desktop GUI (Wails v2)..."
if command -v wails >/dev/null 2>&1; then
  # Detect webkit2gtk version on Linux
  if [[ "$(uname -s)" == "Linux" ]]; then
    LINUX_TAGS=""
    if pkg-config --exists webkit2gtk-4.1 2>/dev/null; then
      LINUX_TAGS="-tags webkit2_41"
    fi
    echo "  -> Linux amd64 native desktop GUI ($LINUX_TAGS)"
    wails build $LINUX_TAGS -clean -ldflags "$LDFLAGS" -o open-scantool
    mkdir -p "$DIST_DIR/stage-linux/open-scantool-${VERSION}-linux-amd64"
    cp build/bin/open-scantool "$DIST_DIR/stage-linux/open-scantool-${VERSION}-linux-amd64/"
    cp build/appicon.png "$DIST_DIR/stage-linux/open-scantool-${VERSION}-linux-amd64/open-scantool.png"
    cp packaging/linux/open-scantool.desktop "$DIST_DIR/stage-linux/open-scantool-${VERSION}-linux-amd64/"
    cp README.md LICENSE "$DIST_DIR/stage-linux/open-scantool-${VERSION}-linux-amd64/"
    tar -C "$DIST_DIR/stage-linux" -czf "$DIST_DIR/open-scantool-desktop-${VERSION}-linux-amd64.tar.gz" "open-scantool-${VERSION}-linux-amd64"
    rm -rf "$DIST_DIR/stage-linux"
  fi

  echo "  -> Windows amd64 native desktop GUI (.exe, pure Go WebView2 cross-compile)"
  wails build -platform windows/amd64 -ldflags "$LDFLAGS" -o open-scantool.exe
  cp build/bin/open-scantool.exe "$DIST_DIR/open-scantool-desktop-${VERSION}-windows-amd64.exe"
  if command -v zip >/dev/null 2>&1; then
    (cd "$DIST_DIR" && zip -q "open-scantool-desktop-${VERSION}-windows-amd64.zip" "open-scantool-desktop-${VERSION}-windows-amd64.exe")
  fi

  if [[ "$(uname -s)" == "Darwin" ]]; then
    echo "  -> macOS Universal native desktop GUI (.app)"
    wails build -platform darwin/universal -ldflags "$LDFLAGS"
    tar -C build/bin -czf "$DIST_DIR/open-scantool-desktop-${VERSION}-macos-universal.tar.gz" "OpenScanTool.app"
  fi
else
  echo "  [WARN] wails CLI not found; skipping native Wails GUI build."
fi

echo "==> [3/4] Cross-compiling Zero-Dependency Universal Web/CLI binaries (Linux / macOS / Windows)..."
TARGETS=(
  "linux amd64"
  "linux arm64"
  "darwin amd64"
  "darwin arm64"
  "windows amd64"
)

for target in "${TARGETS[@]}"; do
  read -r GOOS GOARCH <<< "$target"
  EXT=""
  [[ "$GOOS" == "windows" ]] && EXT=".exe"
  OUT_NAME="open-scantool-web-${VERSION}-${GOOS}-${GOARCH}${EXT}"
  echo "  -> ${GOOS}/${GOARCH}: ${OUT_NAME}"
  CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" go build -trimpath -ldflags "$LDFLAGS" -o "$DIST_DIR/$OUT_NAME" ./cmd/web
done

echo "==> [4/4] Packaging macOS Web-GUI .app bundles (amd64 & arm64, works out-of-the-box without Xcode)..."
for ARCH in amd64 arm64; do
  APP_DIR="$DIST_DIR/stage-mac-${ARCH}/OpenScanTool.app"
  mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"
  cp "$DIST_DIR/open-scantool-web-${VERSION}-darwin-${ARCH}" "$APP_DIR/Contents/MacOS/open-scantool"
  chmod +x "$APP_DIR/Contents/MacOS/open-scantool"
  cp build/appicon.png "$APP_DIR/Contents/Resources/appicon.png"
  cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>open-scantool</string>
  <key>CFBundleIdentifier</key>
  <string>io.github.open-scantool</string>
  <key>CFBundleName</key>
  <string>OpenScanTool</string>
  <key>CFBundleDisplayName</key>
  <string>OpenScanTool</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>11.0</string>
</dict>
</plist>
EOF
  tar -C "$DIST_DIR/stage-mac-${ARCH}" -czf "$DIST_DIR/open-scantool-app-${VERSION}-macos-${ARCH}.tar.gz" "OpenScanTool.app"
  rm -rf "$DIST_DIR/stage-mac-${ARCH}"
done

echo "==> Generating SHA256SUMS..."
(cd "$DIST_DIR" && sha256sum * > SHA256SUMS.txt)
ls -lh "$DIST_DIR"
