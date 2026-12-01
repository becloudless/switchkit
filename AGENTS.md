# switchkit: rules for agents

switchkit is one board-independent API (`client/openapi.yaml`) with one driver
per switch board behind it. Consumers (the Terraform provider, exporters, any
program) talk to the common API only. The Terraform provider lives in its own
repository, `becloudless/terraform-provider-switchkit` (the registries need a
repository named after the provider), and consumes a released version of this
module.

## The rule that must not be broken

**Consumers never contain board-specific code.** This applies to
`prometheus-exporter/`, to the Terraform provider and to any other code that
uses a switch through `client`/`driver`.

- Do not import `boards/*` (only `client`, `driver` and `driver/all`).
- Do not write a board id, a vendor, a model or a firmware version in a
  consumer, not in a condition, a string, a map key, a test table or a comment
  that drives behaviour.
- Do not branch on "if this board then ...". Ask the switch instead:
  `GET /capabilities` (`board`, `portCount`, `persistence`, `features`,
  `limits`). A consumer reacts to a feature or a limit, never to a board.
- A board that cannot do something answers `501` (feature not listed) or a
  problem with code `unsupportedValue` / `unsupportedFeature` (value or field
  refused). The consumer reports that error as it is. It does not work around
  it per board.
- Need something a board does differently (tagging model, persistence, port
  numbering, ...)? Add it to the common spec as a capability or a limit, then
  implement it in each driver. Do not add an `if` in the consumer.

Board behaviour lives in the board's driver, nowhere else.

`prometheus-exporter/internal/exporter/guard_test.go` and, in the repository
`terraform-provider-switchkit`, `internal/provider/guard_test.go` enforce this
(no `boards/` import, no board id in the sources). Do not weaken them. When you
add a board, add its id to `boardIDs` in both; if a test fails, fix the
consumer, not the test.

The exporter collects a family of metrics only when the switch lists its feature
in the capabilities, and exports only the fields the switch reports. A new
metric is a new common-API field or feature first, never a board condition.

## Layout

- `client/openapi.yaml`: the common API. `client.gen.go`, `server.gen.go`,
  `features.gen.go` are generated from it.
- `driver/`: `Driver` = the generated strict server interface;
  `Unimplemented` (generated) answers 501 for everything; `Register`, `Open`,
  `Dial` (auto-detection or forced `Board`), `NewClient` (in-process client);
  error helpers `NotFound`, `Invalid`, `UnsupportedValue`, `Unsupported`,
  `Device`, `Unauthorized`.
- `driver/all`: the only package that names boards (blank imports). Add new
  boards there.
- `boards/<board>/`: `openapi.yaml` (the wire API of that firmware),
  `client.gen.go` (generated), `driver.go` (the driver).
- `boards/common/mikrotik/`: one driver shared by the six MikroTik SwOS
  boards; each board only provides a `Spec` and a generated `pages.gen.go`.
- `prometheus-exporter/`: a package of the single root Go module (one
  `go.mod`).

## Workflow

1. Specs first: change `openapi.yaml`, then run `boards/generate-clients.sh`
   (all boards plus `client/`; pass `client` or board names to limit).
2. Never edit `*.gen.go`, nor the MikroTik `openapi.yaml` files (they come from
   firmware via `engine.js`: `mikrotik-extract-engine-from-firmware.sh`,
   `mikrotik-generate-openapi.sh`, `mikrotik-generate-pages.sh`).
3. A driver embeds `driver.Unimplemented`, overrides only what the board does,
   and declares exactly that in `GetCapabilities` (features, `portCount`,
   `persistence`, `limits`). A feature that is listed but not implemented, or
   the other way round, is a bug.
4. Refuse what the board cannot do with `driver.UnsupportedValue` (never
   silently ignore a field).
5. Verify against the real switch when you can. Mark what is unverified in
   the board spec (`x-verified: false`) and in the README.

## New board checklist

1. `boards/<board>/openapi.yaml`, then `boards/generate-clients.sh <board>`.
2. `boards/<board>/driver.go`: `ID`, `driver.Register(driver.Board{ID, Detect,
   Open})`, capabilities, operations.
3. A test against a fake switch (see `boards/sks3200-8e2x`,
   `boards/zx-swtgw218as`).
4. Blank import in `driver/all/all.go`.
5. Board id in `boardIDs` of the guard tests of the exporter and of the
   provider (repository `terraform-provider-switchkit`).
6. Update the coverage table in `README.md`.
7. `go build ./... && go vet ./... && go test ./...` at the root.

## Conventions

- Ports are 1-based in the common API. Translate in the driver if the wire is
  0-based.
- Common API semantics: `PATCH` merges, `PUT` replaces. Terraform resources
  must not need board knowledge to behave.
- Do not `git commit`; leave changes in the working tree.
- Go tooling can insert a duplicate `package` line at the top of a freshly
  created `.go` file: check new files before building.
