// Registers the board with the driver registry.

package css106p

import (
	"github.com/becloudless/switchkit/boards/common/mikrotik"
	"github.com/becloudless/switchkit/client"
)

// Spec is what differs about this board in the common MikroTik driver.
var Spec = mikrotik.Spec{
	ID:      "css106p",
	Model:   "CSS106-1G-4P-1S",
	Match:   func(model string) bool { return model == "CSS106P" || model == "RB260GS" },
	Copper:  5,
	SFP:     1,
	SFPKind: client.PortKindSfp,
	// The link page sends the port names as nm0, nm1, ... which the generated
	// client does not read, so there are no names to keep (NameMax 0).
	NameMax: 0,
	Speeds:  mikrotik.SpeedsClassic[:3],
	// Its PoE is part of the link page, there is no poe page to drive yet.
	VlanModes: mikrotik.VlanModesClassic,
	// Each VLAN carries one `prt` per port (leave as is / strip / add /
	// not a member), the generated client reads it as a single value.
	NoVlan: "the generated client reads the per-port `prt` of the VLAN page as one value",
}

func init() { mikrotik.Register(Spec, Connect) }
