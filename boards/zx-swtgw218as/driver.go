// Driver of the ZX-SWTGW218AS (HRUI firmware) for the common API.
//
// The firmware has no JSON API: reads scrape the HTML pages, writes post the
// forms of the web UI. Both are described by the OpenAPI spec of the board and
// go through its generated client; this file holds the session, the HTML
// helpers and what is not about ports or VLANs.

package zxswtgw218as

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"

	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// ID is the board id.
const ID = "zx-swtgw218as"

const (
	copperPorts = 8
	sfpPorts    = 1
	portCount   = copperPorts + sfpPorts
)

func init() {
	driver.Register(driver.Board{
		ID: ID,
		Detect: func(ctx context.Context, cfg driver.Config) (bool, error) {
			d, err := open(cfg)
			if err != nil {
				return false, err
			}
			info, err := d.info(ctx)
			if err != nil {
				return false, err
			}
			return strings.Contains(info["Device Type"], "ZX-SWTGW218AS"), nil
		},
		Open: func(_ context.Context, cfg driver.Config) (driver.Driver, error) { return open(cfg) },
	})
}

// Driver implements the common API of the ZX-SWTGW218AS.
type Driver struct {
	driver.Unimplemented

	c *ClientWithResponses
	// mu serialises the read-modify-write cycles of a port.
	mu sync.Mutex
}

var _ driver.Driver = (*Driver)(nil)

// New returns the driver of the switch behind c.
func New(c *ClientWithResponses) *Driver { return &Driver{c: c} }

func open(cfg driver.Config) (*Driver, error) {
	var base http.RoundTripper
	if cfg.HTTPClient != nil {
		base = cfg.HTTPClient.Transport
	}
	sum := md5.Sum([]byte(cfg.Username + cfg.Password))
	hc := &http.Client{Transport: &cookieTransport{base: base, cookie: "admin=" + hex.EncodeToString(sum[:])}}
	c, err := NewClientWithResponses(strings.TrimSuffix(cfg.Address, "/"), WithHTTPClient(hc))
	if err != nil {
		return nil, err
	}
	return New(c), nil
}

// cookieTransport sends the credential cookie: the switch has no session, the
// cookie `admin` is the MD5 of the user name followed by the password.
type cookieTransport struct {
	base   http.RoundTripper
	cookie string
}

func (t *cookieTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	b := t.base
	if b == nil {
		b = http.DefaultTransport
	}
	r := req.Clone(req.Context())
	r.Header.Set("Cookie", t.cookie)
	return b.RoundTrip(r)
}

var loginRedirect = regexp.MustCompile(`location\.replace\(\s*["']/login\.cgi`)

// html checks the answer of a page and parses it. The switch answers 200 with
// a script that goes to the login page when the credentials are wrong.
func html(what string, status int, body []byte) (*goquery.Document, error) {
	if loginRedirect.Match(body) {
		return nil, driver.Unauthorized("the switch rejected the credentials")
	}
	if status != http.StatusOK {
		return nil, driver.Device("%s: the switch answered %d: %q", what, status, trim(body))
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, driver.Device("%s: unreadable page: %v", what, err)
	}
	return doc, nil
}

var alertRe = regexp.MustCompile(`alert\(\s*["']([^"']*)["']`)

// written checks the answer of a form: the page is shown again, and a script
// with an alert says why a value was refused.
func written(what string, status int, body []byte) error {
	if loginRedirect.Match(body) {
		return driver.Unauthorized("the switch rejected the credentials")
	}
	if status != http.StatusOK {
		return driver.Device("%s: the switch answered %d: %q", what, status, trim(body))
	}
	if m := alertRe.FindSubmatch(body); m != nil {
		return driver.UnsupportedValue("", "%s: the switch refused it: %s", what, m[1])
	}
	if bytes.Contains(body, []byte("Error saving configuration")) {
		return driver.Device("%s: the switch could not save", what)
	}
	return nil
}

func trim(b []byte) string {
	if len(b) > 200 {
		b = b[:200]
	}
	return string(b)
}

func form(v url.Values) io.Reader { return strings.NewReader(v.Encode()) }

const formType = "application/x-www-form-urlencoded"

// info reads the system table of info.cgi: label -> value.
func (d *Driver) info(ctx context.Context) (map[string]string, error) {
	r, err := d.c.GetSystemInfoWithResponse(ctx)
	if err != nil {
		return nil, err
	}
	doc, err := html("read the system information", r.StatusCode(), r.Body)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		// The label is a th on the firmware, a td elsewhere: take the first two cells.
		cells := tr.Find("th, td")
		if cells.Length() >= 2 {
			out[strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(cells.Eq(0).Text()), ":"))] = strings.TrimSpace(cells.Eq(1).Text())
		}
	})
	return out, nil
}

// GetCapabilities lists what this board has.
func (d *Driver) GetCapabilities(context.Context, client.GetCapabilitiesRequestObject) (client.GetCapabilitiesResponseObject, error) {
	tagging := client.PerVlan
	caps := client.Capabilities{
		Board:       ID,
		PortCount:   portCount,
		Persistence: client.ExplicitSave,
		Features:    []client.Feature{client.FeaturePortStats, client.FeaturePortVlans, client.FeatureConfigSave},
	}
	caps.Limits.VlanTagging = &tagging
	return client.GetCapabilities200JSONResponse(caps), nil
}

// GetDevice reads the identity of the switch.
func (d *Driver) GetDevice(ctx context.Context, _ client.GetDeviceRequestObject) (client.GetDeviceResponseObject, error) {
	info, err := d.info(ctx)
	if err != nil {
		return nil, err
	}
	dev := client.Device{Board: ID, Vendor: "HRUI", Model: "ZX-SWTGW218AS"}
	if v := info["Device Type"]; v != "" {
		dev.Model = v
	}
	if v := info["MAC Address"]; v != "" {
		dev.MacAddress = &v
	}
	if v := info["Firmware Version"]; v != "" {
		dev.FirmwareVersion = &v
	}
	if v := info["Firmware Date"]; v != "" {
		dev.FirmwareBuild = &v
	}
	if v := info["Hardware Version"]; v != "" {
		dev.HardwareVersion = &v
	}
	return client.GetDevice200JSONResponse(dev), nil
}

// SaveConfig writes the running configuration to flash.
func (d *Driver) SaveConfig(ctx context.Context, _ client.SaveConfigRequestObject) (client.SaveConfigResponseObject, error) {
	r, err := d.c.SaveConfigWithBodyWithResponse(ctx, formType, form(url.Values{"cmd": {"save"}}))
	if err != nil {
		return nil, err
	}
	if err := written("save the configuration", r.StatusCode(), r.Body); err != nil {
		return nil, err
	}
	return client.SaveConfig204Response{}, nil
}

func checkPort(n int) error {
	if n < 1 || n > portCount {
		return driver.NotFound("port %d does not exist (1 to %d)", n, portCount)
	}
	return nil
}

func isSFP(n int) bool { return n > copperPorts }

func atoi(s string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	return v, err == nil
}
