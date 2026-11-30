#!/usr/bin/env bash
# Extracts the web UI engine.js of MikroTik SwOS boards from their firmware
# .bin images, into a generic filename: boards/<board>/engine.js.
#
# Self-contained (no binwalk): it scans the image for gzip magic bytes,
# keeps the candidates that really decompress, and uses the LAST one.
#
# Firmware layouts handled:
#   - one gzip member holding a full index.html with one inline
#     <script>...</script> (most boards): the script body is unwrapped;
#   - two gzip members, an unrelated small HTML/CSS skeleton first, then
#     engine.js directly with no HTML wrapper (CSS610G, CSS610PI): the last
#     member is used as is.
#
# The board is derived from the firmware filename swos-<slug>-<X.Y>.bin
# (slug uppercased, see BOARD_OVERRIDES for the exceptions). The firmware
# version is only printed, it is not part of the output filename.
#
# Usage: boards/mikrotik-extract-engine-from-firmware.sh <firmware.bin>...
#   e.g. boards/mikrotik-extract-engine-from-firmware.sh swos-css106-2.18.bin \
#          swos-css610pi-2.21.bin
#
# Output: boards/<board lowercased>/engine.js
#
# Requires: grep (PCRE), tail, gunzip, node (only to unwrap the inline script).

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# MikroTik's firmware slug is usually the board name in lowercase, but not
# always - override the known exceptions here.
declare -A BOARD_OVERRIDES=(
  [css106]="CSS106P"
)

if [ $# -lt 1 ]; then
  echo "usage: mikrotik-extract-engine-from-firmware.sh <firmware.bin>..." >&2
  exit 2
fi

TMP="$(mktemp)"
trap 'rm -f "$TMP"' EXIT

# Decompresses the gzip member at byte offset $2 of $1 into $3.
# gunzip exits 2 when data trails the member (always the case inside a
# firmware image): that is only a warning. Any other failure means the
# candidate is not a real gzip member.
gunzip_at() {
  local status
  set +e
  tail -c "+$(($2 + 1))" "$1" | gunzip -c >"$3" 2>/dev/null
  status="${PIPESTATUS[1]}"
  set -e
  { [ "$status" -eq 0 ] || [ "$status" -eq 2 ]; } && [ -s "$3" ]
}

extract() {
  local firmware="$1" base version slug board out_dir out
  base="$(basename "$firmware" .bin)"

  version="$(grep -oE '[0-9]+\.[0-9]+$' <<<"$base" || true)"
  slug="$(sed -nE 's/^swos-(.+)-[0-9]+\.[0-9]+$/\1/p' <<<"$base")"
  if [ -z "$version" ] || [ -z "$slug" ]; then
    echo "error: expected a filename like swos-<slug>-X.Y.bin, got: $firmware" >&2
    return 1
  fi

  board="${BOARD_OVERRIDES[$slug]:-${slug^^}}"
  out_dir="$SCRIPT_DIR/${board,,}"
  out="$out_dir/engine.js"

  # Candidate offsets: every gzip header (1f 8b, deflate, 08).
  local offsets=() offset last=""
  mapfile -t offsets < <(LC_ALL=C grep -obUaP '\x1f\x8b\x08' "$firmware" | cut -d: -f1)

  local valid=0
  for offset in "${offsets[@]}"; do
    if gunzip_at "$firmware" "$offset" "$TMP"; then
      last="$offset"
      valid=$((valid + 1))
    fi
  done
  if [ -z "$last" ]; then
    echo "error: no gzip member found in $firmware" >&2
    return 1
  fi

  # Re-decompress the one we keep (the loop leaves the last valid one in
  # $TMP already, but do not rely on it).
  gunzip_at "$firmware" "$last" "$TMP"

  mkdir -p "$out_dir"
  if grep -q '<script' "$TMP"; then
    node -e '
      const fs = require("fs");
      const m = fs.readFileSync(process.argv[1], "utf8").match(/<script>([\s\S]*)<\/script>/);
      if (!m) { console.error("no <script>...</script> block found"); process.exit(1); }
      fs.writeFileSync(process.argv[2], m[1]);
    ' "$TMP" "$out"
    kind="unwrapped inline <script>"
  else
    cp "$TMP" "$out"
    kind="raw engine.js, no HTML wrapper"
  fi

  echo "==> [$board] v$version: gzip member at offset $last (valid $valid of ${#offsets[@]} candidates), $kind -> ${out#"$SCRIPT_DIR"/../}"
}

for firmware in "$@"; do
  extract "$firmware"
done
