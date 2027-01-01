package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
	"github.com/boracomet/gockpit/internal/foreign"
)

// capped keeps what a program writes, up to a limit. More than that ends the program: nobody reads on.
type capped struct {
	bytes.Buffer
	left int
}

func (s *capped) Write(b []byte) (int, error) {
	if s.left -= len(b); s.left < 0 {
		return 0, errors.New("the answer is too long")
	}
	return s.Buffer.Write(b)
}

// firstToGo makes the kernel end this program and not a database or a website when the memory of the server runs out. A
// backup or an import can be done again.
const firstToGo = "OOMScoreAdjust=1000"

// readerMemory is what a program may take that reads what strangers made: a third of the server. The least is enough for
// ordinary archives.
func readerMemory(server int64) int64 { return min(max(server/3, 256<<20), 1536<<20) }

// apart lets a process of its own look at an archive or at another server. It sees the folder of the import and nothing
// else of this server, only a visit elsewhere has the network, and when it takes too much memory it is ended and not the
// engine.
func apart(ctx context.Context, dir string, q foreign.Question, log func(string)) (foreign.Answer, error) {
	var a foreign.Answer
	self, err := os.Executable()
	if err != nil {
		return a, err
	}
	ask, err := json.Marshal(q)
	if err != nil {
		return a, err
	}
	most, see, extra := 6*time.Hour, []string{self}, []string{"PrivateNetwork=yes", "CapabilityBoundingSet=CAP_DAC_READ_SEARCH"} // a file of this server may belong to somebody else
	if q.What == "fetch" {
		most, extra = 12*time.Hour, []string{"CapabilityBoundingSet="}
		see = append(see, "-/etc/resolv.conf", "-/etc/hosts", "-/etc/nsswitch.conf", "/etc/ssl/certs")
	}
	unit, memory := brand.Bin+"-vault-read-"+core.Secret(8)+".service", readerMemory(memInfo()["MemTotal"])
	run := []string{"--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit}
	for _, x := range append(append([]string{"TemporaryFileSystem=/", "BindReadOnlyPaths=" + strings.Join(see, " "), "BindPaths=" + dir + ":/stage", fmt.Sprintf("RuntimeMaxSec=%d", int(most.Seconds())), "TimeoutStopSec=10",
		fmt.Sprintf("MemoryMax=%d", memory), "MemorySwapMax=0", firstToGo, fmt.Sprintf("Environment=GOMEMLIMIT=%d GOMAXPROCS=2", memory/5*4), "Nice=10", "CPUWeight=30", "IOWeight=30", "IOSchedulingClass=idle"}, lockedDown...), extra...) {
		run = append(run, "-p", x)
	}
	begin, out := time.Now(), capped{left: foreign.MostAnswer}
	err = cmd{name: "systemd-run", args: append(run, self, "unpack"), in: bytes.NewReader(ask), out: &out, log: log}.run(ctx)
	if ctx.Err() != nil { // the unit does not belong to systemd-run and would go on
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = systemctl(stop, "stop", unit)
		return a, ctx.Err()
	}
	body, ran := bytes.CutPrefix(out.Bytes(), []byte(foreign.Ready))
	switch {
	case !ran:
		return a, errors.Join(err, errors.New("the reader of archives did not start"))
	case out.left >= 0 && json.Unmarshal(body, &a) == nil:
		if a.Error != nil {
			return a, a.Error.With(errors.New(a.Cause))
		}
		return a, nil
	case time.Since(begin) >= most:
		return a, core.Conflict(core.T("This took too long and was stopped.", "Bu çok uzun sürdü ve durduruldu.")).With(err)
	}
	return a, foreign.ErrHuge.With(err)
}
