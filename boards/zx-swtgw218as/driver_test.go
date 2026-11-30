package zxswtgw218as_test

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	zx "github.com/becloudless/switchkit/boards/zx-swtgw218as"
	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// fake serves the pages in the layout of the firmware and records the forms.
type fake struct {
	mu     sync.Mutex
	cookie string
	forms  []string // "path?query body"
	vlan   string   // static VLAN table rows
	pvid   string   // port based rows
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, _ := r.Cookie("admin"); c == nil || c.Value != f.cookie {
		fmt.Fprint(w, `<script>top.location.replace("/login.cgi")</script>`)
		return
	}
	r.ParseForm()
	if r.Method == http.MethodPost {
		f.forms = append(f.forms, r.URL.Path+"?"+r.URL.RawQuery+" "+r.PostForm.Encode())
		if r.PostForm.Get("pvid") == "5000" {
			fmt.Fprint(w, `<script>alert("bad vlan");</script>`)
			return
		}
		fmt.Fprint(w, "<html></html>")
		return
	}
	switch r.URL.Path {
	case "/info.cgi":
		fmt.Fprint(w, `<table><tr><th>Device Type</th><td>ZX-SWTGW218AS</td></tr>
<tr><th>MAC Address</th><td>aa:bb:cc:dd:ee:ff</td></tr>
<tr><th>Firmware Version</th><td>V1.2</td></tr></table>`)
	case "/ip.cgi":
		fmt.Fprint(w, `<form><select name="dhcp_state"><option value="0" selected>Disable</option><option value="1">Enable</option></select><input name="ip" value="192.168.10.240"><input name="netmask" value="255.255.255.0"><input name="gateway" value="192.168.10.254"></form>`)
	case "/port.cgi":
		if r.URL.Query().Get("page") == "stats" {
			fmt.Fprint(w, `<table><tr><td>Port</td><td>State</td><td>Link</td><td>TxGood</td><td>TxBad</td><td>RxGood</td><td>RxBad</td></tr>`)
			for i := 1; i <= 9; i++ {
				fmt.Fprintf(w, `<tr><td>Port %d</td><td>Enable</td><td>Up</td><td>%d</td><td>0</td><td>%d</td><td>1</td></tr>`, i, i*10, i*20)
			}
			fmt.Fprint(w, `</table>`)
			return
		}
		fmt.Fprint(w, `<table><tr><td>Port</td></tr>`)
		for i := 1; i <= 9; i++ {
			cfg, act := "Auto", "2500Full"
			if i == 2 {
				cfg, act = "1000Full", "Link Down"
			}
			state := "Enable"
			if i == 3 {
				state = "Disable"
			}
			fmt.Fprintf(w, `<tr><td>Port %d</td><td>%s</td><td>%s</td><td>%s</td><td>Off</td><td>Off</td></tr>`, i, state, cfg, act)
		}
		fmt.Fprint(w, `</table>`)
	case "/vlan.cgi":
		if r.URL.Query().Get("page") == "port_based" {
			fmt.Fprint(w, `<table><tr><td>Port</td><td>PVID</td><td>Type</td></tr>`)
			for i := 1; i <= 9; i++ {
				fmt.Fprintf(w, `<tr><td>Port %d</td>%s</tr>`, i, strings.Replace(f.pvid, "N", fmt.Sprint(i), 1))
			}
			fmt.Fprint(w, `</table>`)
			return
		}
		fmt.Fprintf(w, `<form name="formVlanStatus"><table><tr><td>VLAN</td><td>Name</td><td>Member</td><td>Tagged</td><td>Untagged</td></tr>%s</table></form>`, f.vlan)
	}
}

func dial(t *testing.T, f *fake) client.ClientWithResponsesInterface {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	sum := md5.Sum([]byte("admin" + "secret"))
	f.cookie = hex.EncodeToString(sum[:])
	c, err := driver.Dial(context.Background(), driver.Config{Address: srv.URL, Username: "admin", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newFake() *fake {
	return &fake{
		pvid: `<td>N</td><td>All</td>`,
		vlan: `<tr><td><a>1</a></td><td>default</td><td>1-9</td><td>-</td><td>1-9</td></tr>
<tr><td><a>20</a></td><td>iot</td><td>1,5-6</td><td>1</td><td>5-6</td></tr>`,
	}
}

func TestDetectAndCapabilities(t *testing.T) {
	c := dial(t, newFake())
	r, err := c.GetCapabilitiesWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("capabilities: %v %v", err, r)
	}
	if r.JSON200.Board != zx.ID || r.JSON200.PortCount != 9 || r.JSON200.Persistence != client.ExplicitSave {
		t.Fatalf("unexpected capabilities: %+v", r.JSON200)
	}
}

func TestBadCredentials(t *testing.T) {
	f := newFake()
	srv := httptest.NewServer(f)
	defer srv.Close()
	f.cookie = "nope"
	_, err := driver.Dial(context.Background(), driver.Config{Address: srv.URL, Username: "a", Password: "b", Board: zx.ID})
	if err != nil {
		t.Fatal(err) // opening is lazy
	}
	c, _ := driver.Dial(context.Background(), driver.Config{Address: srv.URL, Username: "a", Password: "b", Board: zx.ID})
	r, err := c.ListPortsWithResponse(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", r.StatusCode())
	}
}

func TestPortsAndStats(t *testing.T) {
	c := dial(t, newFake())
	ctx := context.Background()
	r, err := c.ListPortsWithResponse(ctx)
	if err != nil || r.JSON200 == nil {
		t.Fatalf("ports: %v %v", err, r)
	}
	p := *r.JSON200
	if len(p) != 9 {
		t.Fatalf("want 9 ports, got %d", len(p))
	}
	if !*p[0].AutoNegotiation || p[0].Link == nil || !p[0].Link.Up || *p[0].Link.Speed != client.N25G {
		t.Fatalf("port 1: %+v", p[0])
	}
	if *p[1].Speed != client.N1G || p[1].Link.Up {
		t.Fatalf("port 2: %+v", p[1])
	}
	if *p[2].Enabled || *p[8].Kind != client.PortKindSfpPlus {
		t.Fatalf("port 3/9: %+v %+v", p[2], p[8])
	}
	s, err := c.GetPortStatsWithResponse(ctx, 4)
	if err != nil || s.JSON200 == nil || *s.JSON200.RxPackets != 80 || *s.JSON200.RxErrors != 1 {
		t.Fatalf("stats: %v %+v", err, s)
	}
}

func TestPatchPortSendsMergedForm(t *testing.T) {
	f := newFake()
	c := dial(t, f)
	speed := client.N1G
	r, err := c.PatchPortWithResponse(context.Background(), 2, client.PatchPortJSONRequestBody{Speed: &speed})
	if err != nil || r.JSON200 == nil {
		t.Fatalf("patch: %v %v", err, r)
	}
	if len(f.forms) != 1 {
		t.Fatalf("want 1 form, got %v", f.forms)
	}
	v, _ := url.ParseQuery(strings.SplitN(f.forms[0], " ", 2)[1])
	if v.Get("portid") != "1" || v.Get("port1") != "on" || v.Get("speed_duplex") != "5" || v.Get("state") != "1" {
		t.Fatalf("form: %v", v)
	}
}

func TestPatchPortRejectsUnsupported(t *testing.T) {
	c := dial(t, newFake())
	name := "x"
	r, err := c.PatchPortWithResponse(context.Background(), 1, client.PatchPortJSONRequestBody{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode() != http.StatusUnprocessableEntity && r.StatusCode() != http.StatusBadRequest {
		t.Fatalf("want a client error, got %d", r.StatusCode())
	}
	fast := client.N10G // not valid on copper
	r, _ = c.PatchPortWithResponse(context.Background(), 1, client.PatchPortJSONRequestBody{Speed: &fast})
	if r.StatusCode() < 400 {
		t.Fatalf("10G on copper must be refused, got %d", r.StatusCode())
	}
}

func TestVlans(t *testing.T) {
	f := newFake()
	c := dial(t, f)
	ctx := context.Background()
	r, err := c.GetVlanWithResponse(ctx, 20)
	if err != nil || r.JSON200 == nil {
		t.Fatalf("vlan: %v %v", err, r)
	}
	v := *r.JSON200
	if *v.Name != "iot" || len(v.Members) != 3 || v.Members[0].Port != 1 || *v.Members[0].Tagging != client.TaggingTagged || *v.Members[2].Tagging != client.TaggingUntagged {
		t.Fatalf("vlan 20: %+v", v)
	}
	if nf, _ := c.GetVlanWithResponse(ctx, 99); nf.StatusCode() != http.StatusNotFound {
		t.Fatalf("want 404, got %d", nf.StatusCode())
	}

	tagged := client.TaggingTagged
	name := "iot"
	if _, err := c.PutVlanWithResponse(ctx, 20, client.PutVlanJSONRequestBody{Id: 20, Name: &name, Members: []client.VlanMember{{Port: 2, Tagging: &tagged}}}); err != nil {
		t.Fatal(err)
	}
	got := f.forms[len(f.forms)-1]
	if !strings.HasPrefix(got, "/vlan.cgi?page=static ") || !strings.Contains(got, "vlanPort_1=1") || !strings.Contains(got, "vlanPort_0=2") {
		t.Fatalf("put form: %s", got)
	}

	if _, err := c.DeleteVlanWithResponse(ctx, 20); err != nil {
		t.Fatal(err)
	}
	if got := f.forms[len(f.forms)-1]; !strings.Contains(got, "page=getRmvVlanEntry") || !strings.Contains(got, "remove_20=on") {
		t.Fatalf("delete form: %s", got)
	}
}

func TestPortVlan(t *testing.T) {
	f := newFake()
	f.pvid = `<td>20</td><td>Tag-only</td>`
	c := dial(t, f)
	ctx := context.Background()
	r, err := c.GetPortVlanWithResponse(ctx, 3)
	if err != nil || r.JSON200 == nil || *r.JSON200.Pvid != 20 || *r.JSON200.AcceptFrameType != client.AcceptFrameTypeTagged {
		t.Fatalf("port vlan: %v %+v", err, r)
	}
	pvid := 30
	if _, err := c.PatchPortVlanWithResponse(ctx, 3, client.PatchPortVlanJSONRequestBody{Pvid: &pvid}); err != nil {
		t.Fatal(err)
	}
	got := f.forms[len(f.forms)-1]
	if !strings.Contains(got, "page=port_based") || !strings.Contains(got, "pvid=30") || !strings.Contains(got, "ports=2") || !strings.Contains(got, "vlan_accept_frame_type=1") {
		t.Fatalf("form: %s", got)
	}
	bad := 5000
	if rr, _ := c.PatchPortVlanWithResponse(ctx, 3, client.PatchPortVlanJSONRequestBody{Pvid: &bad}); rr.StatusCode() < 400 {
		t.Fatalf("pvid 5000 must be refused, got %d", rr.StatusCode())
	}
}

func TestSaveConfig(t *testing.T) {
	f := newFake()
	c := dial(t, f)
	r, err := c.SaveConfigWithResponse(context.Background())
	if err != nil || r.StatusCode() != http.StatusNoContent {
		t.Fatalf("save: %v %v", err, r)
	}
	if !strings.HasPrefix(f.forms[0], "/save.cgi?") || !strings.Contains(f.forms[0], "cmd=save") {
		t.Fatalf("form: %v", f.forms)
	}
}

func TestManagement(t *testing.T) {
	f := newFake()
	c := dial(t, f)
	ctx := context.Background()

	r, err := c.GetManagementWithResponse(ctx)
	if err != nil || r.JSON200 == nil || *r.JSON200.Address != "192.168.10.240" || *r.JSON200.Netmask != "255.255.255.0" ||
		*r.JSON200.Gateway != "192.168.10.254" || *r.JSON200.Acquisition != client.ManagementAcquisitionStatic {
		t.Fatalf("get: %v %s", err, r.Body)
	}

	gw := "192.168.10.1"
	p, err := c.PutManagementWithResponse(ctx, client.PutManagementJSONRequestBody{Gateway: &gw})
	if err != nil || p.JSON200 == nil {
		t.Fatalf("put: %d %s %v", p.StatusCode(), p.Body, err)
	}
	last := f.forms[len(f.forms)-1]
	for _, want := range []string{"/ip.cgi", "cmd=ip", "dhcp_state=0", "ip=192.168.10.240", "netmask=255.255.255.0", "gateway=192.168.10.1"} {
		if !strings.Contains(last, want) {
			t.Fatalf("the form must carry %q: %s", want, last)
		}
	}

	name := "x"
	if bad, _ := c.PutManagementWithResponse(ctx, client.PutManagementJSONRequestBody{Identity: &name}); bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("identity must be refused, got %d %s", bad.StatusCode(), bad.Body)
	}
}
