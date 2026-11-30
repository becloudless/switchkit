// Package all registers every board driver of switchkit.
//
// Import it for its side effects when the board is not known in advance:
//
//	import _ "github.com/becloudless/switchkit/driver/all"
//
// Then driver.Open / driver.Dial detect the board of a switch. This is the only
// place that names boards; code that uses a switch through the common API must
// not.
package all

import (
	_ "github.com/becloudless/switchkit/boards/css106p"
	_ "github.com/becloudless/switchkit/boards/css318g"
	_ "github.com/becloudless/switchkit/boards/css328p"
	_ "github.com/becloudless/switchkit/boards/css354"
	_ "github.com/becloudless/switchkit/boards/css610g"
	_ "github.com/becloudless/switchkit/boards/css610pi"
	_ "github.com/becloudless/switchkit/boards/sks3200-8e2x"
	_ "github.com/becloudless/switchkit/boards/zx-swtgw218as"
)
