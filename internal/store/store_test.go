package store

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// Servers that run an older version have done the first steps already. One that changed or moved would break their update.
func TestSteps(t *testing.T) {
	done := []string{
		"494042f6", "9f9859bf", "49260dfa", "e7bd6cc8", "0b07e48d", "d5eac169", "40add488",
		"e776612d", "c3be65e7", "95c06fa5", "d0d9f23e", "beafdb20", "48197c8f", "de188bcd", "76ec5acb", "c6532745", "a484a95e",
		"8ad188ec", "77d6402d", "cd4497ad", "18500177",
	}
	if len(steps) < len(done) {
		t.Fatalf("%d steps, there were %d", len(steps), len(done))
	}
	for i, s := range steps {
		sum := sha256.Sum256([]byte(strings.TrimSpace(s)))
		h := hex.EncodeToString(sum[:4])
		if i >= len(done) {
			t.Logf("step %d is new: when it is on the main branch, add %q here", i+1, h)
		} else if h != done[i] {
			t.Errorf("step %d is %s and was %s: put new steps at the end and leave the old ones alone", i+1, h, done[i])
		}
	}
}
