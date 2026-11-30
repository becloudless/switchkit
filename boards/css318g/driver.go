// Registers the board with the driver registry.

package css318g

import (
	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/client"
)

// Spec is what differs about this board in the common MikroTik driver.
var Spec = mikrotik.Spec{
	ID:          "css318g",
	Model:       "CSS318-16G-2S+",
	Match:       func(model string) bool { return model == "CSS318G" },
	Copper:      16,
	SFP:         2,
	SFPKind:     client.PortKindSfpPlus,
	NameMax:     16,
	UptimeScale: 100,
	Speeds:      mikrotik.SpeedsClassic,
	VlanModes:   mikrotik.VlanModesClassic,
}

func init() { mikrotik.Register(Spec, Connect) }
