#!/usr/bin/env bash
# Regenerates, for every MikroTik SwOS board, boards/<board>/openapi.yaml and
# boards/<board>/wire_kinds.gen.go directly from the board's own
# boards/<board>/engine.js (itself extracted from a firmware image by
# boards/mikrotik-extract-engine-from-firmware.sh).
#
# Two protocol dialects, each board with its own generator, because the
# closure-compiler minification gives arbitrary, per-build different
# identifiers to the same concepts (never shared across boards):
#
#   Dialect  Board     Generator
#   Lite     css610pi  boards/css610pi/engine-to-openapi.js
#   Lite     css610g   boards/css610g/engine-to-openapi.js
#   Classic  css106p   boards/css106p/engine-to-openapi.js
#   Classic  css318g   boards/css318g/engine-to-openapi.js
#   Classic  css328p   boards/css328p/engine-to-openapi.js
#   Classic  css354    boards/css354/engine-to-openapi.js
#
# Each generator emits an OpenAPI JSON document; it is converted to YAML here
# so every board keeps the same boards/<board>/openapi.yaml layout. Run
# boards/generate-clients.sh afterwards to regenerate the Go clients.
#
# Fixed port layouts (total/SFP port counts) are passed on the command line
# since SwOS normally detects them at runtime.
#
# Requires: node (runs engine.js in a vm sandbox) and yq.
#
# Usage:
#   boards/mikrotik-generate-openapi.sh              # all boards
#   boards/mikrotik-generate-openapi.sh css106p ...  # only the given boards
#   CSS106P_DEVICE_BOARD=RB260GS boards/mikrotik-generate-openapi.sh css106p
#     (CSS106P board variant, defaults to CSS106-1G-4P-1S, the PoE variant)

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ALL_BOARDS=(css610pi css610g css106p css318g css328p css354)
if [ "$#" -gt 0 ]; then
  boards=("$@")
else
  boards=("${ALL_BOARDS[@]}")
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

for board in "${boards[@]}"; do
  engine="boards/$board/engine.js"
  generator="boards/$board/engine-to-openapi.js"
  json="$TMP_DIR/$board.openapi.json"
  wire_kinds="boards/$board/wire_kinds.gen.go"

  if [ ! -f "$engine" ]; then
    echo "error: $engine not found (extract it from a firmware first)" >&2
    exit 1
  fi

  echo "==> [$board] engine.js -> openapi.yaml + wire_kinds.gen.go"
  case "$board" in
    css610pi | css610g)
      node "$generator" "$engine" "$json" "$wire_kinds"
      ;;
    css106p)
      node "$generator" "$engine" "$json" \
        "${CSS106P_DEVICE_BOARD:-CSS106-1G-4P-1S}" "$wire_kinds"
      ;;
    css318g)
      node "$generator" "$engine" "$json" "$board" 18 2 "$wire_kinds"
      ;;
    css328p)
      node "$generator" "$engine" "$json" "$board" 28 4 "$wire_kinds"
      ;;
    css354)
      node "$generator" "$engine" "$json" "$board" 28 24 "$wire_kinds"
      ;;
    *)
      echo "error: unknown MikroTik board '$board' (known: ${ALL_BOARDS[*]})" >&2
      exit 1
      ;;
  esac

  yq -P -o yaml '.' "$json" >"boards/$board/openapi.yaml"
done

echo "==> Done. Run boards/generate-clients.sh to regenerate the Go clients."
