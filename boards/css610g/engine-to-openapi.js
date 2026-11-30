#!/usr/bin/env node
// Parses CSS610G's MikroTik SwOS Lite `engine.js` (the device's own
// minified web UI script) DIRECTLY into an OpenAPI 3.0 document, with
// human-readable `x-go-name` extensions so oapi-codegen produces a
// readable Go client (no hand-authored intermediate JSON schema file).
//
// Sibling of boards/css610pi/engine-to-openapi.js (CSS610PI). CSS610G's engine.js
// is STRUCTURALLY the same Lite dialect (same page-registry shape `k`/
// `.aa`, same W()/Y() registration helpers, same wire ids "i01","i0a",
// etc. - confirmed IDENTICAL wire keys to CSS610PI field-for-field) but is
// a genuinely DIFFERENT closure-compiler build: CSS610G's engine.js
// inserts one extra type-constructor function (a packed-multi-bit
// readonly display, `ya`, used only by the "Cable Pairs" field - not
// present at all in CSS610PI's build), which shifts nearly every
// subsequent single-letter type/property identifier down by one.
// Confirmed by direct diff of boards/css610g/2.21-CSS610G.js against
// boards/css610pi/2.21-CSS610PI.js:
//   - readonly/bool/enum/number types: C,D,E,F unchanged
//   - NEW (css610g only, unused by this generator, falls through to the
//     "raw" default case same as it would if left unclassified): ya
//   - signed-int/temperature type:    ya (pi) -> za (g)
//   - mac type:                       G unchanged
//   - ip type:                        H (pi) -> I (g)
//   - string (hex) type:              I (pi) -> J (g)
//   - uptime/duration type:           Aa (pi) -> Ba (g)
//   - composite-inline (.l members):  N unchanged, but its member-list
//     property key is `.l` (pi) -> `.j` (g)
//   - composite-slash (.a members):   O unchanged, member array key `.a`
//     unchanged in both
//   - readonly-display options array: `.s` (pi) -> `.o` (g) (affects
//     enumReadonly/packedBool/packedEnum2 classification, and the
//     portRef-vs-dynamic-array identity check for read-only fields)
//   - bool bitmask width / general array length: `.j` (pi) -> `.l` (g)
//   - number(F)/temperature(za) unit text: `.m` (pi) -> `.B` (g)
//   - number(F) SI-suffix (k/M/G) flag: `.l` (pi) -> `.j` (g)
//   - list sortCol: `.K` (pi) -> `.L` (g)
//   - array-shape vs object-shape page-render function identity: pi's
//     Z()/Fb() assign `c.S = eb` (array) / `c.S = db` (object); g's
//     Z()/Gb() assign `c.S = fb` (array) / `c.S = eb` (object) - i.e. the
//     SAME two function names (eb/db-family) get reused but with their
//     array/object roles reassigned in this build, so shape detection
//     must check against `fb`/`eb` here, not `eb`/`db`.
// Every OTHER property key used by this generator (`.id`,`.n`,`.t`,`.g`,
// `.u`,`.i`,`.H`,`.O`,`.da`,`.W`,`.M`,`.unique`,`.T`,`.refresh`,`.list`)
// was verified unchanged between the two builds by direct inspection.
// Port layout: CSS610G is fixed 8x Gigabit Ethernet + 2x SFP+ (10 ports
// total, matching CSS610PI's own port count) plus 2x DC power inputs -
// dynamic port-name arrays (n/da/ea/fa) and their fixed size are baked
// into engine.js itself here (no live /link.b hardware-detection needed,
// unlike the Classic-dialect css3xx/css354 generators), so no port-count
// CLI arguments are required.
//
// Usage: node boards/css610g/engine-to-openapi.js <engine.js> <out.openapi.json> [wire-kinds.gen.go]

"use strict";
const vm = require("vm");
const fs = require("fs");
const { writeWireKindsGo } = require("../build/wire-kinds-go.js");

const [, , enginePath, outPath, wireKindsGoOut] = process.argv;
if (!enginePath || !outPath) {
  console.error("usage: engine-to-openapi.js <engine.js> <out.openapi.json> [wire-kinds.gen.go]");
  process.exit(2);
}

const src = fs.readFileSync(enginePath, "utf8");

// ---------------------------------------------------------------------------
// Step 1: execute engine.js in a sandbox and pull out its live page registry
// plus the identities of its type-constructor functions and dynamic
// port-name arrays (n/da/ea/fa), all needed for classification below.
// ---------------------------------------------------------------------------

const sandbox = {
  window: {},
  document: { getElementById: () => ({}) },
  console,
  Date,
  Math,
  XMLHttpRequest: function () {},
  FormData: function () {},
  setTimeout: () => 0,
  setInterval: () => 0,
  clearInterval: () => {},
  location: { hash: "" },
};
vm.createContext(sandbox);

const driver = `
${src}
Kb();
globalThis.__PAGES__ = k;
globalThis.__TYPES__ = { C, D, E, F, G, H: I, I: J, N, O, ya: za, Aa: Ba };
globalThis.__DYNAMIC_ARRAYS__ = { n, da, ea, fa };
`;
vm.runInContext(driver, sandbox, { filename: "engine.js" });

const PAGES = sandbox.__PAGES__;
const TYPES = sandbox.__TYPES__;
const DYN = sandbox.__DYNAMIC_ARRAYS__;

// ---------------------------------------------------------------------------
// Step 2: merge all tab entries that share the same wire `url` into one
// endpoint descriptor (e.g. fwd.b backs 3 tabs: Port Isolation, Forwarding,
// VLAN; sys.b backs 4 groups: RSTP General, Health, System General, DHCP &
// PPPoE Snooping).
// ---------------------------------------------------------------------------

/** @type {Map<string, {shape:string, refreshMs:?number, readOnly:boolean, arrayLength:?number, listMax:?number, sortCol:?number, tabs:string[], fields:Map<string, object>}>} */
const endpoints = new Map();

for (const tabId in PAGES) {
  const tab = PAGES[tabId];
  for (const c of tab.aa) {
    if (typeof c.url !== "string") continue; // action-only entry (no wire data)
    let shape;
    if (c.list) shape = "list";
    else if (c.S && c.S.name === "fb") shape = "array";
    else if (c.S && c.S.name === "eb") shape = "object";
    else shape = "object";

    let ep = endpoints.get(c.url);
    if (!ep) {
      ep = {
        shape,
        refreshMs: c.refresh ?? null,
        readOnly: !!c.g,
        arrayLength: shape === "array" ? c.l || 10 : null,
        listMax: c.T ?? null,
        sortCol: c.L ?? null,
        tabs: [],
        fields: new Map(),
      };
      endpoints.set(c.url, ep);
    }
    ep.readOnly = ep.readOnly && !!c.g;
    ep.tabs.push(tab.title);

    if (Array.isArray(c.A)) {
      const fieldArrayLength = shape === "array" ? c.l || 10 : null;
      flattenFields(c.A, null, null, ep.fields, shape, fieldArrayLength);
    }
  }
}

// ---------------------------------------------------------------------------
// Flatten group/composite (N/O) wrappers down to real wire-keyed leaf fields.
// A single endpoint (wire url) can be backed by multiple UI tabs whose own
// per-tab shape differs (e.g. fwd.b: "Port Isolation" is object-shaped while
// "Forwarding"/"VLAN" are array-shaped) - each leaf therefore carries ITS OWN
// originating tab's shape/arrayLength rather than relying on one shape for
// the whole endpoint.
// ---------------------------------------------------------------------------

function flattenFields(list, outerLabel, groupLabel, out, fieldShape, fieldArrayLength) {
  let currentGroup = groupLabel;
  for (const d of list) {
    if (typeof d.t === "string") {
      // UI-only marker: "group", "buttons", "hr", "span", "static", ...
      if (d.t === "group") currentGroup = d.n || d.c || currentGroup;
      continue;
    }
    if (d.t === TYPES.N) {
      flattenFields(d.j, d.n || outerLabel, currentGroup, out, fieldShape, fieldArrayLength);
      continue;
    }
    if (d.t === TYPES.O) {
      flattenFields(d.a, d.n || outerLabel, currentGroup, out, fieldShape, fieldArrayLength);
      continue;
    }
    if (!d.id) continue; // shouldn't happen for leaf fields
    // Priority: own label > inherited group/composite label > the ACL "Drop"
    // checkbox's oddball `.m` suffix-text-as-label (engine.js has no `.n` for
    // it at all, relying on `.m` being rendered right after the checkbox).
    const label = d.n || outerLabel || d.m || d.id;
    const leaf = { ...d, label, group: currentGroup, fieldShape, fieldArrayLength };
    if (!out.has(d.id)) out.set(d.id, leaf);
  }
}

// ---------------------------------------------------------------------------
// Step 3: classify each leaf field's wire "kind" from its `.t` identity and
// flags, matching the semantics documented in engine.js's own C/D/E/F/G/I/J/
// N/O/za/Ba type-function pairs (.v decode / .s encode).
// ---------------------------------------------------------------------------

function classify(f) {
  const t = f.t;
  if (t === TYPES.D) {
    return f.l > 1
      ? { kind: "boolBitmask", bitWidth: f.l }
      : { kind: "bool" };
  }
  if (t === TYPES.E) {
    const isPortRef = Object.values(DYN).some((arr) => arr === f.u);
    return isPortRef
      ? { kind: "portRef", writable: true }
      : { kind: "enum", options: f.u, writable: true };
  }
  if (t === TYPES.F) {
    return {
      kind: f.H ? "uint64Low" : "int",
      scale: f.scale,
      unit: f.B,
      max: f.max,
      min: f.min,
      hex: f.O === 16,
      siSuffix: !!f.j,
      pairAlias: f.H,
    };
  }
  if (t === TYPES.ya) {
    return {
      kind: "signedInt",
      scale: f.scale,
      unit: f.B,
      bitWidth: f.da || 16,
    };
  }
  if (t === TYPES.G) return { kind: "mac" };
  if (t === TYPES.H) return { kind: "ip" };
  if (t === TYPES.I) return { kind: "string", maxBytes: f.W };
  if (t === TYPES.Aa) return { kind: "duration", scale: f.scale };
  // Default type is C (generic readonly display) - Db() fills this in when
  // `.t` is omitted in the source.
  if (f.N && f.M && Array.isArray(f.o) && f.o.length === 4) {
    return { kind: "packedEnum2", options: f.o, pairAlias: f.N };
  }
  if (f.M && Array.isArray(f.o)) {
    return { kind: "packedBool", options: f.o };
  }
  if (Array.isArray(f.o)) {
    const isPortRef = Object.values(DYN).some((arr) => arr === f.o);
    return isPortRef
      ? { kind: "portRef" }
      : { kind: "enumReadonly", options: f.o };
  }
  return { kind: "raw", scale: f.scale, unit: f.B, siSuffix: !!f.j };
}

// ---------------------------------------------------------------------------
// Step 4: Go-friendly naming. Generic PascalCase-from-label, with a small
// curated override table for the handful of fields whose engine.js label is
// ambiguous within their own endpoint (e.g. "Speed" appears twice: a
// read-only display and a writable control; ACL reuses "Priority"/"DSCP" for
// both its match and action sections). Wire ids verified identical to
// CSS610PI, so the override table is reused as-is. Everything else is
// auto-derived.
// ---------------------------------------------------------------------------

function pascalWord(w) {
  return w.charAt(0).toUpperCase() + w.slice(1).toLowerCase();
}

function pascalCase(label) {
  const words = String(label)
    .replace(/[()]/g, " ")
    .split(/[^a-zA-Z0-9+]+/)
    .filter(Boolean);
  let name = words.map(pascalWord).join("") || "Field";
  if (/^[0-9]/.test(name)) name = `V${name}`; // Go identifiers can't start with a digit
  return name;
}

// endpoint -> wire id -> explicit Go name override, for fields whose label
// collides with a sibling on the same endpoint.
const NAME_OVERRIDES = {
  "link.b": {
    i08: "Speed", i05: "SpeedControl",
    i07: "Duplex", i03: "DuplexControl",
    i16: "FlowControlTx", i12: "FlowControlRx", i13: "FlowControlState", i14: "FlowControlState",
    i06: "LinkState", i15: "LinkState",
  },
  "rstp.b": {
    i06: "Type", i07: "Type",
    i08: "State", i09: "State",
  },
  "sys.b": {
    i19: "AllowFromAddress", i1a: "AllowFromPrefixLen",
    i10: "RootBridgeCost", i11: "RootBridgeMac",
    i16: "Psu1Current", i15: "Psu1Voltage",
    i1f: "Psu2Current", i1e: "Psu2Voltage",
  },
  "!stats.b": {
    i09: "FramesUpTo64", i0a: "Frames65To127", i0b: "Frames128To255",
    i0c: "Frames256To511", i0d: "Frames512To1023", i0e: "Frames1024Plus",
  },
  "acl.b": {
    i09: "Priority", i16: "ActionPriority",
    i11: "Dscp", i17: "ActionDscp",
    i02: "MacSrcAddress", i03: "MacSrcMask",
    i04: "MacDstAddress", i05: "MacDstMask",
    i0a: "IpSrcAddress", i0b: "IpSrcPrefixLen", i0c: "IpSrcPort",
    i0d: "IpDstAddress", i0e: "IpDstPrefixLen", i0f: "IpDstPort",
    i15: "SetVlanId",
  },
};

function goName(endpoint, id, label, group, usedNames) {
  const override = NAME_OVERRIDES[endpoint] && NAME_OVERRIDES[endpoint][id];
  let base = override || pascalCase(label);
  if (!usedNames.has(base)) {
    usedNames.set(base, true);
    return base;
  }
  // Collision: prefer prefixing with the field's group name over a bare
  // numeric suffix.
  if (!override && group) {
    const grouped = `${pascalCase(group)}${base}`;
    if (!usedNames.has(grouped)) {
      usedNames.set(grouped, true);
      return grouped;
    }
  }
  let i = 2;
  while (usedNames.has(`${base}${i}`)) ++i;
  usedNames.set(`${base}${i}`, true);
  return `${base}${i}`;
}

// ---------------------------------------------------------------------------
// Step 5: emit OpenAPI 3.0 document.
// ---------------------------------------------------------------------------

function pascalEndpoint(endpoint) {
  const base = endpoint.replace(/^!/, "").replace(/\.b$/, "");
  return base.charAt(0).toUpperCase() + base.slice(1).toLowerCase();
}

function enumVarNames(options) {
  return options.map((o, i) => pascalCase(String(o)) || `Value${i}`);
}

function stripTags(s) {
  return String(s).replace(/<[^>]+>/g, "");
}

function scalarSchema(kind, f) {
  switch (kind.kind) {
    case "bool":
    case "boolBitmask": {
      const s = { type: "integer", format: "int64" };
      if (kind.kind === "boolBitmask") {
        s.description = `Bit-packed integer, 1 bit per port (bit 0 = port 1, LSB first, ${kind.bitWidth} ports).`;
      } else {
        s.description = "Boolean flag (0/1).";
      }
      return s;
    }
    case "enum": {
      const s = {
        type: "integer",
        format: "int32",
        enum: kind.options.map((_, i) => i),
        description: `Values: ${kind.options.map((o, i) => `${i}=${o}`).join(", ")}`,
      };
      s["x-enum-varnames"] = enumVarNames(kind.options);
      return s;
    }
    case "enumReadonly": {
      const s = {
        type: "integer",
        format: "int32",
        enum: kind.options.map((_, i) => i),
        readOnly: true,
        description: `Read-only. Values: ${kind.options.map((o, i) => `${i}=${stripTags(o)}`).join(", ")}`,
      };
      s["x-enum-varnames"] = enumVarNames(kind.options.map(stripTags));
      return s;
    }
    case "portRef":
      return {
        type: "integer",
        format: "int32",
        description: "Enum whose labels are the device's live port names (not static).",
      };
    case "packedBool": {
      const s = {
        type: "integer",
        format: "int32",
        readOnly: true,
        description: `Read-only single bit. Values: 0=${kind.options[0]}, 1=${kind.options[1]}.`,
      };
      return s;
    }
    case "packedEnum2": {
      const s = {
        type: "integer",
        format: "int32",
        readOnly: true,
        description: `Read-only combined 2-bit value (this key = low bit, "${kind.pairAlias}" = high bit). Values: ${kind.options.map((o, i) => `${i}=${stripTags(o)}`).join(", ")}.`,
      };
      s["x-enum-varnames"] = enumVarNames(kind.options.map(stripTags));
      return s;
    }
    case "int":
    case "uint64Low": {
      const s = { type: "integer", format: "int64" };
      const notes = [];
      if (kind.hex) notes.push("hex-encoded");
      if (kind.scale && kind.scale !== 1) notes.push(`scale ${kind.scale}`);
      if (kind.unit) notes.push(`unit "${kind.unit}"`);
      if (kind.siSuffix) notes.push("SI k/M/G formatted in the UI");
      if (kind.min != null) s.minimum = kind.min;
      if (kind.max != null) s.maximum = kind.max;
      if (kind.kind === "uint64Low") notes.push(`low 32 bits of a 64-bit counter (high 32 bits in "${kind.pairAlias}")`);
      if (notes.length) s.description = notes.join(", ");
      return s;
    }
    case "signedInt": {
      const s = { type: "integer", format: "int64" };
      const notes = [`signed (${kind.bitWidth}-bit two's complement on the wire)`];
      if (kind.scale && kind.scale !== 1) notes.push(`scale ${kind.scale}`);
      if (kind.unit) notes.push(`unit "${kind.unit}"`);
      s.description = notes.join(", ");
      return s;
    }
    case "mac":
      return { type: "string", description: "MAC address, hex-encoded on the wire (AA:BB:CC:DD:EE:FF)." };
    case "ip":
      return { type: "string", format: "ipv4", description: "IPv4 address. Wire value's first dotted octet is the least significant byte (little-endian relative to the dotted-decimal octet order); the client transport (see swoswire) decodes it to dotted-decimal automatically." };
    case "string":
      return { type: "string", description: `String, hex-encoded ASCII bytes on the wire${f.maxBytes ? ` (max ${f.maxBytes} bytes)` : ""}.` };
    case "duration":
      return { type: "integer", format: "int64", readOnly: true, description: "Uptime in seconds." };
    default: {
      const s = { type: "integer", format: "int64", readOnly: true };
      const notes = ["Read-only display value"];
      if (kind.scale && kind.scale !== 1) notes.push(`scale ${kind.scale}`);
      if (kind.unit) notes.push(`unit "${kind.unit}"`);
      if (kind.siSuffix) notes.push("SI k/M/G formatted in the UI");
      s.description = notes.join(", ");
      return s;
    }
  }
}

function buildPropertiesForEndpoint(endpoint, ep) {
  const properties = {};
  const usedNames = new Map();
  const semanticKinds = {};

  for (const [id, f] of ep.fields) {
    const kind = classify(f);
    if (kind.kind === "mac" || kind.kind === "string" || kind.kind === "ip") {
      semanticKinds[id] = kind.kind;
    }
    let schema = scalarSchema(kind, f);
    const scalarKinds = new Set(["bool", "boolBitmask", "packedBool", "packedEnum2"]);
    if (f.fieldShape === "array" && !scalarKinds.has(kind.kind)) {
      schema = {
        type: "array",
        items: schema,
        minItems: f.fieldArrayLength,
        maxItems: f.fieldArrayLength,
        description: schema.description,
      };
      delete schema.items.description;
    }
    schema.description = [f.label, f.group ? `(group: ${f.group})` : null, schema.description]
      .filter(Boolean)
      .join(". ");
    schema["x-go-name"] = goName(endpoint, id, f.label, f.group, usedNames);
    if (f.g || kind.writable === false) schema.readOnly = true;
    if (f.i !== undefined) schema.description += ` Sentinel/default value: ${JSON.stringify(f.i)}.`;
    if (f.unique) schema.description += " Must be unique across list entries.";
    properties[id] = schema;
  }
  return { properties, semanticKinds };
}

const schemas = {};
const paths = {};
const wireKinds = {};

for (const [endpoint, ep] of endpoints) {
  const name = pascalEndpoint(endpoint);
  const { properties, semanticKinds } = buildPropertiesForEndpoint(endpoint, ep);
  if (Object.keys(semanticKinds).length) wireKinds[`/${endpoint}`] = semanticKinds;

  if (ep.shape === "list") {
    const itemSchemaName = `${name}Item`;
    schemas[itemSchemaName] = {
      type: "object",
      properties,
      "x-go-name": itemSchemaName,
    };
    schemas[`${name}List`] = {
      type: "array",
      items: { $ref: `#/components/schemas/${itemSchemaName}` },
      "x-go-name": `${name}List`,
    };
    if (ep.listMax) schemas[`${name}List`].maxItems = ep.listMax;
  } else {
    schemas[`${name}Page`] = {
      type: "object",
      properties,
      "x-go-name": `${name}Page`,
    };
  }

  const responseSchemaName = ep.shape === "list" ? `${name}List` : `${name}Page`;
  const descParts = [`Backs tab(s): ${[...new Set(ep.tabs)].join(", ")}.`];
  if (ep.refreshMs) descParts.push(`Device suggests polling every ${ep.refreshMs}ms.`);
  if (ep.readOnly) descParts.push("Read-only endpoint.");
  if (ep.listMax) descParts.push(`Max ${ep.listMax} entries.`);

  paths[`/${endpoint}`] = {
    get: {
      operationId: `get${name}`,
      tags: [ep.shape],
      summary: `GET /${endpoint} - ${name}`,
      description: descParts.join(" "),
      responses: {
        200: {
          description: `${name} data`,
          content: {
            "application/json": {
              schema: { $ref: `#/components/schemas/${responseSchemaName}` },
            },
          },
        },
      },
    },
  };

  if (!ep.readOnly) {
    paths[`/${endpoint}`].post = {
      operationId: `put${name}`,
      tags: [ep.shape],
      summary: `POST /${endpoint} - update ${name}`,
      description: `Writes ${name} configuration back to the device (full replace, not a partial diff - the device's own UI always re-sends every field). The device only accepts a plain HTTP POST with a proprietary text/plain body (not real JSON); this operation models a normal JSON request body for a readable Go API, and swoswire.Transport rewrites it into the device's actual wire encoding before sending.`,
      requestBody: {
        required: true,
        content: {
          "application/json": {
            schema: { $ref: `#/components/schemas/${responseSchemaName}` },
          },
        },
      },
      responses: {
        200: { description: "Changes applied." },
      },
    };
  }
}

const doc = {
  openapi: "3.0.3",
  info: {
    title: "MikroTik SwOS Lite API - CSS610G",
    version: "1.0.0",
    description:
      "Field map for the SwOS Lite protocol (indexed iNN wire keys), parsed directly from the device's own engine.js at codegen time (see boards/css610g/engine-to-openapi.js) - no hand-authored intermediate schema. Property names are the device's own wire keys; each carries an `x-go-name` extension with a human-readable Go identifier so the generated client is readable. Writable endpoints also expose a POST operation (`put<Name>`) for updating configuration; the device's proprietary non-JSON wire encoding is handled transparently by swoswire.Transport.",
  },
  servers: [
    { url: "http://{host}", variables: { host: { default: "192.168.88.1" } } },
  ],
  paths,
  components: { schemas },
};

fs.writeFileSync(outPath, JSON.stringify(doc, null, 2) + "\n");
console.log(`Wrote ${outPath} (${Object.keys(paths).length} endpoints, ${Object.keys(schemas).length} schemas)`);

if (wireKindsGoOut) writeWireKindsGo(wireKindsGoOut, "css610g", "Css610gWireKinds", wireKinds);
