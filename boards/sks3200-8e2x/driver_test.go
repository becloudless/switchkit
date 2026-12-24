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

	pwd                        string // MD5 of the password
	ip, netmask, gateway, dhcp string
	ipWrites                   []map[string]string
	trunk                      [11]trunkRow
	prio                       int
	trunkWrites                []map[string]any
}

type trunkRow struct{ typ, prio, timeout, group int }

type vlan struct {
	name   string
	states [11]int // 1-based
}

func newFakeSwitch() *fakeSwitch {
	f := &fakeSwitch{sessions: map[string]bool{}, vlans: map[int]*vlan{1: {name: "default"}}, pwd: "5f4dcc3b5aa765d61d8327deb882cf99", prio: 32768, ip: "192.168.31.240", netmask: "255.255.255.0", gateway: "192.168.31.254", dhcp: "0"}
	for i := 1; i <= 10; i++ {
		f.enabled[i], f.cfg[i], f.flow[i], f.pvid[i] = true, "Auto", "Off", 1
		f.trunk[i] = trunkRow{prio: 128}
		f.vlans[1].states[i] = 1
	}
	return f
}

func (f *fakeSwitch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/authorize" {
		if r.URL.Query().Get("loginusr") != "21232f297a57a5a743894a0e4a801fc3" || r.URL.Query().Get("loginpwd") != f.pwd {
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
		json200(map[string]string{"des": "SKS3200-8E2X", "fw_ver": "2.0.0.4", "hw_ver": "A0", "sys_macaddr": "8C:A6:82:71:CB:1C", "temperature": "45"})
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
	case "/port_trunk_cfg.json":
		if r.Method == http.MethodPost {
			var b map[string]any
			if json.Unmarshal(body, &b) != nil {
				http.Error(w, "Error 400: Bad Request", 400)
				return
			}
			f.trunkWrites = append(f.trunkWrites, b)
			num := func(k string) (int, bool) {
				s, ok := b[k].(string) // the UI sends strings
				if !ok {
					return 0, false
				}
				var v int
				fmt.Sscan(s, &v)
				return v, true
			}
			if v, ok := num("system_priority"); ok {
				f.prio = v
			}
			for i := 1; i <= 10; i++ {
				typ, ok := num(fmt.Sprintf("portTypeId_%d", i))
				if !ok {
					http.Error(w, "Error 400: Bad Request", 400)
					return
				}
				row := trunkRow{typ: typ, prio: f.trunk[i].prio, timeout: f.trunk[i].timeout}
				if typ != 0 {
					row.group, _ = num(fmt.Sprintf("Port_%d_grpInd", i))
				}
				if typ == 2 {
					row.prio, _ = num(fmt.Sprintf("portPriorityId_%d", i))
					row.timeout, _ = num(fmt.Sprintf("lacpTimeoutId_%d", i))
				}
				f.trunk[i] = row
			}
			return
		}
		out := map[string]any{"PortNum": 10, "system_priority": f.prio}
		for i := 1; i <= 10; i++ {
			r := f.trunk[i]
			out[fmt.Sprintf("Port_%d", i)] = map[string]int{
				fmt.Sprintf("portTypeId_%d", i): r.typ, fmt.Sprintf("portPriorityId_%d", i): r.prio,
				fmt.Sprintf("lacpTimeoutId_%d", i): r.timeout, fmt.Sprintf("Port_%d_grpInd", i): r.group, fmt.Sprintf("Port_%d_state", i): 0,
			}
		}
		json200(out)
	case "/user_ac_cfg.json":
		b2 := map[string]string{}
		if json.Unmarshal(body, &b2) != nil || b2["usr"] != "21232f297a57a5a743894a0e4a801fc3" || b2["cur_pwd"] != f.pwd || b2["new_pwd"] == "" {
			http.Error(w, "Error 400: Bad Request", 400)
			return
		}
		f.pwd = b2["new_pwd"]
	case "/network_settings.json":
		json200(map[string]string{"ipAddress": f.ip, "netmask": f.netmask, "gateway": f.gateway, "dhcpEnabled": f.dhcp, "dnsServer": "8.8.8.8", "autoDnsEnabled": "1"})
	case "/network_settings_ipv4.json":
		b := map[string]string{}
		if json.Unmarshal(body, &b) != nil || b["dhcp_enable"] == "" {
			http.Error(w, "Error 400: Bad Request", 400)
			return
		}
		f.ipWrites = append(f.ipWrites, b)
		f.dhcp = b["dhcp_enable"]
		if b["input_ip"] != "" {
			f.ip, f.netmask, f.gateway = b["input_ip"], b["input_netmask"], b["input_gateway"]
		}
		json200(map[string]string{"alert_key": "alert_success"})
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
	h, err := c.GetHealthWithResponse(context.Background())
	if err != nil || h.JSON200 == nil || h.JSON200.TemperatureC == nil || *h.JSON200.TemperatureC != 45 {
		t.Fatalf("health: %v %s", err, h.Body)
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

func TestLags(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()

	caps, _ := c.GetCapabilitiesWithResponse(ctx)
	if caps.JSON200.Limits.MaxLags == nil || *caps.JSON200.Limits.MaxLags != 5 {
		t.Fatalf("the number of groups must be listed: %+v", caps.JSON200.Limits)
	}
	if l, _ := c.ListLagsWithResponse(ctx); l.JSON200 == nil || len(*l.JSON200) != 0 {
		t.Fatalf("no group yet: %s", l.Body)
	}

	p, err := c.PutLagWithResponse(ctx, 1, client.PutLagJSONRequestBody{Id: 1, Mode: client.LagModeLacpActive, Members: []int{10, 9}})
	if err != nil || p.JSON200 == nil || p.JSON200.Mode != client.LagModeLacpActive || len(p.JSON200.Members) != 2 || p.JSON200.Members[0] != 9 {
		t.Fatalf("put: %d %s %v", p.StatusCode(), p.Body, err)
	}
	if f.trunk[9].typ != 2 || f.trunk[10].group != 1 || f.trunk[1].typ != 0 {
		t.Fatalf("only the members are in the group: %+v", f.trunk)
	}
	w := f.trunkWrites[len(f.trunkWrites)-1]
	if _, ok := w["lacpTimeoutId_1"]; ok {
		t.Fatalf("a port that is not aggregated carries no LACP field: %v", w)
	}
	if w["system_priority"] != "32768" || w["Port_9_grpInd"] != "1" || w["portPriorityId_9"] != "128" {
		t.Fatalf("the form is made of strings, like the UI sends: %v", w)
	}

	// Another group does not touch the first one; a port is in one group only.
	if o, _ := c.PutLagWithResponse(ctx, 2, client.PutLagJSONRequestBody{Id: 2, Mode: client.LagModeStatic, Members: []int{1, 2}}); o.JSON200 == nil || o.JSON200.Mode != client.LagModeStatic {
		t.Fatalf("second group: %s", o.Body)
	}
	if f.trunk[9].typ != 2 || f.trunk[1].typ != 1 {
		t.Fatalf("groups must not disturb each other: %+v", f.trunk)
	}
	for name, body := range map[string]client.Lag{
		"taken":   {Id: 3, Mode: client.LagModeStatic, Members: []int{9}},
		"unknown": {Id: 3, Mode: client.LagModeStatic, Members: []int{11}},
		"passive": {Id: 3, Mode: client.LagModeLacpPassive, Members: []int{3}},
		"empty":   {Id: 3, Mode: client.LagModeStatic, Members: []int{}},
	} {
		if bad, _ := c.PutLagWithResponse(ctx, 3, body); bad.StatusCode() != http.StatusUnprocessableEntity {
			t.Fatalf("%s must be refused, got %d %s", name, bad.StatusCode(), bad.Body)
		}
	}
	if bad, _ := c.PutLagWithResponse(ctx, 6, client.Lag{Id: 6, Mode: client.LagModeStatic, Members: []int{3}}); bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("group 6 does not exist: %d", bad.StatusCode())
	}

	if d, err := c.DeleteLagWithResponse(ctx, 1); err != nil || d.StatusCode() != http.StatusNoContent {
		t.Fatalf("delete: %d %s %v", d.StatusCode(), d.Body, err)
	}
	if f.trunk[9].typ != 0 || f.trunk[10].typ != 0 || f.trunk[1].typ != 1 {
		t.Fatalf("delete frees the members only: %+v", f.trunk)
	}
	if g, _ := c.GetLagWithResponse(ctx, 1); g.StatusCode() != http.StatusNotFound {
		t.Fatalf("deleted group: %d", g.StatusCode())
	}
}

func TestPasswordChange(t *testing.T) {
	f := newFakeSwitch()
	c := dial(t, f, "admin", "password")
	ctx := context.Background()

	if bad, _ := c.PutCredentialsWithResponse(ctx, client.PutCredentialsJSONRequestBody{Username: ptr("root"), Password: "x"}); bad.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("the account name cannot change: %d %s", bad.StatusCode(), bad.Body)
	}
	if r, err := c.PutCredentialsWithResponse(ctx, client.PutCredentialsJSONRequestBody{Password: "s3cret"}); err != nil || r.StatusCode() != http.StatusNoContent {
		t.Fatalf("change: %d %s %v", r.StatusCode(), r.Body, err)
	}
	// The session survives the change and a new login works with the new password.
	f.forget = true
	if d, err := c.GetDeviceWithResponse(ctx); err != nil || d.JSON200 == nil {
		t.Fatalf("after the change: %v %s", err, d.Body)
	}
	if f.pwd == "5f4dcc3b5aa765d61d8327deb882cf99" {
		t.Fatal("the password did not change")
	}
}

// moveTransport sends every request to the fake switch, whatever the address:
// the switch changes address and the test server does not.
type moveTransport struct{ host string }

func (m moveTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host = "http", m.host
	return http.DefaultTransport.RoundTrip(r)
}

func TestManagementMovesTheSwitch(t *testing.T) {
	f := newFakeSwitch()
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := driver.Dial(context.Background(), driver.Config{
		Address: "http://192.168.31.240", Username: "admin", Password: "password", Board: "sks3200-8e2x",
		HTTPClient: &http.Client{Transport: moveTransport{host: strings.TrimPrefix(srv.URL, "http://")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	g, err := c.GetManagementWithResponse(ctx)
	if err != nil || g.JSON200 == nil || *g.JSON200.Address != "192.168.31.240" || *g.JSON200.Acquisition != client.ManagementAcquisitionStatic {
		t.Fatalf("read: %v %s", err, g.Body)
	}

	logins := f.logins
	// Only the address and the gateway change: the netmask is kept.
	p, err := c.PutManagementWithResponse(ctx, client.PutManagementJSONRequestBody{Address: ptr("192.168.10.221"), Gateway: ptr("192.168.10.254")})
	if err != nil || p.JSON200 == nil || *p.JSON200.Address != "192.168.10.221" {
		t.Fatalf("put: %d %s %v", p.StatusCode(), p.Body, err)
	}
	w := f.ipWrites[0]
	if w["dhcp_enable"] != "0" || w["input_ip"] != "192.168.10.221" || w["input_netmask"] != "255.255.255.0" || w["input_gateway"] != "192.168.10.254" {
		t.Fatalf("the form is made of strings, like the UI sends: %v", w)
	}

	// The session followed the switch: it logged in again and saves.
	if s, err := c.SaveConfigWithResponse(ctx); err != nil || s.StatusCode() != http.StatusNoContent {
		t.Fatalf("save after the move: %v %d", err, s.StatusCode())
	}
	if f.logins != logins+1 || f.saved != 1 {
		t.Fatalf("the session must log in again at the new address: logins %d->%d saved %d", logins, f.logins, f.saved)
	}

	for name, body := range map[string]client.Management{
		"identity": {Identity: ptr("x")},
		"dns":      {Dns: &[]string{"1.1.1.1"}},
		"fallback": {Acquisition: ptr(client.ManagementAcquisitionDhcpWithFallback)},
	} {
		if bad, _ := c.PutManagementWithResponse(ctx, body); bad.StatusCode() != http.StatusUnprocessableEntity {
			t.Fatalf("%s must be refused, got %d %s", name, bad.StatusCode(), bad.Body)
		}
	}
	if d, err := c.PutManagementWithResponse(ctx, client.Management{Acquisition: ptr(client.ManagementAcquisitionDhcp)}); err != nil || d.JSON200 == nil || f.dhcp != "1" || f.ipWrites[len(f.ipWrites)-1]["input_ip"] != "" {
		t.Fatalf("dhcp sends no address: %d %s %v", d.StatusCode(), d.Body, err)
	}
}
