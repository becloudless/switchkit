package swoswire

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Transport is an http.RoundTripper that rewrites MikroTik SwOS's
// JS-object-literal response bodies into standard JSON (see ToJSON) and
// corrects the Content-Type header accordingly, so that generated
// oapi-codegen clients (which gate JSON decoding on a "json" Content-Type)
// can decode the response.
type Transport struct {
	// Base is the underlying RoundTripper used to perform requests.
	// Defaults to http.DefaultTransport if nil.
	Base http.RoundTripper

	// Kinds optionally maps request paths (e.g. "/sys.b") to a set of
	// field-id -> wire-kind ("mac", "string", "ip") pairs - see each
	// board's <board>.<Board>WireKinds (e.g. css610pi.Css610piWireKinds) -
	// used to further decode MAC addresses, hex-encoded ASCII strings,
	// and packed IPv4 addresses into human-usable values before the
	// generated client unmarshals the response.
	Kinds map[string]map[string]string
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil && strings.Contains(req.Header.Get("Content-Type"), "json") {
		if err := t.rewriteRequestBody(req); err != nil {
			return nil, err
		}
	}

	resp, err := t.base().RoundTrip(req)
	if err != nil {
		return nil, err
	}

	if !strings.Contains(resp.Header.Get("Content-Type"), "javascript") {
		return resp, nil
	}

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}

	converted, err := ToJSON(body)
	if err != nil {
		resp.Body = io.NopCloser(bytes.NewReader(body))
		return resp, fmt.Errorf("swoswire: converting response body to JSON: %w", err)
	}

	if kinds := t.Kinds[req.URL.Path]; len(kinds) > 0 {
		var parsed interface{}
		if err := json.Unmarshal(converted, &parsed); err != nil {
			return nil, fmt.Errorf("swoswire: decoding intermediate JSON: %w", err)
		}
		decodeBody(parsed, kinds)
		reencoded, err := json.Marshal(parsed)
		if err != nil {
			return nil, fmt.Errorf("swoswire: re-encoding decoded JSON: %w", err)
		}
		converted = reencoded
	}

	resp.Body = io.NopCloser(bytes.NewReader(converted))
	resp.ContentLength = int64(len(converted))
	resp.Header.Set("Content-Type", "application/json")
	resp.Header.Set("Content-Length", strconv.Itoa(len(converted)))
	return resp, nil
}

// rewriteRequestBody converts a generated client's JSON write request body
// into the device's proprietary wire encoding (see ToWire), re-encoding any
// semantic fields (MAC/string/IP) from their human-usable form back into
// the device's raw wire representation first, and corrects the
// Content-Type header to text/plain (what the device's own UI sends).
func (t *Transport) rewriteRequestBody(req *http.Request) error {
	body, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return err
	}

	var parsed interface{}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("swoswire: decoding request JSON: %w", err)
	}
	if kinds := t.Kinds[req.URL.Path]; len(kinds) > 0 {
		encodeBody(parsed, kinds)
	}
	wire := ToWire(parsed)

	req.Body = io.NopCloser(bytes.NewReader(wire))
	req.ContentLength = int64(len(wire))
	req.Header.Set("Content-Type", "text/plain")
	return nil
}
