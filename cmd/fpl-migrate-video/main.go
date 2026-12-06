// fpl-migrate-video audits frozen provider history without starting services.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/future-props-lab/video-editor/internal/migration"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	out, err := migration.RunSourceAudit(ctx, os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}

	if json.NewEncoder(os.Stdout).Encode(out) != nil || err != nil {
		os.Exit(1)
	}
}
