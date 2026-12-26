#!/usr/bin/env bash
set -euo pipefail

linux_only=(
  internal/i18n
  internal/statemachine/
  internal/version
  skills
)

other_steps=(
  internal/board
  internal/remote
)

mode=services
case "${1:-}" in
  '') ;;
  --linux-only) mode=linux-only ;;
  *)
    echo "usage: platform-test-packages.sh [--linux-only]" >&2
    exit 2
    ;;
esac
if [ "$#" -gt 1 ]; then
  echo "usage: platform-test-packages.sh [--linux-only]" >&2
  exit 2
fi

module=$(go list -m)
packages=$(go list ./...)

is_linux_only() {
  local rel=$1 entry
  for entry in "${linux_only[@]}"; do
    case "$entry" in
      */) [[ $rel == "$entry"* ]] && return 0 ;;
      *) [[ $rel == "$entry" ]] && return 0 ;;
    esac
  done
  return 1
}

has_other_step() {
  local rel=$1 entry
  for entry in "${other_steps[@]}"; do
    [[ $rel == "$entry" ]] && return 0
  done
  return 1
}

count=0
while IFS= read -r package; do
  [ -n "$package" ] || continue
  rel=${package#"$module"/}
  if [ "$mode" = linux-only ]; then
    is_linux_only "$rel" || continue
  else
    ! is_linux_only "$rel" || continue
    ! has_other_step "$rel" || continue
  fi
  echo "$package"
  count=$((count + 1))
done <<<"$packages"

if [ "$count" -eq 0 ]; then
  echo "platform-test-packages.sh: no packages selected" >&2
  exit 1
fi
