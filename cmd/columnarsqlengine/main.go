// Command columnarsqlengine provides the command-line interface and Prometheus metric exporter for the columnar SQL engine.
package main

import (
	"context"
	"os"
)

var osExit = os.Exit

func main() {
	code := Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, nil)
	osExit(code)
}
