package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/tbrandenburg/agentiplex/internal/daemon"
)

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	go func() {
		select {
		case sig := <-signals:
			slog.Info("agentiplexd shutting down", "signal", sig.String())
			cancel()
		case <-ctx.Done():
		}
	}()
	return daemon.Command().ExecuteContext(ctx)
}
