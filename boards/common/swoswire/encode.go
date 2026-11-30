package swoswire

import (
	"encoding/hex"
	"strconv"
	"strings"
)

// encodeBody is the inverse of decodeBody: it walks a parsed JSON value
// (as produced by encoding/json.Unmarshal from a generated client's
// request body) and rewrites any field whose id is present in kinds from
// its human-usable form (formatted MAC address, plain text, dotted-decimal
// IPv4 address) back into the device's wire representation, so callers can
// set generated struct fields to natural Go values without hand-encoding
// them before a write.
func encodeBody(body interface{}, kinds map[string]string) {
	if len(kinds) == 0 {
		return
	}
	switch v := body.(type) {
	case map[string]interface{}:
		encodeObject(v, kinds)
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				encodeObject(m, kinds)
			}
		}
	}
}

func encodeObject(m map[string]interface{}, kinds map[string]string) {
	for id, kind := range kinds {
		val, ok := m[id]
		if !ok {
			continue
		}
		m[id] = encodeValue(val, kind)
	}
}

func encodeValue(v interface{}, kind string) interface{} {
	switch t := v.(type) {
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = encodeValue(e, kind)
		}
		return out
	case string:
		switch kind {
		case "mac":
			return parseMAC(t)
		case "string":
			return encodeAsciiHexString(t)
		case "ip":
			if ip, ok := parseIPv4(t); ok {
				return float64(ip)
			}
			return t
		default:
			return t
		}
	default:
		return v
	}
}

// parseMAC converts a conventional "AA:BB:CC:DD:EE:FF" (or "AA-BB-...")
// MAC address string into the device's wire form: 12 lowercase hex digits,
// no separators. Returns the input unchanged if it isn't a valid MAC.
func parseMAC(s string) string {
	cleaned := strings.NewReplacer(":", "", "-", "").Replace(s)
	if _, err := hex.DecodeString(cleaned); err != nil || len(cleaned) != 12 {
		return s
	}
	return strings.ToLower(cleaned)
}

// encodeAsciiHexString hex-encodes plain text into a SwOS "type I/M" wire
// string (hex-encoded ASCII bytes).
func encodeAsciiHexString(s string) string {
	return hex.EncodeToString([]byte(s))
}

// parseIPv4 converts a dotted-decimal IPv4 string into the device's wire
// form. Confirmed via the device's own engine.js (H.A): the FIRST dotted
// octet becomes the LEAST significant byte of the wire integer, not the
// most significant one (i.e. the wire value is little-endian relative to
// the dotted-decimal octet order, the opposite of standard network byte
// order).
func parseIPv4(s string) (uint32, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return 0, false
	}
	var v uint32
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return 0, false
		}
		v |= uint32(n) << (8 * i)
	}
	return v, true
}
