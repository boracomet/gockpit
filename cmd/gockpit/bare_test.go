package main

import "testing"

func TestRemoveTakesAMessage(t *testing.T) {
	const id = "1798777501-58e7c85d04cf0ab2"
	if f := parse([]string{"sites", "messages", "a.example", "--remove", id}); f.get("remove") != id || len(f.args) != 3 {
		t.Errorf("%+v", f)
	}
	if f := parse([]string{"sites", "redirect", "a.example", "--remove", "/old"}); f.get("remove") != "" || len(f.args) != 4 {
		t.Errorf("%+v", f)
	}
}
