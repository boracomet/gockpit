package engine

import (
	"strings"
	"testing"

	"github.com/boracomet/gockpit/internal/core"
)

func TestLimitLines(t *testing.T) {
	got := limitLines(core.Account{Name: "ali", RAM: 1024, CPU: 50, Procs: 100, IOPS: 500, IO: 20}, []string{"/home", "/var/tmp"})
	for _, want := range []string{"MemoryMax=1024M\n", "CPUQuota=50%\n", "TasksMax=100\n", "IOAccounting=yes\n", "IOReadIOPSMax=/home 500\n", "IOWriteIOPSMax=/home 500\n", "IOReadBandwidthMax=/home 20M\n", "IOWriteBandwidthMax=/var/tmp 20M\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if got = limitLines(core.Account{Name: "ali", IOPS: -1, IO: 5}, []string{"/home"}); strings.Contains(got, "IOPS") || !strings.Contains(got, "IOReadBandwidthMax=/home 5M\n") {
		t.Errorf("only the speed should have a limit:\n%s", got)
	}
	if got = limitLines(core.Account{Name: "ali", IOPS: 500}, nil); strings.Contains(got, "Max") {
		t.Errorf("a limit for a file system that cannot have one:\n%s", got)
	}
}

func TestReadLoad(t *testing.T) {
	x := readLoad("usage_usec 1500\nuser_usec 1000\n", "254:0 rbytes=4096 wbytes=8192 rios=1 wios=2 dbytes=0 dios=0\n8:16 rbytes=100 wbytes=0 rios=3 wios=0 dbytes=7 dios=7\n")
	if x != (effort{cpu: 1500, read: 4196, write: 8192, reads: 4, writes: 2}) {
		t.Errorf("%+v", x)
	}
	if readLoad("", "") != (effort{}) {
		t.Error("nothing is not nothing")
	}
}
