#!/bin/bash
# Run from the terminal that has Photos access. Keep private data out of the report.
set -eu
umask 077
cd "$(dirname "$0")/.."
cli=../cloudphotos
if [[ ! -x "$cli" ]]; then cli=$(command -v cloudphotos || true); fi
if [[ ! -x "$cli" ]]; then
  echo "Build cloudphotos first from the repository root" >&2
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
result=$("$cli" apple2 preflight --photokit "$@") || status=1
field() { printf '%s' "$result" | /usr/bin/plutil -extract "$1" raw -o - - 2>/dev/null || printf 'unknown'; }
active=$(field active)
readable=$(field database_readable)
native=$(field photokit_ready)
record "active=$active database_readable=$readable photokit_ready=$native"
check() {
  local title=$1
  shift
  if "$cli" apple2 "$@" >/dev/null; then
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
