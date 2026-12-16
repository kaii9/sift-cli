package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/kaii9/sift-cli/internal/commands"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := commands.NewApp()
	os.Exit(app.Run(ctx, os.Args[1:]))
}
