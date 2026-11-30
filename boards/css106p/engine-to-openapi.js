#!/usr/bin/env node
// Parses a MikroTik SwOS (classic protocol, non-Lite) `engine.js` DIRECTLY
// into an OpenAPI 3.0 document, with human-readable `x-go-name` extensions
// so oapi-codegen produces a readable Go client. This build is used by
// CSS106P (also covers RB260GS). Sibling of
// boards/css610pi/engine-to-openapi.js (which targets the Lite
// protocol dialect) - the two protocols use structurally similar but
// DIFFERENTLY-MINIFIED identifiers (different closure-compiler builds
// rename single-letter object-literal property keys arbitrarily per
// build), so they're kept as separate generators rather than one
// "clever" generic parser. Also sibling of the other per-board Classic
// generators (boards/css318g, boards/css328p, boards/css354) - each board
// family uses a genuinely different closure-compiler build with its own
// shifted identifiers, so each gets its own dedicated generator file
// rather than sharing one parameterized script.
//
// How it works: engine.js is executed in a Node `vm` sandbox (minimal
// `window`/`document` stubs), the board-name variable `n` is pre-set to
// force the desired board variant (this engine.js is shared by two boards,
// gated at runtime by a `Z(x)` helper returning `x` only when the detected
// board is exactly "CSS106P"), then its own page-registration entrypoint
// (`Gb()`) is invoked so it builds its normal in-memory page registry (`k`)
// for real. We then introspect that live registry - comparing each field's
// `.t` type-function identity against the engine's own G/H/I/J/K/L/M/N/Aa/
// xa/ya functions - to classify every field's wire kind.
//
// Usage: node boards/css106p/engine-to-openapi.js <engine.js> <out.json> [board]
//   board defaults to "CSS106-1G-4P-1S" (normalizes internally to "CSS106P",
//   the PoE-equipped variant); pass "RB260GS" for the non-PoE variant.

"use strict";
const vm = require("vm");
const fs = require("fs");
const { writeWireKindsGo } = require("../build/wire-kinds-go.js");

const [, , enginePath, outPath, boardArg, wireKindsGoOut] = process.argv;
if (!enginePath || !outPath) {
  console.error("usage: engine-to-openapi.js <engine.js> <out.json> [board] [wire-kinds.gen.go]");
  process.exit(2);
}
const board = boardArg || "CSS106-1G-4P-1S";

const src = fs.readFileSync(enginePath, "utf8");

// ---------------------------------------------------------------------------
// Step 1: execute engine.js in a sandbox, force the board variant, run the
// real registration entrypoint, and pull out its live page registry plus
// the identities of its type-constructor functions and dynamic port-name
// objects (ha/fa), needed for classification below.
// ---------------------------------------------------------------------------

const sandbox = {
  window: {},
  // getElementById("tabs") must be falsy so Gb()'s trailing tab-link-build
  // loop (`if(a){...Fb(k[b])...}`) is skipped (Fb() would call
  // document.createElement, which we don't stub); every other id gets a
  // throwaway mutable object so top-level `A("logout").onclick = ...` etc.
  // don't throw.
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

const driver = `
${src}
n = ${JSON.stringify(board)};
Gb();
globalThis.__PAGES__ = k;
globalThis.__TYPES__ = { G, H, I, J, K, L, M, N, Aa, xa, ya };
globalThis.__DYNAMIC_OBJS__ = { ha, fa };
globalThis.__BOARD__ = n;
`;
vm.runInContext(driver, sandbox, { filename: "engine.js" });

const PAGES = sandbox.__PAGES__;
const TYPES = sandbox.__TYPES__;
const DYN = sandbox.__DYNAMIC_OBJS__;

console.error(`Detected board after normalization: ${sandbox.__BOARD__}`);

// ---------------------------------------------------------------------------
// Step 2: merge all tab entries that share the same wire `url` into one
// endpoint descriptor (e.g. !stats.b backs both Statistics and Errors tabs;
// fwd.b backs both Forwarding and VLAN tabs).
// ---------------------------------------------------------------------------

const endpoints = new Map();

for (const tabId in PAGES) {
  const tab = PAGES[tabId];
  for (const c of tab.da) {
    if (typeof c.url !== "string") continue; // action-only entry (no wire data)
    const shape = c.list ? "list" : c.wa ? "object" : "array";

    let ep = endpoints.get(c.url);
    if (!ep) {
      ep = {
        shape,
        refreshMs: c.refresh ?? null,
        readOnly: !!c.h,
        arrayLength: shape === "array" ? c.j || 6 : null,
        listMax: c.W ?? null,
        tabs: [],
        fields: new Map(),
      };
      endpoints.set(c.url, ep);
    }
    ep.readOnly = ep.readOnly && !!c.h;
    ep.tabs.push(tab.title);

    if (Array.isArray(c.B)) {
      flattenFields(c.B, null, null, ep.fields);
    }
  }
}

// ---------------------------------------------------------------------------
// Flatten group/composite (Aa/N) wrappers down to real wire-keyed leaf
// fields (the wire JSON has no nesting for these).
// ---------------------------------------------------------------------------

function flattenFields(list, outerLabel, groupLabel, out) {
  let currentGroup = groupLabel;
  for (const d of list) {
    if (typeof d.t === "string") {
      // UI-only marker: "group", "buttons", "hr", "span", "static", ...
      if (d.t === "group") currentGroup = d.n || d.c || currentGroup;
      continue;
    }
    if (d.t === TYPES.Aa) {
      flattenFields(d.i, d.n || outerLabel, currentGroup, out);
      continue;
    }
    if (d.t === TYPES.N) {
      flattenFields(d.a, d.n || outerLabel, currentGroup, out);
      continue;
    }
    if (!d.id) continue; // shouldn't happen for leaf fields
    // Priority: own label > inherited group/composite label > the checkbox
    // trailing-label text `.o` (e.g. ACL's "Mirror" field has no `.n` at
    // all, relying on `.o` being rendered right after the checkbox).
    const label = d.n || outerLabel || d.o || d.id;
    const leaf = { ...d, label, group: currentGroup };
    if (!out.has(d.id)) out.set(d.id, leaf);
  }
}

// ---------------------------------------------------------------------------
// Step 3: classify each leaf field's wire "kind" from its `.t` identity and
// flags, matching the semantics of engine.js's own G.v/H.v/etc (decode) /
// .s (encode) methods.
// ---------------------------------------------------------------------------

function classify(f) {
  const t = f.t;
  if (t === TYPES.H || t === TYPES.xa) {
    return f.j > 1 ? { kind: "boolBitmask", bitWidth: f.j } : { kind: "bool" };
  }
  if (t === TYPES.I) {
    const isPortRef = Object.values(DYN).some((o) => o === f.C);
    return isPortRef
      ? { kind: "portRef", writable: true }
      : { kind: "enum", options: f.C, writable: true };
  }
  if (t === TYPES.J) {
    return {
      kind: f.H ? "uint64Low" : "int",
      scale: f.scale,
      unit: f.o,
      max: f.max,
      min: f.min,
      hex: f.N === 16,
      siSuffix: !!f.i,
      pairAlias: f.H,
    };
  }
  if (t === TYPES.ya) {
    return { kind: "signedInt", scale: f.scale, unit: f.o, bitWidth: f.ea || 16 };
  }
  if (t === TYPES.K) return { kind: "mac" };
  if (t === TYPES.L) return { kind: "ip" };
  if (t === TYPES.M) return { kind: "string", maxBytes: f.ba };
  // Default type is G (generic readonly display) - zb() fills this in when
  // `.t` is omitted in the source. Dynamic port-name containers (ha/fa) are
  // plain objects here (not arrays), so this identity check must run before
  // any Array.isArray gating below.
  if (Object.values(DYN).some((o) => o === f.A)) {
    return { kind: "portRef" };
  }
  if (f.S && f.aa && Array.isArray(f.A) && f.A.length === 4) {
    return { kind: "packedEnum2", options: f.A, pairAlias: f.aa };
  }
  if (f.S && Array.isArray(f.A)) {
    return { kind: "packedBool", options: f.A };
  }
  if (Array.isArray(f.A)) {
    return { kind: "enumReadonly", options: f.A };
  }
  return { kind: "raw", scale: f.scale, unit: f.o, siSuffix: !!f.i };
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
// collides with a sibling on the same endpoint.
const NAME_OVERRIDES = {
  "link.b": {
    spd: "Speed", spdc: "SpeedControl",
    dpx: "Duplex", dpxc: "DuplexControl",
  },
  "rstp.b": {
    p2p: "Type", edge: "Type",
    lrn: "State", fwd: "State",
  },
  "sys.b": {
    rpr: "RootBridgeCost", rmac: "RootBridgeMac",
    alla: "AllowFromAddress", allm: "AllowFromPrefixLen",
  },
  "!stats.b": {
    r64: "RxFrames64", r65: "RxFrames65To127", r128: "RxFrames128To255",
    r256: "RxFrames256To511", r512: "RxFrames512To1023", r1k: "RxFrames1024To1518",
    rmax: "RxFrames1519Plus",
    t64: "TxFrames64", t65: "TxFrames65To127", t128: "TxFrames128To255",
    t256: "TxFrames256To511", t512: "TxFrames512To1023", t1k: "TxFrames1024To1518",
    tmax: "TxFrames1519Plus",
  },
  "acl.b": {
    smac: "MacSrcAddress", smsk: "MacSrcMask",
    dmac: "MacDstAddress", dmsk: "MacDstMask",
    sip: "IpSrcAddress", sipm: "IpSrcPrefixLen",
    dip: "IpDstAddress", dipm: "IpDstPrefixLen",
    sptl: "IpSrcPortLow", spth: "IpSrcPortHigh",
    dptl: "IpDstPortLow", dpth: "IpDstPortHigh",
    vidl: "VlanIdLow", vidh: "VlanIdHigh",
    prio: "Priority", spri: "ActionPriority",
    snde: "RedirectEnabled", snd: "RedirectTo", mirr: "Mirror",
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
    if (ep.shape === "array" && !scalarKinds.has(kind.kind)) {
      schema = {
        type: "array",
        items: schema,
        minItems: ep.arrayLength,
        maxItems: ep.arrayLength,
        description: schema.description,
      };
      delete schema.items.description;
    }
    schema.description = [f.label, f.group ? `(group: ${f.group})` : null, schema.description]
      .filter(Boolean)
      .join(". ");
    schema["x-go-name"] = goName(endpoint, id, f.label, f.group, usedNames);
    if (f.h || kind.writable === false) schema.readOnly = true;
    if (f.l !== undefined) schema.description += ` Sentinel/default value: ${JSON.stringify(f.l)}.`;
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
      `Field map for the SwOS classic protocol (mnemonic wire keys), parsed directly from the device's own engine.js at codegen time (see boards/css106p/engine-to-openapi.js) - no hand-authored intermediate schema. Property names are the device's own wire keys; each carries an \`x-go-name\` extension with a human-readable Go identifier so the generated client is readable. Board variant: ${sandbox.__BOARD__}. Writable endpoints also expose a POST operation (\`put<Name>\`) for updating configuration; the device's proprietary non-JSON wire encoding is handled transparently by swoswire.Transport.`,
  },
  servers: [{ url: "http://{host}", variables: { host: { default: "192.168.88.1" } } }],
  paths,
  components: { schemas },
};

fs.writeFileSync(outPath, JSON.stringify(doc, null, 2) + "\n");
console.log(`Wrote ${outPath} (${Object.keys(paths).length} endpoints, ${Object.keys(schemas).length} schemas)`);

if (wireKindsGoOut) writeWireKindsGo(wireKindsGoOut, "css106p", "Css106pWireKinds", wireKinds);
