package swoswire

import (
	"encoding/hex"
	"fmt"
	"strings"
)

// decodeBody walks a parsed JSON value (produced by ToJSON's generic
// syntactic conversion) and rewrites any field whose id is present in
// kinds according to its semantic wire kind ("mac", "string", or "ip"),
// so that the value already has a human-usable form once decoded into a
// generated struct field (a formatted MAC address, plain decoded text, or
// a dotted-decimal IPv4 address) instead of requiring the caller to
// hex-decode/format it themselves.
func decodeBody(body interface{}, kinds map[string]string) {
	if len(kinds) == 0 {
		return
	}
	switch v := body.(type) {
	case map[string]interface{}:
		decodeObject(v, kinds)
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				decodeObject(m, kinds)
			}
		}
	}
}

func decodeObject(m map[string]interface{}, kinds map[string]string) {
	for id, kind := range kinds {
		val, ok := m[id]
		if !ok {
			continue
		}
		m[id] = decodeValue(val, kind)
	}
}

func decodeValue(v interface{}, kind string) interface{} {
	switch t := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = decodeValue(e, kind)
		}
		return out
	case string:
		switch kind {
		case "mac":
			return formatMAC(t)
		case "string":
			return decodeAsciiHexString(t)
		default:
			return t
		}
	case float64:
		if kind == "ip" {
			return formatIPv4(uint32(t))
		}
		return t
	default:
		return v
	}
}

// formatMAC converts a 12-hex-digit wire MAC (no separators, e.g.
// "f41e57c4b386") into the conventional "AA:BB:CC:DD:EE:FF" form. Returns
// the input unchanged if it isn't valid 6-byte hex.
func formatMAC(s string) string {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 6 {
		return s
	}
	parts := make([]string, len(raw))
	for i, b := range raw {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// decodeAsciiHexString hex-decodes a SwOS "type I/M" wire string
// (hex-encoded ASCII bytes, NUL-padded) into its plain text form, trimming
// at the first NUL byte. Returns the input unchanged if it isn't valid hex.
func decodeAsciiHexString(s string) string {
	raw, err := hex.DecodeString(s)
	if err != nil {
		return s
	}
	if i := strings.IndexByte(string(raw), 0); i >= 0 {
		raw = raw[:i]
	}
	return string(raw)
}

// formatIPv4 converts a SwOS wire IPv4 value into dotted-decimal form.
// Confirmed via the device's own engine.js (H.B): the FIRST dotted octet
// is the LEAST significant byte of the wire integer, not the most
// significant one (i.e. the wire value is little-endian relative to the
// dotted-decimal octet order, the opposite of standard network byte
// order).
func formatIPv4(v uint32) string {
	return fmt.Sprintf("%d.%d.%d.%d", v&0xff, v>>8&0xff, v>>16&0xff, v>>24&0xff)
}
