package sks32008e2x_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	_ "github.com/becloudless/switchkit/boards/sks3200-8e2x"
	"github.com/becloudless/switchkit/client"
	"github.com/becloudless/switchkit/driver"
)

// fakeSwitch speaks the wire format of the SKS3200-8E2X as the OpenAPI spec of
// the board describes it, with its session cookie and its string-typed bodies.
type fakeSwitch struct {
	mu       sync.Mutex
	logins   int
	sessions map[string]bool
	cookie   string
	forget   bool // drop the session on the next request

	enabled  [11]bool
	cfg      [11]string // Spd_Duplex_Cfg
	flow     [11]string
	pvid     [11]int
	frame    [11]int
	vlans    map[int]*vlan
	saved    int
	badWrite bool
}

type vlan struct {
	name   string
	states [11]int // 1-based
}

func newFakeSwitch() *fakeSwitch {
	f := &fakeSwitch{sessions: map[string]bool{}, vlans: map[int]*vlan{1: {name: "default"}}}
	for i := 1; i <= 10; i++ {
		f.enabled[i], f.cfg[i], f.flow[i], f.pvid[i] = true, "Auto", "Off", 1
		f.vlans[1].states[i] = 1
	}
	return f
}

func (f *fakeSwitch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/authorize" {
		if r.URL.Query().Get("loginusr") != "21232f297a57a5a743894a0e4a801fc3" || r.URL.Query().Get("loginpwd") != "5f4dcc3b5aa765d61d8327deb882cf99" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"redirect":"http://x:80/login.html"}`)
			return
		}
		f.logins++
		f.cookie = fmt.Sprintf("s%d", f.logins)
		f.sessions[f.cookie] = true
		http.SetCookie(w, &http.Cookie{Name: "session", Value: f.cookie})
		fmt.Fprint(w, "http://x:80/index.html?page=port_statistics.json")
		return
	}
	c, err := r.Cookie("session")
	if f.forget || err != nil || !f.sessions[c.Value] {
		f.forget = false
		f.sessions = map[string]bool{}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"redirect":"http://x:80/login.html"}`)
		return
	}

	body, _ := io.ReadAll(r.Body)
	json200 := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case "/status.json":
		json200(map[string]string{"des": "SKS3200-8E2X", "fw_ver": "2.0.0.4", "hw_ver": "A0", "sys_macaddr": "8C:A6:82:71:CB:1C"})
	case "/port_setting_load.json":
		out := map[string]any{"PortNum": "10", "PortMode": "PORT_MODE_8_PLUS_2"}
		for i := 1; i <= 10; i++ {
			sts := "Disabled"
			if f.enabled[i] {
				sts = "Enabled"
			}
			actual := "Link Down"
			if i == 1 {
				actual = "2500MbpsFull"
			}
			out[fmt.Sprintf("Port_%d", i)] = map[string]any{
				"Port_Id": fmt.Sprint(i), "Port_Status": sts, "Spd_Duplex_Cfg": f.cfg[i], "Spd_Duplex_Actual": actual,
				"Flow_Ctrl_Cfg": f.flow[i], "Flow_Ctrl_Actual": "Off",
			}
		}
		json200(out)
	case "/apply_user_port_setting.json":
		var b struct {
			Sts   string   `json:"port_sts"`
			Spd   string   `json:"port_spd_duplex"`
			Flow  string   `json:"flow_ctrl"`
			Ports []string `json:"port_list"`
		}
		if json.Unmarshal(body, &b) != nil || len(b.Ports) != 1 || b.Sts == "" {
			http.Error(w, "Error 400: Bad Request", 400)
			return
		}
		var n int
		fmt.Sscan(b.Ports[0], &n)
		f.enabled[n], f.cfg[n], f.flow[n] = b.Sts == "Enable", b.Spd, b.Flow
	case "/apply_ext_port_setting.json":
		var b struct {
			Sts   []string `json:"port_sts"`
			Spd   []string `json:"port_spd_duplex"`
			Flow  []string `json:"flow_ctrl"`
			Ports []string `json:"port_list"`
		}
		if json.Unmarshal(body, &b) != nil || len(b.Ports) != 1 || len(b.Sts) != 1 || len(b.Spd) != 1 || len(b.Flow) != 1 {
			http.Error(w, "Error 400: Bad Request", 400)
			return
		}
		var n int
		fmt.Sscan(b.Ports[0], &n)
		f.enabled[n], f.cfg[n], f.flow[n] = b.Sts[0] == "Enable", b.Spd[0], b.Flow[0]
	case "/port_statistics.json":
		out := map[string]any{"PortNum": "10"}
		for i := 1; i <= 10; i++ {
			out[fmt.Sprintf("Port_%d", i)] = map[string]string{"Port_Id": fmt.Sprint(i), "RxGoodPkt": fmt.Sprint(i * 100), "RxBadPkt": "1", "TxGoodPkt": fmt.Sprint(i * 10), "TxBadPkt": "0"}
		}
		json200(out)
	case "/port_vlan.json":
		if r.Method == http.MethodPost {
			var b struct {
				Frame string   `json:"port_based_vlan_frame_type"`
				Pvid  string   `json:"port_based_vlan_pvid_input"`
				Ports []string `json:"port_based_vlan_selection"`
			}
			if json.Unmarshal(body, &b) != nil || len(b.Ports) == 0 {
				http.Error(w, "Error 400: Bad Request", 400)
				return
			}
			for _, p := range b.Ports {
				var n, fr, pv int
				fmt.Sscan(p, &n)
				fmt.Sscan(b.Frame, &fr)
				fmt.Sscan(b.Pvid, &pv)
				f.frame[n], f.pvid[n] = fr, pv
			}
			return
		}
		out := map[string]any{"PortNum": 10}
		for i := 1; i <= 10; i++ {
			out[fmt.Sprintf("Port_%d", i)] = map[string]int{"Port_Id": i, "PVID": f.pvid[i], "Frame_Type": f.frame[i]}
		}
		json200(out)
	case "/tag_vlan.json":
		if r.Method == http.MethodPost {
			var b struct {
				Deleted []string `json:"deletedVlans"`
				Updated []struct {
					ID     string `json:"vlan_id"`
					Name   string `json:"vlan_name"`
					States []int  `json:"port_states"`
				} `json:"updatedVlans"`
			}
			if json.Unmarshal(body, &b) != nil || f.badWrite {
				http.Error(w, "Error 400: Bad Request", 400)
				return
			}
			for _, d := range b.Deleted {
				var id int
				fmt.Sscan(d, &id)
				delete(f.vlans, id)
			}
			for _, u := range b.Updated {
				var id int
				fmt.Sscan(u.ID, &id)
				v := &vlan{name: u.Name}
				if len(u.States) != 11 || u.States[0] != 0 {
					http.Error(w, "Error 400: Bad Request", 400)
					return
				}
				copy(v.states[:], u.States)
				f.vlans[id] = v
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"PortNum\":10}\n\n")
		for id, v := range f.vlans {
			states := make([]int, 10) // index 0 = port 1 in the response
			copy(states, v.states[1:])
			b, _ := json.Marshal(map[string]any{"vlan_id": id, "vlan_name": v.name, "port_states": states})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
	case "/save_all_configs.json":
		f.saved++
	default:
		http.NotFound(w, r)
	}
}

func dial(t *testing.T, f *fakeSwitch, user, pass string) *client.ClientWithResponses {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c, err := driver.Dial(context.Background(), driver.Config{Address: srv.URL, Username: user, Password: pass, Board: "sks3200-8e2x"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ptr[T any](v T) *T { return &v }

func TestDetectsTheBoardAndReadsTheDevice(t *testing.T) {
	f := newFakeSwitch()
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := driver.Dial(context.Background(), driver.Config{Address: srv.URL, Username: "admin", Password: "password"})
	if err != nil {
		t.Fatalf("detection: %v", err)
	}
	r, err := c.GetDeviceWithResponse(context.Background())
	if err != nil || r.JSON200 == nil || r.JSON200.Board != "sks3200-8e2x" || *r.JSON200.MacAddress != "8C:A6:82:71:CB:1C" {
		t.Fatalf("device: %v %s", err, r.Body)
	}
	caps, _ := c.GetCapabilitiesWithResponse(context.Background())
	if caps.JSON200.Persistence != client.ExplicitSave || *caps.JSON200.Limits.VlanTagging != client.PerVlan || caps.JSON200.PortCount != 10 {
		t.Fatalf("unexpected capabilities: %+v", caps.JSON200)
	}
}

func TestWrongPassword(t *testing.T) {
	c := dial(t, newFakeSwitch(), "admin", "nope")
	r, err := c.ListPortsWithResponse(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d %s", r.StatusCode(), r.Body)
	}
}

func TestSessionIsRenewed(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()
	if r, _ := c.ListPortsWithResponse(ctx); r.JSON200 == nil {
		t.Fatalf("first read: %s", r.Body)
	}
	f.mu.Lock()
	f.forget = true
	f.mu.Unlock()
	if r, _ := c.ListPortsWithResponse(ctx); r.JSON200 == nil {
		t.Fatalf("a lost session must be renewed: %s", r.Body)
	}
	if f.logins != 2 {
		t.Fatalf("want 2 logins, got %d", f.logins)
	}
}

func TestPorts(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()

	r, _ := c.GetPortWithResponse(ctx, 1)
	if r.JSON200 == nil || !*r.JSON200.AutoNegotiation || !r.JSON200.Link.Up || *r.JSON200.Link.Speed != client.N25G || *r.JSON200.Kind != client.PortKindCopper {
		t.Fatalf("unexpected port 1: %s", r.Body)
	}
	if k, _ := c.GetPortWithResponse(ctx, 9); *k.JSON200.Kind != client.PortKindSfpPlus {
		t.Fatalf("port 9 is SFP+: %s", k.Body)
	}

	p, err := c.PatchPortWithResponse(ctx, 3, client.PatchPortJSONRequestBody{Speed: ptr(client.N100M), Enabled: ptr(false)})
	if err != nil || p.JSON200 == nil {
		t.Fatalf("patch: %d %s %v", p.StatusCode(), p.Body, err)
	}
	if *p.JSON200.Enabled || *p.JSON200.Speed != client.N100M || *p.JSON200.AutoNegotiation || *p.JSON200.Duplex != client.Full {
		t.Fatalf("unexpected port: %s", p.Body)
	}
	if f.cfg[3] != "100Mbps Full" || f.cfg[4] != "Auto" || !f.enabled[4] {
		t.Fatalf("the other ports must not change: %q %q %v", f.cfg[3], f.cfg[4], f.enabled[4])
	}

	// SFP+ ports go through the other call.
	if p, _ := c.PatchPortWithResponse(ctx, 9, client.PatchPortJSONRequestBody{Speed: ptr(client.N10G)}); p.StatusCode() >= 300 {
		t.Fatalf("sfp patch: %d %s", p.StatusCode(), p.Body)
	}

	for _, bad := range []client.PatchPortJSONRequestBody{
		{Name: ptr("x")},
		{Speed: ptr(client.N10G)}, // copper port
		{Speed: ptr(client.N40G)}, // not a speed of the board
		{AutoNegotiation: ptr(true), Speed: ptr(client.N1G)},
	} {
		r, err := c.PatchPortWithResponse(ctx, 2, bad)
		if err != nil || r.StatusCode() != http.StatusUnprocessableEntity {
			t.Fatalf("%+v must be refused with 422, got %d %s", bad, r.StatusCode(), r.Body)
		}
	}
	if n, _ := c.PatchPortWithResponse(ctx, 11, client.PatchPortJSONRequestBody{Enabled: ptr(false)}); n.StatusCode() != http.StatusNotFound {
		t.Fatalf("port 11: %d", n.StatusCode())
	}
}

func TestStatsAndSave(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()
	s, _ := c.GetPortStatsWithResponse(ctx, 3)
	if s.JSON200 == nil || *s.JSON200.RxPackets != 300 || *s.JSON200.RxErrors != 1 || *s.JSON200.TxPackets != 30 {
		t.Fatalf("stats: %s", s.Body)
	}
	if r, _ := c.SaveConfigWithResponse(ctx); r.StatusCode() != http.StatusNoContent || f.saved != 1 {
		t.Fatalf("save: %d %d", r.StatusCode(), f.saved)
	}
}

func TestVlans(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()

	list, _ := c.ListVlansWithResponse(ctx)
	if list.JSON200 == nil || len(*list.JSON200) != 1 || (*list.JSON200)[0].Id != 1 || len((*list.JSON200)[0].Members) != 10 {
		t.Fatalf("list: %s", list.Body)
	}

	tagged, untagged := client.TaggingTagged, client.TaggingUntagged
	r, err := c.PutVlanWithResponse(ctx, 10, client.PutVlanJSONRequestBody{Id: 10, Name: ptr("iot"), Members: []client.VlanMember{
		{Port: 1, Tagging: &untagged}, {Port: 9, Tagging: &tagged},
	}})
	if err != nil || r.JSON200 == nil {
		t.Fatalf("put: %d %s %v", r.StatusCode(), r.Body, err)
	}
	if *r.JSON200.Name != "iot" || len(r.JSON200.Members) != 2 || *r.JSON200.Members[1].Tagging != client.TaggingTagged || r.JSON200.Members[1].Port != 9 {
		t.Fatalf("unexpected vlan: %s", r.Body)
	}
	if f.vlans[10].states[1] != 1 || f.vlans[10].states[9] != 2 {
		t.Fatalf("wire states: %v", f.vlans[10].states)
	}

	bad, _ := c.PutVlanWithResponse(ctx, 11, client.PutVlanJSONRequestBody{Id: 11, Members: []client.VlanMember{{Port: 1}}})
	if bad.StatusCode() != http.StatusUnprocessableEntity || !strings.Contains(string(bad.Body), "tagging") {
		t.Fatalf("a member without tagging must be 422: %d %s", bad.StatusCode(), bad.Body)
	}

	if d, _ := c.DeleteVlanWithResponse(ctx, 10); d.StatusCode() != http.StatusNoContent {
		t.Fatalf("delete: %d %s", d.StatusCode(), d.Body)
	}
	if g, _ := c.GetVlanWithResponse(ctx, 10); g.StatusCode() != http.StatusNotFound {
		t.Fatalf("deleted vlan: %d", g.StatusCode())
	}
}

func TestPortVlan(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()
	tagged := client.AcceptFrameTypeTagged
	r, _ := c.PatchPortVlanWithResponse(ctx, 4, client.PatchPortVlanJSONRequestBody{Pvid: ptr(10)})
	if r.JSON200 == nil || *r.JSON200.Pvid != 10 || *r.JSON200.AcceptFrameType != client.AcceptFrameTypeAll {
		t.Fatalf("pvid only: %s", r.Body)
	}
	r, _ = c.PatchPortVlanWithResponse(ctx, 4, client.PatchPortVlanJSONRequestBody{AcceptFrameType: &tagged})
	if r.JSON200 == nil || *r.JSON200.Pvid != 10 || *r.JSON200.AcceptFrameType != tagged {
		t.Fatalf("frame type only must keep the pvid: %s", r.Body)
	}
	if f.pvid[5] != 1 {
		t.Fatal("port 5 changed")
	}
	mode := client.VlanModeStrict
	if m, _ := c.PatchPortVlanWithResponse(ctx, 4, client.PatchPortVlanJSONRequestBody{Mode: &mode}); m.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("mode must be 422: %d", m.StatusCode())
	}
}
