// Command test is a standalone smoke-test program for the CSS328P Classic
// client: it connects to a real device and dumps every endpoint's data
// via apitest.DumpAll, without hand-listing each endpoint (see
// boards/apitest).
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"

	"github.com/becloudless/switchkit/boards/common/apitest"
	"github.com/becloudless/switchkit/boards/common/digestauth"
	"github.com/becloudless/switchkit/boards/common/swoswire"
	"github.com/becloudless/switchkit/boards/css328p"
)

func main() {
	host := flag.String("host", "192.168.88.1", "device address")
	username := flag.String("username", "admin", "device username")
	password := flag.String("password", "", "device password")
	flag.Parse()

	httpClient := &http.Client{
		Transport: &swoswire.Transport{
			Base: &digestauth.Transport{
				Username: *username,
				Password: *password,
			},
			Kinds: css328p.Css328pWireKinds,
		},
	}
	client, err := css328p.NewClientWithResponses("http://"+*host, css328p.WithHTTPClient(httpClient))
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating client:", err)
		os.Exit(1)
	}

	apitest.DumpAll(context.Background(), client)
}
