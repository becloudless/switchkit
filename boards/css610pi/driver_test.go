package css610pi_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/boards/common/mikrotik/mikrotiktest"
	"github.com/becloudless/switchkit/boards/css610pi"
	"github.com/becloudless/switchkit/driver"
)

// Port 9 is an empty cage, port 10 a module with a negative temperature and no received light.
func TestSfp(t *testing.T) {
	var page css610pi.SfpPage
	if err := json.Unmarshal([]byte(`{"i01": ["", "acme"], "i08": [65408, 65531], "i09": [0, 3300],
		"i0a": [0, 6], "i0b": [0, 5000], "i0c": [0, 0]}`), &page); err != nil {
		t.Fatal(err)
	}
	c, err := driver.NewClient(mikrotik.New(css610pi.Spec, mikrotik.Pages{Sfp: mikrotiktest.Page(&page)}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.ListSfpWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("sfp: %v %s", err, r.Body)
	}
	want := `[{"port":9,"present":false},{"port":10,"present":true,"temperatureC":-5,"txBiasMa":6,"txPowerDbm":-3.0103,"vendor":"acme","voltageV":3.3}]`
	got, _ := json.Marshal(r.JSON200)
	if string(got) != want {
		t.Fatalf("sfp:\n got %s\nwant %s", got, want)
	}
}

// The lite dialect gives 16 bit signed temperatures.
func TestHealth(t *testing.T) {
	var sys css610pi.SysPage
	if err := json.Unmarshal([]byte(`{"i22": 65531, "i15": 5320, "i16": 250, "i1e": 0, "i1f": 0, "i26": 125}`), &sys); err != nil {
		t.Fatal(err)
	}
	c, err := driver.NewClient(mikrotik.New(css610pi.Spec, mikrotik.Pages{Sys: mikrotiktest.Page(&sys)}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.GetHealthWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("health: %v %s", err, r.Body)
	}
	want := `{"cpuTemperatureC":-5,"powerConsumptionW":12.5,"psus":[{"currentA":0.25,"index":1,"status":"unknown","voltageV":53.2}]}`
	got, _ := json.Marshal(r.JSON200)
	if string(got) != want {
		t.Fatalf("health:\n got %s\nwant %s", got, want)
	}
}
