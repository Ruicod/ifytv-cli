package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Ruicod/ifytv-cli/internal/ifytvcli"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if len(os.Args) >= 2 && os.Args[1] == "mcp" {
		err := ifytvcli.ServeMCP(ctx, os.Stdin, os.Stdout, version, os.Args[2:]...)
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "IFYTV MCP session ended:", err)
			os.Exit(1)
		}
		return
	}
	code := ifytvcli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr, version)
	stop()
	os.Exit(code)
}
