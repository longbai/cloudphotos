#!/bin/sh
# Add SkillHub.cn metadata only to the distribution archive.
set -eu
cd "$(dirname "$0")/.."
version=${1:?Usage: sh scripts/package-skillhub.sh VERSION}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/scripts" dist
src=skills/cloudphotos
if ! printf '%s\n' "$version" | grep -Eq '^[0-9]+[.][0-9]+[.][0-9]+$'; then
    echo "Expected a numeric MAJOR.MINOR.PATCH version" >&2
    exit 1
fi
sed "s/^version: @VERSION@$/version: $version/" skillhub/cloudphotos.md > "$tmp/SKILL.md"
cp "$src/scripts/run.sh" "$src/scripts/run.ps1" "$tmp/scripts/"
(cd "$tmp" && zip -Xq skill.zip SKILL.md scripts/run.sh scripts/run.ps1)
mv "$tmp/skill.zip" dist/cloudphotos-skillhub.zip
