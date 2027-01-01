package engine

import (
	"slices"
	"strings"
	"testing"
)

func TestOwnNames(t *testing.T) {
	got := ownNames("ali_a\nali_a\nvisit_12\nveli_b\nali_x;drop\nroot\nali_c\n", "ali")
	if !slices.Equal(got, []string{"ali_a", "ali_c"}) {
		t.Error(got)
	}
}

func TestMayRead(t *testing.T) {
	q := mayRead("ali_db", "ali_db", "ali_okur")
	for _, l := range strings.Split(q, "\n") {
		if strings.Contains(l, "GRANT") && strings.Contains(l, `TO "ali_okur"`) && (strings.Contains(l, "ALL PRIVILEGES") || strings.Contains(l, "CREATE ON")) {
			t.Error("more than reading:", l)
		}
	}
	if !strings.Contains(q, `NOT LIKE 'pg\_%'`) || !strings.Contains(q, `\connect "ali_db"`) {
		t.Error(q)
	}
}
