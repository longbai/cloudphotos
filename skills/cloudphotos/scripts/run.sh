#!/bin/sh
set -eu

if [ -n "${CLOUDPHOTOS_BIN:-}" ]; then
    exec "$CLOUDPHOTOS_BIN" "$@"
fi
if command -v cloudphotos >/dev/null 2>&1; then
    exec cloudphotos "$@"
fi

case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    amd64|x86_64) arch=amd64 ;;
    *) echo "Unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac
case "$(uname -s)" in
    Darwin) platform=macos-$arch; asset=cloudphotos-$platform.zip ;;
    Linux) platform=linux-$arch; asset=cloudphotos-$platform ;;
    *) echo "Unsupported system. On Windows use scripts/run.ps1." >&2; exit 1 ;;
esac

root=${HOME:?}/.cloudphotos/bin
dir=$root/$platform
download() {
    curl -q --proto '=https' --proto-redir '=https' -fsSL --retry 2 --connect-timeout 15 --max-time 180 \
        "https://github.com/longbai/cloudphotos/releases/latest/download/$1" -o "$tmp/$1"
}

# Keep staging and cleanup separate from the user's working directory and umask.
install_cli() (
    umask 077
    mkdir -p "$root"
    tmp=$(mktemp -d "$root/.install.XXXXXXXX")
    trap 'rm -rf "$tmp"' EXIT
    echo "Installing $asset from GitHub Releases..." >&2
    download SHA256SUMS
    download "$asset"
    expected=$(awk -v name="$asset" '$2 == name {print $1}' "$tmp/SHA256SUMS")
    if command -v sha256sum >/dev/null 2>&1; then
        digest=$(sha256sum "$tmp/$asset")
    else
        digest=$(shasum -a 256 "$tmp/$asset")
    fi
    if [ -z "$expected" ] || [ "${digest%% *}" != "$expected" ]; then
        echo "SHA-256 verification failed for $asset" >&2
        exit 1
    fi
    case "$platform" in
        macos-*)
            unzip -q "$tmp/$asset" "$platform/cloudphotos" "$platform/cloudphotos-bridge" -d "$tmp"
            chmod 700 "$tmp/$platform/cloudphotos-bridge" ;;
        linux-*)
            mkdir "$tmp/$platform"
            mv "$tmp/$asset" "$tmp/$platform/cloudphotos" ;;
    esac
    chmod 700 "$tmp/$platform/cloudphotos"
    "$tmp/$platform/cloudphotos" version >/dev/null
    mkdir -p "$dir"
    if [ -f "$tmp/$platform/cloudphotos-bridge" ]; then
        mv -n "$tmp/$platform/cloudphotos-bridge" "$dir/"
    fi
    mv -n "$tmp/$platform/cloudphotos" "$dir/"
)

if [ ! -x "$dir/cloudphotos" ]; then
    install_cli
fi
exec "$dir/cloudphotos" "$@"
