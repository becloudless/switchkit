package swoswire

import (
	"sort"
	"strconv"
	"strings"
)

// ToWire serializes a parsed JSON value (map[string]interface{},
// []interface{}, string, float64, bool, nil - as produced by
// encoding/json.Unmarshal) into MikroTik SwOS's proprietary write wire
// format, mirroring the device's own engine.js Ha() encoder: object keys
// are bare identifiers (no quotes), strings are single-quoted verbatim (no
// escaping - matches the device's own, equally naive, encoder), and
// numbers are written as even-length-padded hex literals (0x...).
//
//	{"i01":4195,"i03":"f41e57c4b386"}  ->  {i01:0x1063,i03:'f41e57c4b386'}
func ToWire(v interface{}) []byte {
	var b strings.Builder
	writeWireValue(&b, v)
	return []byte(b.String())
}

func writeWireValue(b *strings.Builder, v interface{}) {
	switch t := v.(type) {
	case map[string]interface{}:
		b.WriteByte('{')
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(k)
			b.WriteByte(':')
			writeWireValue(b, t[k])
		}
		b.WriteByte('}')

	case []interface{}:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			writeWireValue(b, e)
		}
		b.WriteByte(']')

	case string:
		b.WriteByte('\'')
		b.WriteString(t)
		b.WriteByte('\'')

	case float64:
		b.WriteString(formatWireHexNumber(int64(t)))

	case bool:
		if t {
			b.WriteString("0x01")
		} else {
			b.WriteString("0x00")
		}

	case nil:
		b.WriteString("null")

	default:
		b.WriteString("null")
	}
}

// formatWireHexNumber renders an integer as an even-length-padded hex
// literal with a "0x" prefix, matching engine.js's Ha() number encoding.
func formatWireHexNumber(n int64) string {
	hex := strconv.FormatInt(n, 16)
	if len(hex)%2 == 1 {
		hex = "0" + hex
	}
	return "0x" + hex
}
