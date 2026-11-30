package mikrotik

import "github.com/becloudless/switchkit/client"

// Wire code tables shared by several boards. A board with a different table
// declares its own in its Spec.
var (
	// SpeedsClassic is the link speed table of css318g, css328p and css354.
	SpeedsClassic = []Code[client.LinkSpeed]{
		{0, client.N10M}, {1, client.N100M}, {2, client.N1G}, {3, client.N10G},
		{4, client.N5G}, {5, client.N25G}, {6, client.N40G},
	}
	// SpeedsLite is the link speed table of css610g and css610pi.
	SpeedsLite = []Code[client.LinkSpeed]{
		{0, client.N10M}, {1, client.N100M}, {2, client.N1G}, {3, client.N10G},
		{4, client.N200M}, {5, client.N25G}, {6, client.N5G},
	}

	// VlanModesClassic is the VLAN mode table of the classic boards.
	VlanModesClassic = []Code[client.VlanMode]{
		{0, client.VlanModeDisabled}, {1, client.VlanModeOptional}, {2, client.VlanModeEnabled}, {3, client.VlanModeStrict},
	}
	// VlanModesLite is the VLAN mode table of the lite boards: no separate
	// `enabled`, code 2 is `strict`.
	VlanModesLite = []Code[client.VlanMode]{
		{0, client.VlanModeDisabled}, {1, client.VlanModeOptional}, {2, client.VlanModeStrict},
	}
)
