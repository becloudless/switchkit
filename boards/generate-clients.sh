#!/usr/bin/env bash
# Generates the Go client of every board from its OpenAPI spec.
#
# For each boards/<board>/openapi.yaml this writes boards/<board>/client.gen.go
# (Go package = board directory name without non-alphanumeric characters,
# e.g. sks3200-8e2x -> sks32008e2x).
#
# The pseudo-board `client` is the common, board-independent API. From
# client/openapi.yaml it generates, in package client, client/client.gen.go
# (models and HTTP client) and client/server.gen.go (the strict server interface
# a board driver implements), then boards/generate-common-glue.sh adds
# client/features.gen.go and driver/unimplemented.gen.go.
#
# oapi-codegen is fetched on demand through `go run`, no local install needed.
#
# Usage:
#   boards/generate-clients.sh              # all boards and client
#   boards/generate-clients.sh css106p ...  # only the given boards
#   boards/generate-clients.sh client       # only the common client

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

OAPI_CODEGEN_VERSION="v2.4.1"
# The strict server of v2.4.1 imports a runtime package that no longer exists;
# v2.9.0 emits it inline. The common API (client and server) uses v2.9.0.
OAPI_CODEGEN_COMMON_VERSION="v2.9.0"
CONFIG="boards/oapi-codegen-config.yaml"
SERVER_CONFIG="boards/oapi-codegen-server-config.yaml"

oapi_codegen() {
  local version="$1"
  shift
  go run "github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@${version}" "$@"
}

if [ "$#" -gt 0 ]; then
  boards=("$@")
else
  boards=()
  for spec in boards/*/openapi.yaml; do
    b="${spec#boards/}"
    boards+=("${b%/openapi.yaml}")
  done
  boards+=(client)
fi

for board in "${boards[@]}"; do
  if [ "$board" = client ]; then
    spec="client/openapi.yaml"
    out="client/client.gen.go"
  else
    spec="boards/$board/openapi.yaml"
    out="boards/$board/client.gen.go"
  fi
  pkg="$(printf '%s' "$board" | tr -cd '[:alnum:]' | tr '[:upper:]' '[:lower:]')"

  if [ ! -f "$spec" ]; then
    echo "error: $spec not found" >&2
    exit 1
  fi

  echo "==> [$board] $spec -> $out (package $pkg)"
  if [ "$board" = client ]; then
    oapi_codegen "$OAPI_CODEGEN_COMMON_VERSION" -config "$CONFIG" -package "$pkg" -o "$out" "$spec"
    oapi_codegen "$OAPI_CODEGEN_COMMON_VERSION" -config "$SERVER_CONFIG" -package "$pkg" -o client/server.gen.go "$spec"
    boards/generate-common-glue.sh
  else
    oapi_codegen "$OAPI_CODEGEN_VERSION" -config "$CONFIG" -package "$pkg" -o "$out" "$spec"
    # MikroTik SwOS boards (the ones with an engine.js) also get the glue the
    # common MikroTik driver reads their pages through.
    if [ -f "boards/$board/engine.js" ]; then
      boards/mikrotik-generate-pages.sh "$board"
    fi
  fi
done

echo "==> Tidying go.mod"
go mod tidy

echo "==> Building"
go build ./...

echo "==> Done."
