package mikrotik

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/becloudless/switchkit/boards/common/digestauth"
	"github.com/becloudless/switchkit/boards/common/swoswire"
	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// Page reads and writes one SwOS wire page. A page is a pointer to the
// generated page struct (or to the generated slice type for list pages);
// writing sends the whole page back, SwOS has no partial update.
type Page struct {
	Get func(ctx context.Context) (any, error)
	Put func(ctx context.Context, page any) error
}

// Pages are the wire pages of a board. A page the board lacks has nil funcs.
type Pages struct {
	Sys, Link, Fwd, Vlan, Poe, Sfp, Stats Page
}

// Result turns a generated `Get<Page>WithResponse` result into a page.
func Result[T any](status int, body []byte, page *T) (any, error) {
	if err := Check(status, body); err != nil {
		return nil, err
	}
	if page == nil {
		return nil, driver.Device("the switch answered %d without a page: %q", status, trim(body))
	}
	return page, nil
}

// Check turns a status into an error.
func Check(status int, body []byte) error {
	switch {
	case status == http.StatusOK:
		return nil
	case status == http.StatusUnauthorized:
		return driver.Unauthorized("the switch rejected the credentials")
	default:
		return driver.Device("the switch answered %d: %q", status, trim(body))
	}
}

func trim(b []byte) string {
	if len(b) > 200 {
		b = b[:200]
	}
	return string(b)
}

// Code ties a wire code to the common value it means on a board; the tables
// differ per board (code 4 of the speed is 5G on css318g and 200M on css610pi).
type Code[T ~string] struct {
	Wire  int64
	Value T
}

// Spec is everything that differs between two MikroTik boards but is not in
// the generated client.
type Spec struct {
	ID    string // board id: the directory name under boards/
	Model string // shown when the device does not report its model
	// Match tells, from the model the device reports (/sys.b), if it is this board.
	Match func(model string) bool

	Copper  int             // copper ports, numbered first
	SFP     int             // SFP / SFP+ ports, numbered after the copper ones
	SFPKind client.PortKind // kind of the ports after the copper ones
	// PoEPorts is how many of the first ports can deliver PoE.
	PoEPorts int

	// NameMax is the longest port / VLAN name the firmware keeps; 0 when it has
	// no names. The device cuts longer names silently, so they are refused.
	NameMax int
	// UptimeScale is the number of ticks per second of the sys uptime; 0 when
	// the board has none.
	UptimeScale int64

	Speeds    []Code[client.LinkSpeed]
	VlanModes []Code[client.VlanMode]

	// NoVlan, when set, is why the VLAN table is not handled (the generated
	// client does not model it right for this board).
	NoVlan string
}

func (s Spec) ports() int { return s.Copper + s.SFP }

func (s Spec) kind(i int) client.PortKind {
	if i < s.Copper {
		return client.PortKindCopper
	}
	return s.SFPKind
}

func (s Spec) speedFor(code int64) (client.LinkSpeed, bool) {
	for _, c := range s.Speeds {
		if c.Wire == code {
			return c.Value, true
		}
	}
	return "", false
}

func (s Spec) codeForSpeed(v client.LinkSpeed) (int64, bool) {
	for _, c := range s.Speeds {
		if c.Value == v {
			return c.Wire, true
		}
	}
	return 0, false
}

func (s Spec) modeFor(code int64) (client.VlanMode, bool) {
	for _, c := range s.VlanModes {
		if c.Wire == code {
			return c.Value, true
		}
	}
	return "", false
}

func (s Spec) codeForMode(v client.VlanMode) (int64, bool) {
	for _, c := range s.VlanModes {
		if c.Value == v {
			return c.Wire, true
		}
	}
	return 0, false
}

// Driver implements the common API of one MikroTik board.
type Driver struct {
	driver.Unimplemented

	spec  Spec
	pages Pages

	// mu serialises the read-modify-write cycles: SwOS writes a whole page.
	mu sync.Mutex
}

var _ driver.Driver = (*Driver)(nil)

// New returns the driver of a board with the given pages.
func New(spec Spec, pages Pages) *Driver {
	return &Driver{spec: spec, pages: pages}
}

// Register adds the board to the driver registry. connect builds the pages of
// the board at baseURL on top of the given authenticated transport (it is the
// generated Connect of the board package).
func Register(spec Spec, connect func(baseURL string, base http.RoundTripper) (Pages, error)) {
	auth := func(cfg driver.Config) http.RoundTripper {
		var base http.RoundTripper
		if cfg.HTTPClient != nil {
			base = cfg.HTTPClient.Transport
		}
		return &digestauth.Transport{Username: cfg.Username, Password: cfg.Password, Base: base}
	}
	driver.Register(driver.Board{
		ID: spec.ID,
		Detect: func(ctx context.Context, cfg driver.Config) (bool, error) {
			model, err := identify(ctx, cfg.Address, auth(cfg))
			if err != nil {
				return false, err
			}
			return spec.Match(model), nil
		},
		Open: func(_ context.Context, cfg driver.Config) (driver.Driver, error) {
			pages, err := connect(cfg.Address, auth(cfg))
			if err != nil {
				return nil, err
			}
			return New(spec, pages), nil
		},
	})
}

// identify asks /sys.b, the one page every board and both dialects share, for
// the model: key "brd" on the classic boards, "i07" on the lite ones.
func identify(ctx context.Context, baseURL string, base http.RoundTripper) (string, error) {
	hc := &http.Client{Transport: &swoswire.Transport{Base: base}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(baseURL, "/")+"/sys.b", nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /sys.b: status %d", resp.StatusCode)
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return "", fmt.Errorf("GET /sys.b: %w", err)
	}
	for _, key := range []string{"brd", "i07"} {
		if v, ok := raw[key]; ok {
			return decodeHex(v)
		}
	}
	return "", fmt.Errorf("GET /sys.b: no model field, not a SwOS switch")
}

func decodeHex(v json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", err
	}
	raw, err := hex.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("model %q is not hex: %w", s, err)
	}
	if i := bytes.IndexByte(raw, 0); i >= 0 {
		raw = raw[:i]
	}
	return string(raw), nil
}

func (d *Driver) read(ctx context.Context, p Page, what string) (any, error) {
	if p.Get == nil {
		return nil, driver.Unsupported(what)
	}
	return p.Get(ctx)
}

func (d *Driver) write(ctx context.Context, p Page, page any, what string) error {
	if p.Put == nil {
		return driver.Unsupported("writing " + what)
	}
	return p.Put(ctx, page)
}

// port checks a 1-based port number.
func (d *Driver) port(n int) (int, error) {
	if n < 1 || n > d.spec.ports() {
		return 0, driver.NotFound("port %d does not exist (1 to %d)", n, d.spec.ports())
	}
	return n - 1, nil
}
