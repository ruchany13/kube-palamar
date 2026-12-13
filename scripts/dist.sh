#!/usr/bin/env bash
# Builds release archives: dist/<tool>_<version>_<os>_<arch>.tar.gz plus dist/checksums.txt.
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always --dirty)}"
TOOLS="${TOOLS:-hfm kvm pgp palamar}"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64}"
LDFLAGS="-s -w -X github.com/ruchany13/kube-palamar/internal/core/cli.Version=${VERSION}"

rm -rf ./dist
mkdir -p ./dist
for tool in $TOOLS; do
  for platform in $PLATFORMS; do
    os="${platform%/*}"
    arch="${platform#*/}"
    name="${tool}_${VERSION#v}_${os}_${arch}"
    mkdir -p "./dist/${name:?}"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags "$LDFLAGS" -o "./dist/${name}/${tool}" "./cmd/${tool}"
    cp LICENSE README.md "examples/${tool}.yaml" "./dist/${name}/"
    if [ -f "docs/${tool}.md" ]; then cp "docs/${tool}.md" "./dist/${name}/"; fi
    tar -C ./dist -czf "./dist/${name}.tar.gz" "${name}"
    rm -r "./dist/${name:?}"
  done
done
(cd ./dist && shasum -a 256 -- *.tar.gz > checksums.txt)
ls -1 ./dist
