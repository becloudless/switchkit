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
