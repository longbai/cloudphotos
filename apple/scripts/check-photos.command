#!/bin/bash
# Run from the terminal that has Photos access. Keep private data out of the report.
set -eu
umask 077
cd "$(dirname "$0")/.."
case "$(uname -m)" in
  arm64) cli=dist/macos-arm64/applephotos ;;
  x86_64) cli=dist/macos-amd64/applephotos ;;
  *) echo "Requires macOS on Apple Silicon or Intel." >&2; exit 2 ;;
esac
if [[ ! -x "$cli" ]]; then
  echo "Build the CLI first with scripts/package-macos.sh" >&2
  exit 2
fi
if (( $# > 1 )); then
  echo "Usage: check-photos.command [LIBRARY]" >&2
  exit 2
fi
if (( $# == 1 )); then set -- --library "$1"; fi
mkdir -p tmp
report=$(mktemp "$PWD/tmp/photos-check.XXXXXXXX")
record() { printf '%s\n' "$1" | tee -a "$report"; }
status=0
record "macOS $(sw_vers -productVersion) / $(uname -m)"
record "Report excludes album names, file paths, media and UUIDs."
# Only display errors locally. Never store paths or raw preflight JSON.
result=$("$cli" preflight --photokit "$@") || status=1
field() { printf '%s' "$result" | /usr/bin/plutil -extract "$1" raw -o - - 2>/dev/null || printf 'unknown'; }
active=$(field active)
readable=$(field database_readable)
native=$(field photokit_ready)
record "active=$active database_readable=$readable photokit_ready=$native"
check() {
  local title=$1
  shift
  if "$cli" "$@" >/dev/null; then
    record "$title OK"
  else
    record "$title FAILED"
    status=1
  fi
}
if [[ "$readable" == true ]]; then
  check query query --limit 1 --json "$@"
  check statistics info --json "$@"
fi
if [[ "$native" == true ]]; then
  check smart-albums smart-albums --json "$@"
  check shared-albums shared-albums --json "$@"
fi
printf 'Local report: %s\n' "$report"
exit "$status"
