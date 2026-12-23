#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
arch=${1:-$(go env GOARCH)}
case "$arch" in
 arm64) target=arm64 ;;
 amd64) target=x86_64 ;;
 *) echo "Expected arm64 or amd64" >&2; exit 2 ;;
esac
dir=dist/macos-$arch
mkdir -p "$dir"
sign() {
 if [ -n "${SIGN_IDENTITY:-}" ]; then
   codesign --force --options runtime --timestamp --sign "$SIGN_IDENTITY" "$1"
 else
   codesign --force --sign - "$1"
 fi
 codesign --verify --strict "$1"
}
swiftc -O -import-objc-header apple2/mac/scripts/Optional.h -target "$target-apple-macosx11.0" apple2/mac/scripts/bridge.swift \
 -Xlinker -sectcreate -Xlinker __TEXT -Xlinker __info_plist -Xlinker apple2/mac/scripts/Info.plist -o "$dir/cloudphotos-bridge"
sign "$dir/cloudphotos-bridge"
digest=$(shasum -a 256 "$dir/cloudphotos-bridge" | cut -d' ' -f1)
GOOS=darwin GOARCH=$arch CGO_ENABLED=0 go build -buildvcs=false -trimpath \
 -ldflags="-s -w -X github.com/longbai/cloudphotos/apple2/mac.helperSHA256=$digest" -o "$dir/cloudphotos" ./cmd/cloudphotos
sign "$dir/cloudphotos"
zip=dist/cloudphotos-macos-$arch.zip
ditto -c -k --keepParent "$dir" "$zip"
if [ -n "${NOTARY_PROFILE:-}" ]; then
 : "${SIGN_IDENTITY:?Set SIGN_IDENTITY for notarization}"
 xcrun notarytool submit "$zip" --keychain-profile "$NOTARY_PROFILE" --wait
fi
