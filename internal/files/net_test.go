package files

import (
	"log/slog"
	"net"
	"os"
	"runtime"
	"testing"
)

func netListen(path string) (net.Listener, error) { return net.Listen("unix", path) }

// holes tells whether copying keeps them on this system.
const holes = runtime.GOOS == "linux"

func TestMain(m *testing.M) {
	slog.SetLogLoggerLevel(slog.LevelError)
	os.Exit(m.Run())
}
