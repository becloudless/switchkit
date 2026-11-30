// Registers the board with the driver registry.

package css328p

import (
	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/client"
)

// Spec is what differs about this board in the common MikroTik driver.
var Spec = mikrotik.Spec{
	ID:          "css328p",
	Model:       "CSS328-24G-4S+RM",
	Match:       func(model string) bool { return model == "CSS328P" },
	Copper:      24,
	SFP:         4,
	SFPKind:     client.PortKindSfpPlus,
	PoEPorts:    24,
	NameMax:     16,
	UptimeScale: 100,
	Speeds:      mikrotik.SpeedsClassic,
	VlanModes:   mikrotik.VlanModesClassic,
}

func init() { mikrotik.Register(Spec, Connect) }
