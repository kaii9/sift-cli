#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VERSION="${VERSION:-0.4.0}"
COMMIT="${COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)}"
BUILD_DATE="${BUILD_DATE:-$(date -u +"%Y-%m-%dT%H:%M:%SZ")}"
OUT_DIR="${OUT_DIR:-$ROOT/dist/v${VERSION}}"

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

LDFLAGS="-s -w -X github.com/kaii9/sift-cli/internal/version.ClientVersion=${VERSION} -X github.com/kaii9/sift-cli/internal/version.Commit=${COMMIT} -X github.com/kaii9/sift-cli/internal/version.BuildDate=${BUILD_DATE}"

build_target() {
  local goos="$1"
  local goarch="$2"
  local ext="$3"
  local pkg_type="$4"
  local stage="${OUT_DIR}/sift-cli_${VERSION}_${goos}_${goarch}"
  local bin_name="sift-cli${ext}"

  mkdir -p "$stage"
  echo "Building ${goos}/${goarch} -> ${bin_name}"
  (
    cd "$ROOT"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags "$LDFLAGS" -o "${stage}/${bin_name}" ./cmd/sift-cli
  )
  cp "$ROOT/README.md" "$ROOT/README.en.md" "$ROOT/LICENSE" "$stage/"

  if [[ "$pkg_type" == "tar.gz" ]]; then
    tar -C "$OUT_DIR" -czf "${OUT_DIR}/sift-cli_${VERSION}_${goos}_${goarch}.tar.gz" "sift-cli_${VERSION}_${goos}_${goarch}"
  else
    (cd "$OUT_DIR" && zip -q -r "sift-cli_${VERSION}_${goos}_${goarch}.zip" "sift-cli_${VERSION}_${goos}_${goarch}")
  fi
  rm -rf "$stage"
}

build_target darwin arm64 "" "tar.gz"
build_target darwin amd64 "" "tar.gz"
build_target windows amd64 ".exe" "zip"
build_target windows arm64 ".exe" "zip"
build_target linux amd64 "" "tar.gz"
build_target linux arm64 "" "tar.gz"

(
  cd "$OUT_DIR"
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 sift-cli_*.tar.gz sift-cli_*.zip > SHA256SUMS.txt
  else
    sha256sum sift-cli_*.tar.gz sift-cli_*.zip > SHA256SUMS.txt
  fi
)

echo "Release artifacts created in: ${OUT_DIR}"
cat "${OUT_DIR}/SHA256SUMS.txt"
