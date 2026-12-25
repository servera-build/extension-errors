// Errors shows which errors are new since a deploy: an extension of Servera.
package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/servera-build/extension-errors/internal/app"
	"github.com/servera-build/extension-errors/internal/servera"
)

func main() {
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("Errors stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	debug.SetMemoryLimit(48 << 20) // the collector works harder near it, so that the whole stays under 60 MB
	api, err := servera.FromEnv()
	if err != nil {
		return err
	}
	a, err := app.New(api, filepath.Join(cmp.Or(os.Getenv("DATA_DIR"), "/data"), "errors.json"), time.Now)
	if err != nil {
		return err
	}
	return a.Run(ctx)
}
