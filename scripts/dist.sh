#!/usr/bin/env bash
# Builds the release archives: dist/palamar_<version>_<os>_<arch>.tar.gz (.zip for Windows) plus dist/checksums.txt. palamar holds
# hfm, kvm, pgp and bgm, so it is the only one released; each archive has the binary, LICENSE, README.md,
# palamar.yaml and the tools' guides under docs/ (where README.md links them).
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}"
LDFLAGS="-s -w -X github.com/ruchany13/kube-palamar/internal/core/cli.Version=${VERSION}"

rm -rf ./dist
mkdir -p ./dist
for platform in $PLATFORMS; do
  os="${platform%/*}"
  arch="${platform#*/}"
  name="palamar_${VERSION#v}_${os}_${arch}"
  exe=palamar
  [ "$os" = windows ] && exe=palamar.exe
  mkdir -p "./dist/${name:?}/docs"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" -o "./dist/${name}/${exe}" ./cmd/palamar
  cp LICENSE README.md examples/palamar.yaml "./dist/${name}/"
  cp docs/hfm.md docs/kvm.md docs/pgp.md docs/bgm.md docs/mcp.md "./dist/${name}/docs/"
  if [ "$os" = windows ]; then
    (cd ./dist && zip -qr "${name}.zip" "${name}")
  else
    tar -C ./dist -czf "./dist/${name}.tar.gz" "${name}"
  fi
  rm -r "./dist/${name:?}"
done
(cd ./dist && shasum -a 256 -- *.tar.gz *.zip > checksums.txt)
ls -1 ./dist
