#!/usr/bin/env bash
# 交叉编译三个平台的二进制（版本号由 git 注入）。
set -euo pipefail

VERSION="${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w \
  -X github.com/mangenotwork/search/pkg/version.Version=${VERSION} \
  -X github.com/mangenotwork/search/pkg/version.Commit=${COMMIT} \
  -X github.com/mangenotwork/search/pkg/version.Date=${DATE}"

OUT="${OUT:-dist}"
mkdir -p "$OUT"

for target in linux/amd64 linux/arm64 windows/amd64; do
  os="${target%%/*}"
  arch="${target##*/}"
  name="searchd_${VERSION}_${os}_${arch}"
  if [ "$os" = "windows" ]; then name="${name}.exe"; fi
  echo "building $name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" \
    -o "$OUT/$name" ./cmd/searchd
done

echo "done -> $OUT"
ls -lh "$OUT"
