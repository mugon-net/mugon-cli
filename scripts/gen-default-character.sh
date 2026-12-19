#!/usr/bin/env bash
# Refreshes the default character `mugon dev` serves (internal/templates/character/): the code from the backend's
# FallbackDefaultCharacterCode and the glb/webp services/baker bakes from it. Run by hand when the default code or the
# characters crate's output changes; a CLI build needs no Rust. CI checks that default.code equals the backend's constant.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
target="$root/libraries/mugon-cli/internal/templates/character"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

code="$(sed -n 's/^const FallbackDefaultCharacterCode = "\(.*\)"$/\1/p' "$root/services/backend/internal/config/config.go")"
[ -n "$code" ] || { echo "FallbackDefaultCharacterCode not found in the backend config" >&2; exit 1; }

(cd "$root/services/baker" && cargo run --release --quiet -- --bake-to "$work" "$code")

mkdir -p "$target"
printf '%s' "$code" > "$target/default.code"
cp "$work/model.glb" "$target/default.glb"
cp "$work/mugshot.webp" "$target/default.webp"
echo "wrote $target"
