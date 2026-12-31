package engine

import (
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestOlder(t *testing.T) {
	const line = "SET transaction_timeout = 0;\n"
	long := strings.Repeat("INSERT INTO t VALUES (1);\n", 1000)
	for in, want := range map[string]string{
		"-- dump\n\nSET lock_timeout = 0;\n" + line + "SET x = 1;\n" + long: "-- dump\n\nSET lock_timeout = 0;\nSET x = 1;\n" + long,
		"-- dump\n" + line: "-- dump\n",
		"-- dump\nCOPY t (a) FROM stdin;\n" + line + "\\.\n": "-- dump\nCOPY t (a) FROM stdin;\n" + line + "\\.\n",
		long + line: long + line,
		"":          "",
	} {
		if out, err := io.ReadAll(older(iotest.HalfReader(strings.NewReader(in)))); err != nil || string(out) != want {
			t.Errorf("%.60q becomes %.60q, %v", in, out, err)
		}
	}
}
