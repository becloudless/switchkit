# switchkit

Switches as code: a board-independent Go API, drivers for web-managed
("smart") switches that have no usable API or SNMP, a Terraform provider and a
Prometheus exporter on top. Agents and contributors: read [AGENTS.md](AGENTS.md) first.

## Layout

- `client/openapi.yaml`: the common, board-independent API (capabilities,
  ports, VLANs, PoE, SFP, stats, LAG, STP, MAC, IGMP, ...). The Go client and
  the strict server interface (`client/*.gen.go`) are generated from it.
- `driver/`: driver interface, registry, auto-detection (`driver.Dial`) and
  error helpers. `driver/all` imports every board driver.
- `boards/<board>/`: `openapi.yaml` (wire API of that firmware),
  `client.gen.go` (generated client), `driver.go` (maps the common API to it).
- `boards/common/`: shared packages of the MikroTik boards (`swoswire`
  transport, `digestauth`, `apitest`, `mikrotik` driver).
- `boards/<mikrotik board>/`: also `engine.js` (from the firmware),
  `wire_kinds.gen.go`, `pages.gen.go` and a `test/` smoke-test program.
- `prometheus-exporter/`: the Prometheus exporter. It talks to switches only
  through the common API and has no board-specific code.

The Terraform provider is in
[terraform-provider-switchkit](https://github.com/becloudless/terraform-provider-switchkit)
(Terraform and OpenTofu registries: `becloudless/switchkit`), same rule.

The whole repository is one Go module (`go.mod` at the root).

## Using it

```go
import (
    "github.com/becloudless/switchkit/driver"
    _ "github.com/becloudless/switchkit/driver/all"
)

c, err := driver.Dial(ctx, driver.Config{Address: "http://192.168.10.12", Username: "admin", Password: "..."})
caps, _ := c.GetCapabilitiesWithResponse(ctx) // what this switch can do
```

Terraform and OpenTofu: the provider `becloudless/switchkit` (resources for
ports, VLANs, PoE, LAG, ...) is in
[terraform-provider-switchkit](https://github.com/becloudless/terraform-provider-switchkit).
What a board does not support is refused with the reason, never ignored.

Exporter: `switchkit-exporter -config switchkit-exporter.yaml` (see
[the example](prometheus-exporter/switchkit-exporter.yaml)), port 9435.
`/metrics` scrapes every target, `/metrics?target=ADDRESS` one. Metrics
(`switchkit_*`) cover the device, health, ports, counters, PoE and transceivers;
a family is collected only when the switch lists its feature, and a value the
switch does not report is not exported. `switchkit_up` and
`switchkit_collector_success` tell what could be read. Docker:
`docker build -f prometheus-exporter/Dockerfile .`. Grafana dashboard:
[switchkit-dashboard.json](prometheus-exporter/grafana/switchkit-dashboard.json)
(variable `target`; a test checks it only queries metrics the exporter defines).

## Driver coverage

| Board             | Ports | VLANs | Port VLAN | PoE | Stats | Health      | Persistence | Tagging model |
| ----------------- | ----- | ----- | --------- | --- | ----- | ----------- | ------------- | --------------- |
| CSS106P | yes | no | no | no | yes | temperature, input voltage | immediate | - |
| CSS318G / CSS610G | yes | yes | yes | no | yes | temperature | immediate | membership only |
| CSS328P / CSS354 / CSS610PI | yes | yes | yes | yes | yes | temperature, PSUs, fans or power | immediate | membership only |
| SKS3200-8E2X      | yes   | yes   | yes       | -   | yes   | temperature | explicit save | per VLAN    |
| ZX-SWTGW218AS     | yes   | yes   | yes       | -   | yes   | -           | explicit save | per VLAN    |

Limits:

- CSS106P: no VLANs, no port names, PoE is in the link page and not exposed.
- MikroTik: tagging is membership only. CSS354: QSFP+ ports are not exposed.
- SKS3200-8E2X: write paths were built from the UI source and a fake switch.
  Verified on a real device (fw 2.0.0.4): reads, the password change. Not
  verified: VLAN, port VLAN and LAG writes. LAG is static or `lacp-active`
  (no passive LACP), 5 groups; the password is 15 characters at most; no
  management put.
- ZX-SWTGW218AS: the spec records what was verified on the device (fw V0.6);
  the driver is tested against a fake switch only, and the form field names of
  writes and `save.cgi` are not confirmed on the real device.
- Not in the drivers yet: PoE priority, combo ports, EEE, management put.

## Commercial names

The same hardware is often sold under several brands. The driver is named after
the model printed by the firmware, which is the one to look for when a switch
carries another brand.

| Board         | Made by                        | Sold as                                                                   |
| ------------- | ------------------------------ | ------------------------------------------------------------------------- |
| CSS106P, CSS318G, CSS328P, CSS354, CSS610G, CSS610PI | MikroTik (Cloud Smart Switch) | MikroTik, same model names                                |
| SKS3200-8E2X  | XikeStor                       | XikeStor SKS3200-8E2X (8x 2.5G + 2x 10G SFP+; the `-5E2X` and `-P` variants are not covered) |
| ZX-SWTGW218AS | HRUI                           | Horaco ZX-SWTGW218AS and HC-SWTGW218AS, Sodola SL902-SWTGW218AS, HRUI HR902-SWTGW218AS (8x 2.5G + 10G SFP+) |

Resellers may rebrand a model without changing its firmware, so a switch with
another label but the same model name in its web UI should be detected. Not
every label above was tested: only the boards of the driver coverage are.

## Boards


| Board             | Firmware                                    | Spec                                             |
| ----------------- | ------------------------------------------- | ------------------------------------------------ |
| SKS3200-8E2X      | fw 2.0.0.4, vendor web UI (axios, `*.json`) | [openapi.yaml](boards/sks3200-8e2x/openapi.yaml) |
| ZX-SWTGW218AS (net-tor) | fw V0.6, HRUI CGI/HTML UI (form POSTs, no JSON);  | [openapi.yaml](boards/zx-swtgw218as/openapi.yaml) |
| MikroTik CSS106P  | SwOS 2.18 (classic)                         | [openapi.yaml](boards/css106p/openapi.yaml)      |
| MikroTik CSS318G  | SwOS 2.18 (classic)                         | [openapi.yaml](boards/css318g/openapi.yaml)      |
| MikroTik CSS328P  | SwOS 2.18 (classic)                         | [openapi.yaml](boards/css328p/openapi.yaml)      |
| MikroTik CSS354   | SwOS 2.18 (classic)                         | [openapi.yaml](boards/css354/openapi.yaml)       |
| MikroTik CSS610G  | SwOS 2.21 (lite)                            | [openapi.yaml](boards/css610g/openapi.yaml)      |
| MikroTik CSS610PI | SwOS 2.21 (lite)                            | [openapi.yaml](boards/css610pi/openapi.yaml)     |

## Scripts

All in `boards/`:

- `generate-clients.sh [board...]`: `openapi.yaml` -> `client.gen.go` for every
  board and for the common `client/` (pass `client` to regenerate only that;
  oapi-codegen, fetched on demand).
- `mikrotik-extract-engine-from-firmware.sh <swos-<slug>-X.Y.bin>...`:
  firmware image -> `boards/<board>/engine.js`.
- `mikrotik-generate-openapi.sh [board...]`: `engine.js` -> `openapi.yaml` +
  `wire_kinds.gen.go` (needs `node` and `yq`).

MikroTik pipeline: firmware -> `engine.js` -> `openapi.yaml` -> `client.gen.go`.
Do not edit the MikroTik specs by hand, regenerate them.

SwOS uses a non-JSON wire encoding: the generated MikroTik clients only work
through the `boards/common/swoswire` transport (see each board's `test/main.go`).

The SKS3200-8E2X spec is hand-written from the device's own UI pages and real
GET responses. Operations carry `x-verified: true|false`: `false` means the
request shape comes from the UI source only and was not exercised on the
device (reboot, factory reset, firmware, most writes).
