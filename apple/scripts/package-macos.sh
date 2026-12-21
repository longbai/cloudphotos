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
swiftc -O -import-objc-header mac/scripts/Optional.h -target "$target-apple-macosx11.0" mac/scripts/bridge.swift \
 -Xlinker -sectcreate -Xlinker __TEXT -Xlinker __info_plist -Xlinker mac/scripts/Info.plist -o "$dir/applephotos-bridge"
sign "$dir/applephotos-bridge"
digest=$(shasum -a 256 "$dir/applephotos-bridge" | cut -d' ' -f1)
GOOS=darwin GOARCH=$arch CGO_ENABLED=0 go build -buildvcs=false -trimpath \
 -ldflags="-s -w -X github.com/longbai/cloudphotos/apple/mac.helperSHA256=$digest" -o "$dir/applephotos" ./cmd/applephotos
sign "$dir/applephotos"
zip=dist/applephotos-macos-$arch.zip
ditto -c -k --keepParent "$dir" "$zip"
if [ -n "${NOTARY_PROFILE:-}" ]; then
 : "${SIGN_IDENTITY:?Set SIGN_IDENTITY for notarization}"
 xcrun notarytool submit "$zip" --keychain-profile "$NOTARY_PROFILE" --wait
fi
