#!/usr/bin/env bash
# Builds the Windows host package (zip) and the control server.
#
#   scripts/build.sh                      # build without a server config
#   scripts/build.sh path/to/host-config.json
#
# The host-config.json comes from the control server's data folder (it is
# written on the server's first start). Putting it in the zip means the host
# only has to unzip and double-click.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-0.1.0}"
CONFIG="${1:-}"
OUT=dist
PKG="GPUBhara-Host-$VERSION"
LDFLAGS="-s -w -X main.version=$VERSION"

rm -rf "$OUT/$PKG" "$OUT/$PKG.zip" "$OUT/server"
mkdir -p "$OUT/$PKG" "$OUT/server"

echo "Building Windows host app and agent…"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o "$OUT/$PKG/GPU Bhara Host.exe" ./cmd/gpubhara-host
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o "$OUT/$PKG/gpubhara-agent.exe" ./cmd/gpubhara-agent

cp docs/README-FIRST.txt "$OUT/$PKG/README-FIRST.txt"
sed -i 's/$/\r/' "$OUT/$PKG/README-FIRST.txt"   # Windows line endings for Notepad
if [[ -n "$CONFIG" ]]; then
  cp "$CONFIG" "$OUT/$PKG/host-config.json"
  echo "Included $CONFIG"
else
  echo "No host-config.json given: the host will be asked to paste it on first start."
fi
(cd "$OUT" && zip -qr "$PKG.zip" "$PKG")

echo "Building control server (Linux and Windows)…"
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server/gpubhara-server-linux-amd64" ./cmd/gpubhara-server
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server/gpubhara-server-linux-arm64" ./cmd/gpubhara-server
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$OUT/server/gpubhara-server-windows-amd64.exe" ./cmd/gpubhara-server

echo
echo "Host package: $OUT/$PKG.zip"
echo "Server:       $OUT/server/"
