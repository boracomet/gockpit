package engine

import (
	"slices"
	"testing"
)

func TestReadUpdates(t *testing.T) {
	got := readUpdates(`Listing...
curl/stable 8.14.1-2+deb13u3 arm64 [upgradable from: 8.14.1-2]
nginx/stable-security,now 1.26.3-3+deb13u2 arm64 [upgradable from: 1.26.3-3]
libc6/noble-updates,noble-security 2.39-0ubuntu8.6 amd64 [upgradable from: 2.39-0ubuntu8.5]
WARNING: apt does not have a stable CLI interface.
`)
	want := []Update{{"libc6", "2.39-0ubuntu8.5", "2.39-0ubuntu8.6", true}, {"nginx", "1.26.3-3", "1.26.3-3+deb13u2", true}, {"curl", "8.14.1-2", "8.14.1-2+deb13u3", false}}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}
