// Registers the board with the driver registry.

package css610g

import (
	"strings"

	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/client"
)

// Spec is what differs about this board in the common MikroTik driver.
var Spec = mikrotik.Spec{
	ID:          "css610g",
	Model:       "CSS610-8G-2S+IN",
	Match:       func(model string) bool { return strings.Contains(model, "CSS610-8G") },
	Copper:      8,
	SFP:         2,
	SFPKind:     client.PortKindSfpPlus,
	NameMax:     15,
	UptimeScale: 1,
	Speeds:      mikrotik.SpeedsLite,
	VlanModes:   mikrotik.VlanModesLite,
}

func init() { mikrotik.Register(Spec, Connect) }
