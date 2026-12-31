package main

import (
	"context"
	"os"

	"github.com/boracomet/gockpit/internal/api"
	"github.com/boracomet/gockpit/internal/tui"
)

func terminalView(ctx context.Context) error {
	return tui.Run(ctx, api.New(locale), os.Stdin, os.Stdout)
}
