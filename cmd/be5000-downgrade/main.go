package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/jeonjw85/be5000-downgrade/internal/cli"
)

var version = "dev"

func main() {
	cli.Version = version
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(cli.Run(ctx, os.Args[1:], cli.DefaultRuntime()))
}
