// Command terraform-provider-switchkit manages network switches through the
// switchkit common API. It knows nothing about any board.
package main

import (
	"context"
	"flag"
	"log"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/becloudless/switchkit/terraform-provider/internal/provider"
)

var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers")
	flag.Parse()

	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/becloudless/switchkit",
		Debug:   debug,
	})
	if err != nil {
		log.Fatal(err)
	}
}
