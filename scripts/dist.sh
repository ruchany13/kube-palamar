#!/usr/bin/env bash
# Builds the release archives: dist/palamar_<version>_<os>_<arch>.tar.gz plus dist/checksums.txt. palamar holds
# hfm, kvm and pgp, so it is the only one released; each archive has the binary, LICENSE, README.md,
# palamar.yaml and the tools' guides under docs/ (where README.md links them).
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64}"
LDFLAGS="-s -w -X github.com/ruchany13/kube-palamar/internal/core/cli.Version=${VERSION}"

rm -rf ./dist
mkdir -p ./dist
for platform in $PLATFORMS; do
  os="${platform%/*}"
  arch="${platform#*/}"
  name="palamar_${VERSION#v}_${os}_${arch}"
  mkdir -p "./dist/${name:?}/docs"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" -o "./dist/${name}/palamar" ./cmd/palamar
  cp LICENSE README.md examples/palamar.yaml "./dist/${name}/"
  cp docs/hfm.md docs/kvm.md docs/pgp.md docs/mcp.md "./dist/${name}/docs/"
  tar -C ./dist -czf "./dist/${name}.tar.gz" "${name}"
  rm -r "./dist/${name:?}"
done
(cd ./dist && shasum -a 256 -- *.tar.gz > checksums.txt)
ls -1 ./dist
