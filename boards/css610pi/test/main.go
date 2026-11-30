// Command test is a standalone smoke-test program for the CSS610PI Lite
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
	"github.com/becloudless/switchkit/boards/css610pi"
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
			Kinds: css610pi.Css610piWireKinds,
		},
	}
	client, err := css610pi.NewClientWithResponses("http://"+*host, css610pi.WithHTTPClient(httpClient))
	if err != nil {
		fmt.Fprintln(os.Stderr, "creating client:", err)
		os.Exit(1)
	}

	apitest.DumpAll(context.Background(), client)
}
