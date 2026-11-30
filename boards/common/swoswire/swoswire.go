// Package swoswire converts MikroTik SwOS's non-standard HTTP response
// bodies into valid JSON so the oapi-codegen generated clients (swoslite,
// swosclassic) can parse them with encoding/json.
//
// The device advertises Content-Type: application/x-javascript and returns
// a JS object-literal, not JSON: object keys are bare identifiers (no
// quotes), strings are single-quoted, and integers are frequently written
// as hex literals (0x...). For example:
//
//	{i01:0x00003e63,i03:'f41e57c4b386',i07:'4353533631302d38502d32532b'}
//
// ToJSON rewrites that into:
//
//	{"i01":4195,"i03":"f41e57c4b386","i07":"4353533631302d38502d32532b"}
package swoswire

import (
	"fmt"
	"strconv"
	"strings"
)

// ToJSON converts a MikroTik SwOS JS-object-literal response body into
// standard JSON text.
func ToJSON(body []byte) ([]byte, error) {
	s := string(body)
	n := len(s)
	var out strings.Builder
	out.Grow(n + n/4)

	i := 0
	for i < n {
		c := s[i]
		switch {
		case c == '\'':
			j := i + 1
			var sb strings.Builder
			for j < n && s[j] != '\'' {
				switch s[j] {
				case '\\':
					if j+1 < n {
						sb.WriteByte(s[j])
						sb.WriteByte(s[j+1])
						j += 2
						continue
					}
					sb.WriteByte(s[j])
					j++
				case '"':
					sb.WriteString(`\"`)
					j++
				default:
					sb.WriteByte(s[j])
					j++
				}
			}
			if j >= n {
				return nil, fmt.Errorf("swoswire: unterminated string literal at byte %d", i)
			}
			out.WriteByte('"')
			out.WriteString(sb.String())
			out.WriteByte('"')
			i = j + 1

		case c == '0' && i+1 < n && (s[i+1] == 'x' || s[i+1] == 'X'):
			j := i + 2
			for j < n && isHexDigit(s[j]) {
				j++
			}
			if j == i+2 {
				out.WriteByte(c)
				i++
				continue
			}
			val, err := strconv.ParseUint(s[i+2:j], 16, 64)
			if err != nil {
				return nil, fmt.Errorf("swoswire: invalid hex literal %q: %w", s[i:j], err)
			}
			out.WriteString(strconv.FormatUint(val, 10))
			i = j

		case isIdentStart(c):
			j := i
			for j < n && isIdentPart(s[j]) {
				j++
			}
			word := s[i:j]
			k := j
			for k < n && (s[k] == ' ' || s[k] == '\t' || s[k] == '\n' || s[k] == '\r') {
				k++
			}
			if k < n && s[k] == ':' {
				// bare identifier used as an object key.
				out.WriteByte('"')
				out.WriteString(word)
				out.WriteByte('"')
			} else {
				// literal keyword value (true/false/null) or unsupported bare word.
				out.WriteString(word)
			}
			i = j

		default:
			out.WriteByte(c)
			i++
		}
	}
	return []byte(out.String()), nil
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
