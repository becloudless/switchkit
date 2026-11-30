#!/usr/bin/env node
// Parses CSS328P's MikroTik SwOS CLASSIC engine.js DIRECTLY into an
// OpenAPI 3.0 document, with human-readable `x-go-name` extensions so
// oapi-codegen produces a readable Go client. Sibling of
// boards/css106p/engine-to-openapi.js (the CSS106P/
// RB260GS build) and boards/css318g/engine-to-openapi.js
// (CSS318G) - CSS328P and CSS318G share this exact engine.js build
// byte-for-byte (confirmed identical minified identifiers; only each
// board's own hardcoded `Ub()` branch differs - board name assignment,
// port-count-dependent globals like PoE/fan capability), but each board
// gets its own dedicated generator file (rather than one shared
// parameterized script) so they can diverge independently if a future
// firmware build shifts one board's identifiers but not the other's.
// This build reassigns essentially every single/double-letter identifier
// AND object-literal property key vs. the CSS106P build, so it needs its
// own dedicated sandbox driver / classify() / property-key table.
//
// CSS354 looked like a likely family member structurally (same
// page-registry shape, same V()/W()/Tb()/Ub() entrypoints) but turned out
// to use a genuinely different letter allocation throughout (verified by
// direct inspection of boards/css354/2.18-CSS354.js - nearly every
// single-letter identifier is shifted by one vs this build), so it has
// its own dedicated generator instead:
// boards/css354/engine-to-openapi.js. Don't assume a new
// board is compatible with this file just because it shares this
// structural shape - verify the actual type-constructor/port-variable
// letters first.
//
// Key differences from the CSS106P build, reverse-engineered directly from
// this engine.js:
//   - page registry: `l` (not `k`); tab entries array: `.ia` (not `.da`)
//   - page registration fn: `V()` (not `X()`); tab/page-entry ctor: `W()`
//     (not `Y()`); entrypoint: `Tb()` (not `Gb()`) - Tb() sets the board
//     vars then calls `Ub()`, which does the actual V()/W() registration
//     AND hardcodes the board name (`n=...`) and PoE/fan capability flags
//     unconditionally for whichever specific board's firmware this is.
//   - type constructors: default/readonly=E, bool=F, enum-select=G,
//     number=H, ranged-number=I, mac=J, ip=K, string=M (same),
//     composite-inline=N, composite-slash=O (vs G/H/I/J/ya/K/L/M/Aa/N).
//     E/F/G/H/I/J/M/N/O are confirmed IDENTICAL letters (and function
//     bodies) across boards/css318g and boards/css328p, BUT the ip-address
//     type constructor's letter is NOT stable across builds (css318g: K,
//     css328p: L - K isn't even defined in that file) - some unrelated
//     upstream identifier evidently shifts the letter-allocation counter
//     between builds. To stay robust to this (and any future build
//     shifting further), the ip-type function is located dynamically by
//     matching its distinctive body text via regex rather than assumed to
//     be a fixed letter; every other type letter is assumed stable since
//     verified identical so far.
//   - Port count (`p`), SFP count (`t`) and derived globals (`da`=p-t,
//     `u`=SFP start index) are normally filled in from a live device's
//     `/link.b` GET response during page load, which we don't have in the
//     sandbox - the caller must pass the board's known fixed port layout
//     on the command line. PoE-gated pages/fields (`cc`/`Yb` etc.) are
//     also hardcoded per-board inside `Ub()` itself, so those come along
//     for free once the correct engine.js is loaded.
//
// Usage: node boards/css328p/engine-to-openapi.js <engine.js> <out.json> <board-slug> <total-ports> <sfp-ports> [wire-kinds.gen.go]
//   board-slug   lowercase board id, e.g. "css328p" - used to derive the
//                Go wire-kinds variable name (<PascalSlug>WireKinds)
//                and the OpenAPI doc title.
//   total-ports  total physical port count (GbE + SFP+), e.g. 28 for
//                CSS328P (24 GbE + 4 SFP+).
//   sfp-ports    SFP+ port count, e.g. 4 for CSS328P.

"use strict";
const vm = require("vm");
const fs = require("fs");
const { writeWireKindsGo } = require("../build/wire-kinds-go.js");

const [, , enginePath, outPath, boardSlug, totalPortsArg, sfpPortsArg, wireKindsGoOut] = process.argv;
if (!enginePath || !outPath || !boardSlug || !totalPortsArg || !sfpPortsArg) {
  console.error(
    "usage: engine-to-openapi.js <engine.js> <out.json> <board-slug> <total-ports> <sfp-ports> [wire-kinds.gen.go]"
  );
  process.exit(2);
}
const totalPorts = Number(totalPortsArg);
const sfpPorts = Number(sfpPortsArg);

const src = fs.readFileSync(enginePath, "utf8");

// ---------------------------------------------------------------------------
// Step 1: execute engine.js in a sandbox, hardcode the board's fixed port
// layout (no live hardware-detection response available), run the real
// registration entrypoint, and pull out its live page registry plus the
// identities of its type-constructor functions and dynamic port-name
// objects, needed for classification below.
// ---------------------------------------------------------------------------

const sandbox = {
  window: {},
  document: { getElementById: (id) => (id === "tabs" ? null : {}) },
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

// The ip-address type constructor's letter isn't stable across builds in
// this family (see header comment) - locate it dynamically by its
// distinctive decode/encode body rather than assuming a fixed name.
const ipTypeMatch = src.match(
  /function ([A-Z]\w?)\(a,b,c\)\{if\(b\.g\)return E\(a,b,c\);a=ya\(\);a\.id=b\.id\+c;return a\}\1\.C=function\(a,b,c,e\)\{a=b\[a\.id\]\|\|0;b="";if\(0!=a\)for\(let d=0;4>d;\+\+d\)/
);
if (!ipTypeMatch) {
  throw new Error("could not locate the ip-address type constructor function in engine.js (unrecognized build)");
}
const ipTypeName = ipTypeMatch[1];

const driver = `
${src}
p = ${JSON.stringify(totalPorts)};
t = ${JSON.stringify(sfpPorts)};
da = p - t;
u = da;
m = ${JSON.stringify(boardSlug.toUpperCase())};
Tb();
globalThis.__PAGES__ = l;
globalThis.__TYPES__ = { E, F, G, H, I, J, M, N, O, IP: ${ipTypeName} };
globalThis.__DYNAMIC_OBJS__ = { v, fa };
globalThis.__BOARD__ = n;
`;
vm.runInContext(driver, sandbox, { filename: "engine.js" });

const PAGES = sandbox.__PAGES__;
const TYPES = sandbox.__TYPES__;
const DYN = sandbox.__DYNAMIC_OBJS__;

console.error(`Detected board after normalization: ${sandbox.__BOARD__}`);

// ---------------------------------------------------------------------------
// Step 2: merge all tab entries that share the same wire `url` into one
// endpoint descriptor (e.g. fwd.b backs both Forwarding and VLAN tabs;
// !stats.b backs both Statistics and Errors tabs).
// ---------------------------------------------------------------------------

const endpoints = new Map();

for (const tabId in PAGES) {
  const tab = PAGES[tabId];
  for (const c of tab.ia) {
    if (typeof c.url !== "string") continue; // action-only entry (no wire data)
    const shape = c.list ? "list" : c.Ia ? "object" : "array";

    let ep = endpoints.get(c.url);
    if (!ep) {
      ep = {
        shape,
        refreshMs: c.refresh ?? null,
        readOnly: !!c.g,
        arrayLength: shape === "array" ? c.o || totalPorts : null,
        listMax: c.$ ?? null,
        tabs: [],
        fields: new Map(),
      };
      endpoints.set(c.url, ep);
    }
    ep.readOnly = ep.readOnly && !!c.g;
    ep.tabs.push(tab.title);

    if (Array.isArray(c.D)) {
      const fieldArrayLength = shape === "array" ? c.o || totalPorts : null;
      flattenFields(c.D, null, null, ep.fields, shape, fieldArrayLength);
    }
  }
}

// ---------------------------------------------------------------------------
// Flatten group/composite (N/O) wrappers down to real wire-keyed leaf
// fields (the wire JSON has no nesting for these). Shape/arrayLength are
// tracked PER FIELD (from that field's own originating tab), not per
// endpoint, since a single url can be backed by multiple tabs with
// genuinely different shapes for different field subsets (e.g. fwd.b's
// "Port Isolation" tab is object-shaped while its "Forwarding"/"VLAN" tabs
// are array-shaped).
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
      flattenFields(d.m, d.n || outerLabel, currentGroup, out, fieldShape, fieldArrayLength);
      continue;
    }
    if (d.t === TYPES.O) {
      flattenFields(d.a, d.n || outerLabel, currentGroup, out, fieldShape, fieldArrayLength);
      continue;
    }
    if (!d.id) continue; // shouldn't happen for leaf fields
    // Priority: own label > inherited group/composite label > the checkbox
    // trailing-label text `.i` (e.g. ACL's "Mirror" field has no `.n` at
    // all, relying on `.i` being rendered right after the checkbox).
    const label = d.n || outerLabel || d.i || d.id;
    const leaf = { ...d, label, group: currentGroup, fieldShape, fieldArrayLength };
    if (!out.has(d.id)) out.set(d.id, leaf);
  }
}

// ---------------------------------------------------------------------------
// Step 3: classify each leaf field's wire "kind" from its `.t` identity and
// flags, matching the semantics of engine.js's own E.C/F.C/etc (decode) /
// .B (encode) methods.
// ---------------------------------------------------------------------------

function classify(f) {
  const t = f.t;
  if (t === TYPES.F) {
    return f.o > 1 ? { kind: "boolBitmask", bitWidth: f.o } : { kind: "bool" };
  }
  if (t === TYPES.G) {
    const isPortRef = Object.values(DYN).some((o) => o === f.v);
    return isPortRef
      ? { kind: "portRef", writable: true }
      : { kind: "enum", options: f.v, writable: true };
  }
  if (t === TYPES.H) {
    return {
      kind: f.I ? "uint64Low" : "int",
      scale: f.scale,
      unit: f.i,
      max: f.max,
      min: f.min,
      hex: f.S === 16,
      siSuffix: !!f.m,
      pairAlias: f.I,
    };
  }
  if (t === TYPES.I) {
    return { kind: "signedInt", scale: f.scale, unit: f.i, bitWidth: f.G || 16 };
  }
  if (t === TYPES.J) return { kind: "mac" };
  if (t === TYPES.IP) return { kind: "ip" };
  if (t === TYPES.M) return { kind: "string", maxBytes: f.ha };
  // Default type is E (generic readonly display) - Nb() fills this in when
  // `.t` is omitted in the source. Dynamic port-name containers (v/fa) are
  // plain objects here (not arrays), so this identity check must run before
  // any Array.isArray gating below.
  if (Object.values(DYN).some((o) => o === f.s)) {
    return { kind: "portRef" };
  }
  if (f.M && f.X && Array.isArray(f.s) && f.s.length === 4) {
    return { kind: "packedEnum2", options: f.s, pairAlias: f.X };
  }
  if (f.M && Array.isArray(f.s)) {
    return { kind: "packedBool", options: f.s };
  }
  if (Array.isArray(f.s)) {
    return { kind: "enumReadonly", options: f.s };
  }
  return { kind: "raw", scale: f.scale, unit: f.i, siSuffix: !!f.m };
}

// ---------------------------------------------------------------------------
// Step 4: Go-friendly naming. Generic PascalCase-from-label, with a small
// curated override table for fields whose engine.js label is ambiguous
// within their own endpoint. Everything else is auto-derived.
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
// collides with a sibling on the same endpoint. Verified identical field
// ids across css318g/css328p (same engine.js build).
const NAME_OVERRIDES = {
  "link.b": {
    spd: "Speed", spdc: "SpeedControl",
    dpx: "Duplex", dpxc: "DuplexControl",
    fctc: "FlowControlTxCapable", fctr: "FlowControlRxCapable", tfct: "FlowControlTxRx",
  },
  "rstp.b": {
    p2p: "Type", edge: "Type",
    lrn: "State", fwd: "State",
  },
  "sys.b": {
    rpr: "RootBridgeCost", rmac: "RootBridgeMac",
    alla: "AllowFromAddress", allm: "AllowFromPrefixLen",
    p1c: "Psu1Current", p1v: "Psu1Voltage",
    p2c: "Psu2Current", p2v: "Psu2Voltage",
  },
  "stats.b": {
    tq: "TxQueue", tqb: "TxQueueBytes",
  },
  "acl.b": {
    smac: "MacSrcAddress", smsk: "MacSrcMask",
    dmac: "MacDstAddress", dmsk: "MacDstMask",
    sip: "IpSrcAddress", sipm: "IpSrcPrefixLen", sprt: "IpSrcPort",
    dip: "IpDstAddress", dipm: "IpDstPrefixLen", dprt: "IpDstPort",
    vtag: "VlanTagPresence", vlan: "VlanId",
    prio: "Priority", spri: "ActionPriority",
    mirr: "Mirror", drop: "Drop", rdto: "RedirectTo", redr: "RedirectEnabled",
    svid: "SetVlanId",
  },
};

function goName(endpoint, id, label, group, usedNames) {
  const override = NAME_OVERRIDES[endpoint] && NAME_OVERRIDES[endpoint][id];
  let base = override || pascalCase(label);
  if (!usedNames.has(base)) {
    usedNames.set(base, true);
    return base;
  }
  // Collision (e.g. Stats' Rx/Tx groups both have a "Bytes" field): prefer
  // prefixing with the field's group name over a bare numeric suffix.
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

function stripTags(s) {
  return String(s).replace(/<[^>]+>/g, "");
}

function enumVarNames(options) {
  return options.map((o, i) => pascalCase(String(o)) || `Value${i}`);
}

function scalarSchema(kind, f) {
  switch (kind.kind) {
    case "bool":
    case "boolBitmask": {
      const s = { type: "integer", format: "int64" };
      s.description =
        kind.kind === "boolBitmask"
          ? `Bit-packed integer, 1 bit per port (bit 0 = port 1, LSB first, ${kind.bitWidth} ports).`
          : "Boolean flag (0/1).";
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
    case "packedBool":
      return {
        type: "integer",
        format: "int32",
        readOnly: true,
        description: `Read-only single bit. Values: 0=${kind.options[0]}, 1=${kind.options[1]}.`,
      };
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
      const notes = [`signed (${kind.bitWidth}-bit two's complement on the wire)`];
      if (kind.scale && kind.scale !== 1) notes.push(`scale ${kind.scale}`);
      if (kind.unit) notes.push(`unit "${kind.unit}"`);
      return { type: "integer", format: "int64", description: notes.join(", ") };
    }
    case "mac":
      return { type: "string", description: "MAC address, hex-encoded on the wire (AA:BB:CC:DD:EE:FF)." };
    case "ip":
      return { type: "string", format: "ipv4", description: "IPv4 address. Wire value's first dotted octet is the least significant byte (little-endian relative to the dotted-decimal octet order); the client transport (see swoswire) decodes it to dotted-decimal automatically." };
    case "string":
      return { type: "string", description: `String, hex-encoded ASCII bytes on the wire${f.maxBytes ? ` (max ${f.maxBytes} bytes)` : ""}.` };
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
    if (f.u !== undefined) schema.description += ` Sentinel/default value: ${JSON.stringify(f.u)}.`;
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
    schemas[itemSchemaName] = { type: "object", properties, "x-go-name": itemSchemaName };
    schemas[`${name}List`] = {
      type: "array",
      items: { $ref: `#/components/schemas/${itemSchemaName}` },
      "x-go-name": `${name}List`,
    };
    if (ep.listMax) schemas[`${name}List`].maxItems = ep.listMax;
  } else {
    schemas[`${name}Page`] = { type: "object", properties, "x-go-name": `${name}Page` };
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
            "application/json": { schema: { $ref: `#/components/schemas/${responseSchemaName}` } },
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
          "application/json": { schema: { $ref: `#/components/schemas/${responseSchemaName}` } },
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
    title: `MikroTik SwOS API - ${sandbox.__BOARD__}`,
    version: "1.0.0",
    description:
      `Field map for the SwOS classic protocol (mnemonic wire keys), parsed directly from the device's own engine.js at codegen time (see boards/css328p/engine-to-openapi.js) - no hand-authored intermediate schema. Property names are the device's own wire keys; each carries an \`x-go-name\` extension with a human-readable Go identifier so the generated client is readable. Board variant: ${sandbox.__BOARD__}. Writable endpoints also expose a POST operation (\`put<Name>\`) for updating configuration; the device's proprietary non-JSON wire encoding is handled transparently by swoswire.Transport. Port layout (${totalPorts} total, ${sfpPorts} SFP+) is hardcoded in the generator since it's normally hardware-detected at runtime; PoE/fan/temperature-sensor-gated fields come from this board's own engine.js build and are only present if that build's hardcoded capability flags enable them.`,
  },
  servers: [{ url: "http://{host}", variables: { host: { default: "192.168.88.1" } } }],
  paths,
  components: { schemas },
};

fs.writeFileSync(outPath, JSON.stringify(doc, null, 2) + "\n");
console.log(`Wrote ${outPath} (${Object.keys(paths).length} endpoints, ${Object.keys(schemas).length} schemas)`);

if (wireKindsGoOut) {
  const pascalSlug = boardSlug.charAt(0).toUpperCase() + boardSlug.slice(1).toLowerCase();
  writeWireKindsGo(wireKindsGoOut, boardSlug, `${pascalSlug}WireKinds`, wireKinds);
}
