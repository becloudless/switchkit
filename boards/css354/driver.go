// Registers the board with the driver registry.

package css354

import (
	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/client"
)

// Spec is what differs about this board in the common MikroTik driver.
var Spec = mikrotik.Spec{
	ID:    "css354",
	Model: "CSS354-4G-24S+2Q+RM",
	Match: func(model string) bool { return model == "CSS354" },
	// SwOS numbers 28 ports in its bitmaps (4 GbE + 24 SFP+); the two QSFP+
	// uplinks are not part of them and are not exposed.
	Copper:      4,
	SFP:         24,
	SFPKind:     client.PortKindSfpPlus,
	PoEPorts:    4,
	NameMax:     16,
	UptimeScale: 100,
	Speeds:      mikrotik.SpeedsClassic,
	VlanModes:   mikrotik.VlanModesClassic,
}

func init() { mikrotik.Register(Spec, Connect) }
