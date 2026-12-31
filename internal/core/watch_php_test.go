package core

import (
	"testing"
	"time"
)

func TestPHPOld(t *testing.T) {
	on := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for v, want := range map[string]bool{"5.6": true, "7.4": true, "8.0": true, "8.1": true, "8.2": true, "8.3": false, "8.5": false, "8.6": false, "9.0": false, "": false, "x": false} {
		if got := PHPOld(v, on); got != want {
			t.Errorf("%q: %v", v, got)
		}
	}
	if !PHPOld("8.3", on.AddDate(1, 0, 0)) || PHPOld("8.2", on.AddDate(0, 0, -1)) {
		t.Error("the day does not count")
	}
}
