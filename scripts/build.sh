#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
targets="${*:-darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64}"
for target in $targets; do
    os=${target%/*}
    arch=${target#*/}
    name=cloudphotos-$os-$arch
    if [ "$os" = windows ]; then name=$name.exe; fi
    echo "Building $target"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -trimpath -ldflags="-s -w" -o "dist/$name" ./cmd/cloudphotos
done
