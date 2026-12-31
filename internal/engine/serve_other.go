//go:build !linux

package engine

import (
	"context"
	"errors"
	"net"
)

var Socket = "/tmp/engine.sock"

var errLinux = errors.New("servers run Linux; on this system only the panel itself, the CLI and the TUI work")

func Serve(context.Context) error { return errLinux }

func Join(context.Context, string, string, string, string, int) error { return errLinux }

func PeerUID(net.Conn) (int, error) { return 0, errLinux }
