// Driver of the SKS3200-8E2X for the common API: registration, the web session
// and what is not about ports or VLANs.

package sks32008e2x

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// ID is the board id.
const ID = "sks3200-8e2x"

const (
	copperPorts = 8
	sfpPorts    = 2
	portCount   = copperPorts + sfpPorts
)

func init() {
	driver.Register(driver.Board{
		ID: ID,
		Detect: func(ctx context.Context, cfg driver.Config) (bool, error) {
			d, err := open(ctx, cfg)
			if err != nil {
				return false, err
			}
			st, err := d.status(ctx)
			if err != nil {
				return false, err
			}
			return st.Des != nil && strings.Contains(*st.Des, "SKS3200"), nil
		},
		Open: func(ctx context.Context, cfg driver.Config) (driver.Driver, error) { return open(ctx, cfg) },
	})
}

// Driver implements the common API of the SKS3200-8E2X.
type Driver struct {
	driver.Unimplemented

	c *ClientWithResponses
	// sess is the web session, nil when the driver was built with New.
	sess *session
	// mu serialises the read-modify-write cycles of a port.
	mu sync.Mutex
}

var _ driver.Driver = (*Driver)(nil)

// New returns the driver of the switch behind c.
func New(c *ClientWithResponses) *Driver { return &Driver{c: c} }

func open(_ context.Context, cfg driver.Config) (*Driver, error) {
	var base http.RoundTripper
	if cfg.HTTPClient != nil {
		base = cfg.HTTPClient.Transport
	}
	if base == nil {
		// The web server of the switch drops connections when it gets several
		// at once or keeps one open: one fresh connection per request.
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.DisableKeepAlives = true
		t.MaxConnsPerHost = 1
		base = t
	}
	addr := strings.TrimSuffix(cfg.Address, "/")
	s := &session{base: base, baseURL: addr, user: md5hex(cfg.Username), pass: md5hex(cfg.Password), gate: make(chan struct{}, 1)}
	c, err := NewClientWithResponses(addr, WithHTTPClient(&http.Client{Transport: s}))
	if err != nil {
		return nil, err
	}
	d := New(c)
	d.sess = s
	return d, nil
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// session logs in lazily with the MD5 credentials the web UI sends and puts the
// session cookie on every request. The switch answers 200 with a `redirect` to
// the login page when the session is gone; the request is then retried once
// after a new login.
type session struct {
	base       http.RoundTripper
	baseURL    string
	user, pass string
	mu         sync.Mutex
	cookie     string
	host       string // replaces the host of every request after the switch changed address
	// gate lets one request at a time reach the switch, whatever the
	// concurrency of the caller; nil means no limit.
	gate chan struct{}
}

// requestTimeout bounds a request to the switch once it is its turn, so a
// dropped connection fails instead of hanging the caller.
const requestTimeout = 30 * time.Second

// releaseOnClose frees the gate once the caller has read the answer.
type releaseOnClose struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (r *releaseOnClose) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.release)
	return err
}

func (s *session) transport() http.RoundTripper {
	if s.base != nil {
		return s.base
	}
	return http.DefaultTransport
}

func (s *session) login(req *http.Request, stale string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cookie != "" && s.cookie != stale {
		return s.cookie, nil // someone else logged in meanwhile
	}
	q := url.Values{"loginusr": {s.user}, "loginpwd": {s.pass}}
	lr, err := http.NewRequestWithContext(req.Context(), http.MethodGet, s.baseURL+"/authorize?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	if s.host != "" {
		lr.URL.Host, lr.Host = s.host, s.host
	}
	resp, err := s.transport().RoundTrip(lr)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	for _, c := range resp.Cookies() {
		if c.Name == "session" && c.Value != "" {
			s.cookie = c.Name + "=" + c.Value
			return s.cookie, nil
		}
	}
	return "", driver.Unauthorized("the switch did not open a session: wrong user name or password")
}

func (s *session) RoundTrip(req *http.Request) (*http.Response, error) {
	if s.gate == nil {
		return s.roundTrip(req)
	}
	select {
	case s.gate <- struct{}{}:
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	// The clock starts once the request owns the switch, so a long queue does
	// not count; it covers the login, the retry and the reading of the answer.
	ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
	release := func() { cancel(); <-s.gate }
	resp, err := s.roundTrip(req.WithContext(ctx))
	if err != nil {
		release()
		return nil, err
	}
	resp.Body = &releaseOnClose{ReadCloser: resp.Body, release: release}
	return resp, nil
}

func (s *session) roundTrip(req *http.Request) (*http.Response, error) {
	s.mu.Lock()
	cookie := s.cookie
	s.mu.Unlock()

	var err error
	if cookie == "" {
		if cookie, err = s.login(req, ""); err != nil {
			return nil, err
		}
	}
	resp, err := s.send(req, cookie)
	if err != nil || !isLoginRedirect(resp) {
		return resp, err
	}

	// The session is gone: log in again and retry once.
	if req.Body != nil && req.GetBody == nil {
		return resp, nil
	}
	resp.Body.Close()
	if cookie, err = s.login(req, cookie); err != nil {
		return nil, err
	}
	retry := req.Clone(req.Context())
	if req.GetBody != nil {
		if retry.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	return s.send(retry, cookie)
}

func (s *session) send(req *http.Request, cookie string) (*http.Response, error) {
	r := req.Clone(req.Context())
	s.mu.Lock()
	host := s.host
	s.mu.Unlock()
	if host != "" {
		r.URL.Host, r.Host = host, host
	}
	r.Header.Set("Cookie", cookie)
	return s.transport().RoundTrip(r)
}

// isLoginRedirect tells the answer of a switch that lost the session; it keeps
// the body readable.
func isLoginRedirect(resp *http.Response) bool {
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "json") {
		return false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(b))
	return err == nil && isRedirectBody(b)
}

func isRedirectBody(b []byte) bool {
	var v struct {
		Redirect string `json:"redirect"`
	}
	return json.Unmarshal(b, &v) == nil && strings.Contains(v.Redirect, "login.html")
}

// read decodes the body of an answer, or says why it cannot.
func read[T any](what string, status int, body []byte, into *T) error {
	if isRedirectBody(body) {
		return driver.Unauthorized("the switch rejected the session")
	}
	if status != http.StatusOK {
		return driver.Device("%s: the switch answered %d: %q", what, status, trim(body))
	}
	if err := json.Unmarshal(body, into); err != nil {
		return driver.Device("%s: unreadable answer: %v", what, err)
	}
	return nil
}

// written checks the answer of a write: 200 with an empty body is success.
func written(what string, status int, body []byte) error {
	if isRedirectBody(body) {
		return driver.Unauthorized("the switch rejected the session")
	}
	if status == http.StatusBadRequest {
		return driver.UnsupportedValue("", "%s: the switch rejected the change", what)
	}
	if status != http.StatusOK || len(bytes.TrimSpace(body)) != 0 {
		return driver.Device("%s: the switch answered %d: %q", what, status, trim(body))
	}
	return nil
}

func trim(b []byte) string {
	if len(b) > 200 {
		b = b[:200]
	}
	return string(b)
}

func (d *Driver) status(ctx context.Context) (Status, error) {
	var st Status
	r, err := d.c.GetStatusWithResponse(ctx)
	if err != nil {
		return st, err
	}
	return st, read("read the status", r.StatusCode(), r.Body, &st)
}

// GetCapabilities lists what this board has.
func (d *Driver) GetCapabilities(context.Context, client.GetCapabilitiesRequestObject) (client.GetCapabilitiesResponseObject, error) {
	tagging := client.PerVlan
	caps := client.Capabilities{
		Board:       ID,
		PortCount:   portCount,
		Persistence: client.ExplicitSave,
		Features:    []client.Feature{client.FeatureHealth, client.FeaturePortStats, client.FeaturePortVlans, client.FeatureLags, client.FeatureCredentials, client.FeatureConfigSave},
	}
	caps.Limits.VlanTagging = &tagging
	maxLags := maxLags
	caps.Limits.MaxLags = &maxLags
	return client.GetCapabilities200JSONResponse(caps), nil
}

// GetDevice reads the identity of the switch.
func (d *Driver) GetDevice(ctx context.Context, _ client.GetDeviceRequestObject) (client.GetDeviceResponseObject, error) {
	st, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	dev := client.Device{Board: ID, Vendor: "SKS", Model: "SKS3200-8E2X", FirmwareVersion: st.FwVer, HardwareVersion: st.HwVer, MacAddress: st.SysMacaddr}
	if st.Des != nil && *st.Des != "" {
		dev.Model = *st.Des
	}
	return client.GetDevice200JSONResponse(dev), nil
}

// GetHealth reads the temperature of the status page, the only sensor of the switch.
func (d *Driver) GetHealth(ctx context.Context, _ client.GetHealthRequestObject) (client.GetHealthResponseObject, error) {
	st, err := d.status(ctx)
	if err != nil {
		return nil, err
	}
	var h client.Health
	if st.Temperature != nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(*st.Temperature), 32); err == nil {
			t := float32(v)
			h.TemperatureC = &t
		}
	}
	return client.GetHealth200JSONResponse(h), nil
}

// SaveConfig writes the running configuration to flash.
func (d *Driver) SaveConfig(ctx context.Context, _ client.SaveConfigRequestObject) (client.SaveConfigResponseObject, error) {
	r, err := d.c.SaveConfigWithBodyWithResponse(ctx, "application/json", strings.NewReader("{}"))
	if err != nil {
		return nil, err
	}
	if err := written("save the configuration", r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	return client.SaveConfig204Response{}, nil
}
