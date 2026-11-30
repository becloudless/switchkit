// Package digestauth implements a minimal HTTP Digest Authentication
// (RFC 7616 / RFC 2617) client transport, for devices like MikroTik SwOS
// that require Digest rather than Basic auth. Wrap it around the default
// transport and pass the result to swoslite.WithHTTPClient /
// swosclassic.WithHTTPClient so every generated client request is
// authenticated automatically.
package digestauth

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Transport is an http.RoundTripper that performs HTTP Digest
// Authentication. On receiving a 401 challenge it computes the digest
// response and retries the request once with the Authorization header set.
type Transport struct {
	Username string
	Password string

	// Base is the underlying RoundTripper used to perform requests.
	// Defaults to http.DefaultTransport if nil.
	Base http.RoundTripper

	mu    sync.Mutex
	nonce string
	nc    uint32
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone the request body (if any) so it can be resent after a 401.
	bodyBytes, err := drainBody(req)
	if err != nil {
		return nil, err
	}

	firstReq := cloneRequest(req, bodyBytes)
	resp, err := t.base().RoundTrip(firstReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	if !strings.HasPrefix(strings.ToLower(challenge), "digest ") {
		return resp, nil // not digest, nothing we can do
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	params := parseChallenge(challenge)
	authHeader, err := t.buildAuthorization(req, params)
	if err != nil {
		return nil, err
	}

	retryReq := cloneRequest(req, bodyBytes)
	retryReq.Header.Set("Authorization", authHeader)
	return t.base().RoundTrip(retryReq)
}

func drainBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	b, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	return b, nil
}

func cloneRequest(req *http.Request, body []byte) *http.Request {
	clone := req.Clone(req.Context())
	if body != nil {
		clone.Body = io.NopCloser(strings.NewReader(string(body)))
	}
	return clone
}

func parseChallenge(challenge string) map[string]string {
	challenge = challenge[len("Digest "):]
	params := map[string]string{}
	for _, part := range splitDigestParams(challenge) {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		key := strings.TrimSpace(kv[0])
		val := strings.Trim(strings.TrimSpace(kv[1]), `"`)
		params[key] = val
	}
	return params
}

// splitDigestParams splits a comma-separated list of key=value pairs,
// respecting commas inside double-quoted values (e.g. qop="auth,auth-int").
func splitDigestParams(s string) []string {
	var parts []string
	var cur strings.Builder
	inQuotes := false
	for _, r := range s {
		switch r {
		case '"':
			inQuotes = !inQuotes
			cur.WriteRune(r)
		case ',':
			if inQuotes {
				cur.WriteRune(r)
			} else {
				parts = append(parts, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func (t *Transport) buildAuthorization(req *http.Request, params map[string]string) (string, error) {
	realm := params["realm"]
	nonce := params["nonce"]
	opaque := params["opaque"]
	qop := selectQop(params["qop"])
	algorithm := params["algorithm"]
	if algorithm == "" {
		algorithm = "MD5"
	}

	newHash, err := hashFuncFor(algorithm)
	if err != nil {
		return "", err
	}

	uri := req.URL.RequestURI()
	ha1 := hexHash(newHash, fmt.Sprintf("%s:%s:%s", t.Username, realm, t.Password))
	ha2 := hexHash(newHash, fmt.Sprintf("%s:%s", req.Method, uri))

	cnonce, err := generateCnonce()
	if err != nil {
		return "", err
	}

	t.mu.Lock()
	if t.nonce != nonce {
		t.nonce = nonce
		t.nc = 0
	}
	t.nc++
	nc := t.nc
	t.mu.Unlock()
	ncStr := fmt.Sprintf("%08x", nc)

	var response string
	if qop != "" {
		response = hexHash(newHash, fmt.Sprintf("%s:%s:%s:%s:%s:%s", ha1, nonce, ncStr, cnonce, qop, ha2))
	} else {
		response = hexHash(newHash, fmt.Sprintf("%s:%s:%s", ha1, nonce, ha2))
	}

	var b strings.Builder
	fmt.Fprintf(&b, `Digest username="%s", realm="%s", nonce="%s", uri="%s", response="%s"`,
		t.Username, realm, nonce, uri, response)
	if algorithm != "" {
		fmt.Fprintf(&b, `, algorithm=%s`, algorithm)
	}
	if qop != "" {
		fmt.Fprintf(&b, `, qop=%s, nc=%s, cnonce="%s"`, qop, ncStr, cnonce)
	}
	if opaque != "" {
		fmt.Fprintf(&b, `, opaque="%s"`, opaque)
	}
	return b.String(), nil
}

func selectQop(raw string) string {
	for _, q := range strings.Split(raw, ",") {
		if strings.TrimSpace(q) == "auth" {
			return "auth"
		}
	}
	return ""
}

func hashFuncFor(algorithm string) (func() hash.Hash, error) {
	switch strings.ToUpper(strings.TrimSuffix(algorithm, "-sess")) {
	case "", "MD5":
		return md5.New, nil
	case "SHA-256":
		return sha256.New, nil
	default:
		return nil, fmt.Errorf("digestauth: unsupported algorithm %q", algorithm)
	}
}

func hexHash(newHash func() hash.Hash, s string) string {
	h := newHash()
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))
}

func generateCnonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
