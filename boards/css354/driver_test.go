package css354_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/boards/common/mikrotik/mikrotiktest"
	"github.com/becloudless/switchkit/boards/css354"
	"github.com/becloudless/switchkit/driver"
)

// The board with the most sensors: signed temperatures, a missing sensor, fans, a failed and an unused PSU.
func TestHealth(t *testing.T) {
	var sys css354.SysPage
	if err := json.Unmarshal([]byte(`{"temp": 4294967291, "btm1": 4294967168, "fan1": 3600, "fan2": 0,
		"p1v": 5300, "p1c": 500, "p1s": 0, "p2v": 0, "p2c": 0}`), &sys); err != nil {
		t.Fatal(err)
	}
	c, err := driver.NewClient(mikrotik.New(css354.Spec, mikrotik.Pages{Sys: mikrotiktest.Page(&sys)}))
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.GetHealthWithResponse(context.Background())
	if err != nil || r.JSON200 == nil {
		t.Fatalf("health: %v %s", err, r.Body)
	}
	want := `{"cpuTemperatureC":-5,"fans":[{"index":1,"rpm":3600},{"index":2,"rpm":0}],"psus":[{"currentA":0.5,"index":1,"status":"failed","voltageV":53}]}`
	got, _ := json.Marshal(r.JSON200)
	if string(got) != want {
		t.Fatalf("health:\n got %s\nwant %s", got, want)
	}
}
