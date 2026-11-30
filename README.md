# switchkit

Switches as code: a Go client, a Terraform provider and a Prometheus exporter
for web-managed ("smart") switches that have no usable API or SNMP.

## Layout

- `boards/<board>/`: per-board (per-firmware) API description. Each board
  holds an OpenAPI spec (`<board>.openapi.yaml`) from which the board client
  is generated.

## Boards

| Board        | Firmware                      | Spec                                                                  | Status   |
| ------------ | ----------------------------- | --------------------------------------------------------------------- | -------- |
| SKS3200-8E2X | vendor web UI (axios, `*.json`) | [sks3200-8e2x.openapi.yaml](boards/sks3200-8e2x/sks3200-8e2x.openapi.yaml) | skeleton |

The SKS3200-8E2X spec only lists the endpoints visible without a login.
Request/response schemas must be captured from an authenticated session.

## Related

MikroTik SwOS boards live in the separate `switchos-client` repository.
